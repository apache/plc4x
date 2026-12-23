/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package knxnetip

import (
	"context"
	"time"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

///////////////////////////////////////////////////////////////////////////////////////////////////////
// KnxNetIpConnection internal operations
//
// These are used internally by functions of the KnxNetIpConnection.
//
// All of the sendXYZ functions take care of sending a request and waiting for the matching
// response. They don't actually process the data in the response, they just handle receiving
// it and returning it to the calling function.
//
// They all assume the connection is checked and is available.
///////////////////////////////////////////////////////////////////////////////////////////////////////

func (m *Connection) sendGatewaySearchRequest(ctx context.Context) (driverModel.SearchResponse, error) {
	localAddress, err := m.getLocalAddress()
	if err != nil {
		return nil, errors.Wrap(err, "error getting local address")
	}

	localAddr := driverModel.NewIPAddress(localAddress.IP)
	discoveryEndpoint := driverModel.NewHPAIDiscoveryEndpoint(
		driverModel.HostProtocolCode_IPV4_UDP, localAddr, uint16(localAddress.Port),
	)
	searchRequest := driverModel.NewSearchRequest(discoveryEndpoint)

	result := make(chan driverModel.SearchResponse, 1)
	errorResult := make(chan error, 1)
	if err = m.messageCodec.SendRequest(ctx, "gateway_search_request", searchRequest, func(message spi.Message) bool {
		_, ok := message.(driverModel.SearchResponse)
		return ok
	}, func(message spi.Message) error {
		searchResponse := message.(driverModel.SearchResponse)
		result <- searchResponse
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending search request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
		// For search requests there is no timeout handler running, so we have to do it manually.
	case <-ctx.Done():
		return nil, errors.Wrap(ctx.Err(), "timeout")
	}
}

// sendGatewayConnectionRequest asks the gateway for a tunnel. Once the CONNECT_REQUEST went out,
// the gateway may assign a tunnel even when ctx ends or the request times out before its
// CONNECT_RESPONSE comes in, and keeps it for its connection alive time (two minutes in the
// KNXnet/IP core spec) unless told otherwise. So the request itself is not cancelled with ctx,
// and its expectation outlives the request timeout by the late connect response grace: when ctx
// ends or the request times out first, this waits on for the response until the grace ran out,
// and if the gateway did assign a tunnel, sends a DISCONNECT_REQUEST for it. It returns the error
// of ctx, or the timeout, either way.
func (m *Connection) sendGatewayConnectionRequest(ctx context.Context) (driverModel.ConnectionResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Wrap(err, "not sending the connection request as the context is done")
	}
	localAddress, err := m.getLocalAddress()
	if err != nil {
		return nil, errors.Wrap(err, "error getting local address")
	}

	localAddr := driverModel.NewIPAddress(localAddress.IP[len(localAddress.IP)-4:])
	connectionRequest := driverModel.NewConnectionRequest(
		driverModel.NewHPAIDiscoveryEndpoint(driverModel.HostProtocolCode_IPV4_UDP, localAddr, uint16(localAddress.Port)),
		driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, localAddr, uint16(localAddress.Port)),
		driverModel.NewConnectionRequestInformationTunnelConnection(m.getTunnelConnectionType()),
	)

	timeout := m.getRequestTimeout()
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) > timeout {
		timeout = time.Until(deadline)
	}
	// A late CONNECT_RESPONSE must still meet the expectation: once it expired, the response
	// would go unanswered and its tunnel stay taken on the gateway.
	requestCtx, cancelRequest := utils.WithNamedTimeout(context.WithoutCancel(ctx), "gateway connection request timeout", timeout+m.getLateConnectResponseGrace())
	defer cancelRequest()
	answerTimer := time.NewTimer(timeout)
	defer answerTimer.Stop()
	result := make(chan driverModel.ConnectionResponse, 1)
	errorResult := make(chan error, 1)
	if err = m.messageCodec.SendRequest(requestCtx, "gateway_connection_request", connectionRequest, func(message spi.Message) bool {
		_, ok := message.(driverModel.ConnectionResponse)
		return ok
	}, func(message spi.Message) error {
		connectionResponse := message.(driverModel.ConnectionResponse)
		result <- connectionResponse
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		m.log.Debug().Msg("Connect cancelled while waiting for the gateway's connection response, waiting on to release a tunnel it assigns")
		m.awaitAbandonedConnectionResponse(requestCtx, result, errorResult)
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the connection response")
	case <-answerTimer.C:
		m.handleTimeout()
		m.log.Debug().Dur("timeout", timeout).Msg("No connection response in time, waiting on to release a tunnel the gateway assigns late")
		m.awaitAbandonedConnectionResponse(requestCtx, result, errorResult)
		return nil, errors.Wrap(utils.NewTimeoutError(timeout), "got error processing request")
	}
}

// awaitAbandonedConnectionResponse waits, until requestCtx ends, for the CONNECT_RESPONSE of a
// connection request Connect gave up on, and releases the tunnel it assigns.
func (m *Connection) awaitAbandonedConnectionResponse(requestCtx context.Context, result <-chan driverModel.ConnectionResponse, errorResult <-chan error) {
	select {
	case response := <-result:
		m.releaseTunnel(response)
	case <-errorResult:
	case <-requestCtx.Done():
	}
}

// getLateConnectResponseGrace returns how long a connection request waits on for a
// CONNECT_RESPONSE after it timed out, to release the tunnel it assigns.
func (m *Connection) getLateConnectResponseGrace() time.Duration {
	if m.lateConnectResponseGrace > 0 {
		return m.lateConnectResponseGrace
	}
	return lateConnectResponseGrace
}

// releaseTunnel disconnects the tunnel a CONNECT_RESPONSE assigned, which the connection is not
// going to use.
func (m *Connection) releaseTunnel(response driverModel.ConnectionResponse) {
	if response.GetStatus() != driverModel.Status_NO_ERROR {
		return
	}
	m.CommunicationChannelId = response.GetCommunicationChannelId()
	ctx, cancel := utils.WithNamedTimeout(context.Background(), "disconnect request timeout", m.getRequestTimeout())
	defer cancel()
	if _, err := m.sendGatewayDisconnectionRequest(ctx); err != nil {
		m.log.Debug().Err(err).Uint8("channel", m.CommunicationChannelId).Msg("Error releasing the tunnel of a cancelled connect")
		return
	}
	m.log.Debug().Uint8("channel", m.CommunicationChannelId).Msg("Released the tunnel of a cancelled connect")
}

func (m *Connection) sendGatewayDisconnectionRequest(ctx context.Context) (driverModel.DisconnectResponse, error) {
	localAddress, err := m.getLocalAddress()
	if err != nil {
		return nil, errors.Wrap(err, "error getting local address")
	}

	localAddr := driverModel.NewIPAddress(localAddress.IP[len(localAddress.IP)-4:])
	disconnectRequest := driverModel.NewDisconnectRequest(
		m.CommunicationChannelId,
		driverModel.NewHPAIControlEndpoint(
			driverModel.HostProtocolCode_IPV4_UDP,
			localAddr,
			uint16(localAddress.Port),
		),
	)

	result := make(chan driverModel.DisconnectResponse, 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "disconnect_request", disconnectRequest, func(message spi.Message) bool {
		_, ok := message.(driverModel.DisconnectResponse)
		return ok
	}, func(message spi.Message) error {
		disconnectResponse := message.(driverModel.DisconnectResponse)
		result <- disconnectResponse
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for disconnect response")
	}
}

func (m *Connection) sendConnectionStateRequest(ctx context.Context) (driverModel.ConnectionStateResponse, error) {
	localAddress, err := m.getLocalAddress()
	if err != nil {
		return nil, errors.Wrap(err, "error getting local address")
	}

	localAddr := driverModel.NewIPAddress(localAddress.IP[len(localAddress.IP)-4:])
	connectionStateRequest := driverModel.NewConnectionStateRequest(
		m.CommunicationChannelId,
		driverModel.NewHPAIControlEndpoint(
			driverModel.HostProtocolCode_IPV4_UDP,
			localAddr, uint16(localAddress.Port)))

	result := make(chan driverModel.ConnectionStateResponse, 1)
	errorResult := make(chan error, 1)
	err = m.messageCodec.SendRequest(ctx, "connection_state_request", connectionStateRequest, func(message spi.Message) bool {
		connectionStateResponse, ok := message.(driverModel.ConnectionStateResponse)
		if !ok {
			return false
		}
		// Match our channel ID, or channel 0 when a gateway reports INVALID_CONNECTION_ID
		// without echoing the requested channel.
		return connectionStateResponse.GetCommunicationChannelId() == m.CommunicationChannelId ||
			(connectionStateResponse.GetStatus() == driverModel.Status_INVALID_CONNECTION_ID && connectionStateResponse.GetCommunicationChannelId() == 0)
	}, func(message spi.Message) error {
		connectionStateResponse := message.(driverModel.ConnectionStateResponse)
		result <- connectionStateResponse
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	})

	if err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only at its expiry: don't hold up the
		// keepalive sender, which Close waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "connection state request cancelled")
	}
}

func (m *Connection) sendGroupAddressReadRequest(ctx context.Context, groupAddress []byte) (driverModel.ApduDataGroupValueResponse, error) {
	// Send the property read request and wait for a confirmation that this property is readable.
	groupAddressReadRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				true,
				6,
				0,
				m.ClientKnxAddress, groupAddress,
				driverModel.NewApduDataContainer(
					false,
					0,
					driverModel.NewApduDataGroupValueRead(),
				),
			),
		),
	)

	result := make(chan driverModel.ApduDataGroupValueResponse, 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_group_address_read_request", groupAddressReadRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		if !ok {
			return false
		}
		dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		if !ok {
			return false
		}
		_, ok = dataContainer.GetDataApdu().(driverModel.ApduDataGroupValueResponse)
		if !ok {
			return false
		}
		// Check if it's a value response for the given group address: the group address is the
		// destination, the source is the device that answered.
		return dataFrameExt.GetGroupAddress() && m.sliceEqual(dataFrameExt.GetDestinationAddress(), groupAddress)
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		dataFrameExt := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		dataContainer := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		groupReadResponse := dataContainer.GetDataApdu().(driverModel.ApduDataGroupValueResponse)

		result <- groupReadResponse
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for group address response")
	}
}

// sendGroupAddressWriteRequest puts a GroupValueWrite for the given group address onto the
// bus. A gateway answers such a tunneling-request twice: first with a TunnelingResponse
// acknowledging it accepted the frame, and then with an LDataCon echoing the frame back as
// soon as it made it onto the bus. Both are correlated here, so a write only reports success
// if the frame was really sent.
// (Java: KnxNetIpConnection#onWrite)
func (m *Connection) sendGroupAddressWriteRequest(ctx context.Context, groupAddress []byte, dataFirstByte int8, data []byte) error {
	sequenceCounter := m.getNewSequenceCounter()
	groupAddressWriteRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, sequenceCounter),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				false,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				true,
				6,
				0,
				m.ClientKnxAddress, groupAddress,
				driverModel.NewApduDataContainer(
					false,
					0,
					driverModel.NewApduDataGroupValueWrite(dataFirstByte, data),
				),
			),
		),
	)

	// The confirmation expectation gets a context of its own so it can be dropped again as
	// soon as this write is done. A stale expectation - e.g. one left behind by a write
	// which already failed on the ack - would otherwise stay registered until its ttl runs
	// out and consume the confirmation of a later write, since HandleMessages fans a
	// message out to every expectation accepting it.
	confirmationCtx, cancelConfirmation := context.WithCancel(ctx)
	defer cancelConfirmation()

	// Register the expectation for the confirmation before sending anything, otherwise a
	// fast gateway could confirm the frame before we started listening for it.
	confirmationResult := make(chan error, 1)
	m.messageCodec.Expect(
		confirmationCtx,
		"group_address_write_confirmation",
		func(message spi.Message) bool {
			// A canceled expectation is only removed the next time the expire-worker runs,
			// so stop accepting anything the moment this write is over.
			if confirmationCtx.Err() != nil {
				return false
			}
			tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
			if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
				return false
			}
			lDataCon, ok := tunnelingRequest.GetCemi().(driverModel.LDataCon)
			if !ok {
				return false
			}
			dataFrameExt, ok := lDataCon.GetDataFrame().(driverModel.LDataExtended)
			if !ok {
				return false
			}
			// Only the confirmation of the very frame we sent is of interest here: the
			// gateway echoes it back verbatim, so source- and destination-address as well
			// as the payload have to match, otherwise concurrent writes (to the same group
			// address, or from another client on the same tunnel) satisfy each other.
			if !dataFrameExt.GetGroupAddress() ||
				!m.sliceEqual(dataFrameExt.GetDestinationAddress(), groupAddress) ||
				!knxAddressEqual(dataFrameExt.GetSourceAddress(), m.ClientKnxAddress) {
				return false
			}
			dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
			if !ok {
				return false
			}
			groupValueWrite, ok := dataContainer.GetDataApdu().(driverModel.ApduDataGroupValueWrite)
			if !ok {
				return false
			}
			// Compare the 6 bits only: the echo's int 6 comes back sign-extended (0x21 as -31).
			return byte(groupValueWrite.GetDataFirstByte())&0x3F == byte(dataFirstByte)&0x3F &&
				m.sliceEqual(groupValueWrite.GetData(), data)
		},
		func(message spi.Message) error {
			lDataCon := message.(driverModel.TunnelingRequest).GetCemi().(driverModel.LDataCon)
			if lDataCon.GetDataFrame().GetErrorFlag() {
				confirmationResult <- errors.New("the gateway reported an error confirming the group value write")
				return nil
			}
			confirmationResult <- nil
			return nil
		},
		func(err error) error {
			// If this is a timeout, do a check if the connection requires a reconnection
			var timeoutError utils.TimeoutError
			if errors.As(err, &timeoutError) {
				m.handleTimeout()
			}
			confirmationResult <- errors.Wrap(err, "got error waiting for the write confirmation")
			return nil
		},
	)

	ackResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_group_address_write_request", groupAddressWriteRequest, func(message spi.Message) bool {
		tunnelingResponse, ok := message.(driverModel.TunnelingResponse)
		if !ok {
			return false
		}
		dataBlock := tunnelingResponse.GetTunnelingResponseDataBlock()
		return dataBlock.GetCommunicationChannelId() == m.CommunicationChannelId &&
			dataBlock.GetSequenceCounter() == sequenceCounter
	}, func(message spi.Message) error {
		tunnelingResponse := message.(driverModel.TunnelingResponse)
		if status := tunnelingResponse.GetTunnelingResponseDataBlock().GetStatus(); status != driverModel.Status_NO_ERROR {
			ackResult <- errors.Errorf("got a return status of: %s", status)
			return nil
		}
		ackResult <- nil
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		ackResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return errors.Wrap(err, "got error sending request")
	}

	// First wait for the gateway to acknowledge the tunneling-request itself ...
	select {
	case err := <-ackResult:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return errors.Wrap(ctx.Err(), "context done while waiting for the tunneling ack")
	}
	// ... and then for the confirmation that the frame was put onto the bus.
	select {
	case err := <-confirmationResult:
		return err
	case <-ctx.Done():
		return errors.Wrap(ctx.Err(), "context done while waiting for the write confirmation")
	}
}

func (m *Connection) sendDeviceConnectionRequest(ctx context.Context, targetAddress driverModel.KnxAddress) (driverModel.ApduControlConnect, error) {
	// Send a connection request to the individual KNX device
	deviceConnectionRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_SYSTEM,
				false,
				false,
				false,
				6,
				uint8(0),
				driverModel.NewKnxAddress(0, 0, 0), KnxAddressToByteArray(targetAddress),
				driverModel.NewApduControlContainer(
					false,
					0,
					driverModel.NewApduControlConnect(),
				),
			),
		),
	)

	result := make(chan driverModel.ApduControlConnect, 1)
	errorResult := make(chan error, 1)
	err := m.messageCodec.SendRequest(ctx, "send_device_connection_request", deviceConnectionRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataCon, ok := tunnelingRequest.GetCemi().(driverModel.LDataCon)
		if !ok {
			return false
		}
		lDataFrameExt, ok := lDataCon.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		// Check if the address matches
		ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
		if !knxAddressEqual(ByteArrayToKnxAddress(ctxForModel, lDataFrameExt.GetDestinationAddress()), targetAddress) {
			return false
		}
		apduControlContainer, ok := lDataFrameExt.GetApdu().(driverModel.ApduControlContainer)
		if !ok {
			return false
		}
		_, ok = apduControlContainer.GetControlApdu().(driverModel.ApduControlConnect)
		return ok
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataCon := tunnelingRequest.GetCemi().(driverModel.LDataCon)
		lDataFrameExt := lDataCon.GetDataFrame().(driverModel.LDataExtended)
		apduControlContainer := lDataFrameExt.GetApdu().(driverModel.ApduControlContainer)
		apduControlConnect := apduControlContainer.GetControlApdu().(driverModel.ApduControlConnect)

		// If the error flag is set, there was an error connecting
		if lDataCon.GetDataFrame().GetErrorFlag() {
			errorResult <- errors.Errorf("error connecting to device at: %s", KnxAddressToString(targetAddress))
		} else {
			result <- apduControlConnect
		}

		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	})

	if err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDeviceDisconnectionRequest(ctx context.Context, targetAddress driverModel.KnxAddress) (driverModel.ApduControlDisconnect, error) {
	// Send a connection request to the individual KNX device
	deviceDisconnectionRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_SYSTEM,
				false,
				false,
				false,
				6,
				uint8(0),
				driverModel.NewKnxAddress(0, 0, 0), KnxAddressToByteArray(targetAddress),
				driverModel.NewApduControlContainer(
					false,
					0,
					driverModel.NewApduControlDisconnect(),
				),
			),
		),
	)

	result := make(chan driverModel.ApduControlDisconnect, 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_device_disconnection_request", deviceDisconnectionRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataCon, ok := tunnelingRequest.GetCemi().(driverModel.LDataCon)
		if !ok {
			return false
		}
		dataFrameExt, ok := lDataCon.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
		curTargetAddress := ByteArrayToKnxAddress(ctxForModel, dataFrameExt.GetDestinationAddress())
		// Check if the address matches
		if !knxAddressEqual(curTargetAddress, targetAddress) {
			return false
		}
		apduControlContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduControlContainer)
		if !ok {
			return false
		}
		_, ok = apduControlContainer.GetControlApdu().(driverModel.ApduControlDisconnect)
		return ok
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataCon := tunnelingRequest.GetCemi().(driverModel.LDataCon)
		dataFrameExt := lDataCon.GetDataFrame().(driverModel.LDataExtended)
		apduControlContainer := dataFrameExt.GetApdu().(driverModel.ApduControlContainer)
		apduControlDisconnect := apduControlContainer.GetControlApdu().(driverModel.ApduControlDisconnect)

		// If the error flag is set, there was an error disconnecting
		if lDataCon.GetDataFrame().GetErrorFlag() {
			errorResult <- errors.Errorf("error disconnecting from device at: %s", KnxAddressToString(targetAddress))
		} else {
			result <- apduControlDisconnect
		}

		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		return response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDeviceAuthentication(ctx context.Context, targetAddress driverModel.KnxAddress, authenticationLevel uint8, buildingKey []byte) (driverModel.ApduDataExtAuthorizeResponse, error) {
	// Check if there is already a connection available,
	// if not, create a new one.
	if _, ok := m.getDeviceConnection(targetAddress); !ok {
		return nil, errors.New("not connected")
	}

	// Send a connection request to the individual KNX device
	counter := m.getNextCounter(targetAddress)
	deviceAuthenticationRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_SYSTEM,
				false,
				false,
				false,
				6,
				uint8(0),
				driverModel.NewKnxAddress(0, 0, 0), KnxAddressToByteArray(targetAddress),
				driverModel.NewApduDataContainer(
					true,
					counter,
					driverModel.NewApduDataOther(
						driverModel.NewApduDataExtAuthorizeRequest(authenticationLevel, buildingKey),
					),
				),
			),
		),
	)

	result := make(chan deviceResponse[driverModel.ApduDataExtAuthorizeResponse], 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_device_authentication", deviceAuthenticationRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		if !ok {
			return false
		}
		dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		apduDataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		if !ok {
			return false
		}
		apduDataOther, ok := apduDataContainer.GetDataApdu().(driverModel.ApduDataOther)
		if !ok {
			return false
		}
		_, ok = apduDataOther.GetExtendedApdu().(driverModel.ApduDataExtAuthorizeResponse)
		if !ok {
			return false
		}
		ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
		curTargetAddress := ByteArrayToKnxAddress(ctxForModel, dataFrameExt.GetDestinationAddress())
		// Check if the addresses match
		if !knxAddressEqual(curTargetAddress, m.ClientKnxAddress) {
			return false
		}
		if !knxAddressEqual(dataFrameExt.GetSourceAddress(), targetAddress) {
			return false
		}
		// Check if the counter matches
		if dataFrameExt.GetApdu().GetCounter() != counter {
			return false
		}
		return true
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		dataFrameExt := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		apduDataContainer := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		apduDataOther := apduDataContainer.GetDataApdu().(driverModel.ApduDataOther)
		apduAuthorizeResponse := apduDataOther.GetExtendedApdu().(driverModel.ApduDataExtAuthorizeResponse)

		result <- deviceResponse[driverModel.ApduDataExtAuthorizeResponse]{apduAuthorizeResponse, lDataInd.GetDataFrame().GetErrorFlag()}
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending request")
	}

	select {
	case response := <-result:
		if err := m.acknowledgeDeviceResponse(ctx, targetAddress, counter); err != nil {
			return nil, err
		}
		// If the error flag is set, there was an error authenticating
		if response.errorFlag {
			return nil, errors.New("error authenticating at device: " + KnxAddressToString(targetAddress))
		}
		return response.response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDeviceDeviceDescriptorReadRequest(ctx context.Context, targetAddress driverModel.KnxAddress) (driverModel.ApduDataDeviceDescriptorResponse, error) {
	// Next, read the device descriptor so we know how we have to communicate with the device.
	counter := m.getNextCounter(targetAddress)
	deviceDescriptorReadRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				false,
				6,
				uint8(0),
				driverModel.NewKnxAddress(0, 0, 0),
				KnxAddressToByteArray(targetAddress),
				driverModel.NewApduDataContainer(
					true,
					counter,
					driverModel.NewApduDataDeviceDescriptorRead(0),
				),
			),
		),
	)

	result := make(chan deviceResponse[driverModel.ApduDataDeviceDescriptorResponse], 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_device_descriptor_read_request", deviceDescriptorReadRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		if !ok {
			return false
		}
		dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		// Check if the address matches
		if !knxAddressEqual(dataFrameExt.GetSourceAddress(), targetAddress) {
			return false
		}
		// Check if the counter matches
		if dataFrameExt.GetApdu().GetCounter() != counter {
			return false
		}
		dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		if !ok {
			return false
		}
		_, ok = dataContainer.GetDataApdu().(driverModel.ApduDataDeviceDescriptorResponse)
		if !ok {
			return false
		}
		return true
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		dataFrame := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		dataContainer := dataFrame.GetApdu().(driverModel.ApduDataContainer)
		deviceDescriptorResponse := dataContainer.GetDataApdu().(driverModel.ApduDataDeviceDescriptorResponse)

		result <- deviceResponse[driverModel.ApduDataDeviceDescriptorResponse]{deviceDescriptorResponse, lDataInd.GetDataFrame().GetErrorFlag()}
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending device descriptor read request")
	}

	select {
	case response := <-result:
		if err := m.acknowledgeDeviceResponse(ctx, targetAddress, counter); err != nil {
			return nil, err
		}
		if response.errorFlag {
			return nil, errors.New("error reading device descriptor from device: " + KnxAddressToString(targetAddress))
		}
		return response.response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDevicePropertyReadRequest(ctx context.Context, targetAddress driverModel.KnxAddress, objectId uint8, propertyId uint8, propertyIndex uint16, numElements uint8) (driverModel.ApduDataExtPropertyValueResponse, error) {
	// Next, read the device descriptor so we know how we have to communicate with the device.
	// Send the property read request and wait for a confirmation that this property is readable.
	counter := m.getNextCounter(targetAddress)
	propertyReadRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				false,
				6,
				0,
				driverModel.NewKnxAddress(0, 0, 0),
				KnxAddressToByteArray(targetAddress),
				driverModel.NewApduDataContainer(
					true,
					counter,
					driverModel.NewApduDataOther(
						driverModel.NewApduDataExtPropertyValueRead(objectId, propertyId, numElements, propertyIndex),
					),
				),
			),
		),
	)

	result := make(chan deviceResponse[driverModel.ApduDataExtPropertyValueResponse], 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(ctx, "send_device_property_read_request", propertyReadRequest, func(message spi.Message) bool {
		tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
		if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
			return false
		}
		lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		if !ok {
			return false
		}
		dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		if !ok {
			return false
		}
		// Check if the address matches
		if !knxAddressEqual(dataFrameExt.GetSourceAddress(), targetAddress) {
			return false
		}
		// Check if the counter matches
		if dataFrameExt.GetApdu().GetCounter() != counter {
			return false
		}
		dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		if !ok {
			return false
		}
		dataApduOther, ok := dataContainer.GetDataApdu().(driverModel.ApduDataOther)
		if !ok {
			return false
		}
		propertyValueResponse, ok := dataApduOther.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueResponse)
		if !ok {
			return false
		}
		return propertyValueResponse.GetObjectIndex() == objectId && propertyValueResponse.GetPropertyId() == propertyId
	}, func(message spi.Message) error {
		tunnelingRequest := message.(driverModel.TunnelingRequest)
		lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
		dataFrameExt := lDataInd.GetDataFrame().(driverModel.LDataExtended)
		dataContainer := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
		dataApduOther := dataContainer.GetDataApdu().(driverModel.ApduDataOther)
		propertyValueResponse := dataApduOther.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueResponse)

		result <- deviceResponse[driverModel.ApduDataExtPropertyValueResponse]{propertyValueResponse, lDataInd.GetDataFrame().GetErrorFlag()}
		return nil
	}, func(err error) error {
		// If this is a timeout, do a check if the connection requires a reconnection
		var timeoutError utils.TimeoutError
		if errors.As(err, &timeoutError) {
			m.handleTimeout()
		}
		errorResult <- errors.Wrap(err, "got error processing request")
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "got error sending device property read request")
	}

	select {
	case response := <-result:
		if err := m.acknowledgeDeviceResponse(ctx, targetAddress, counter); err != nil {
			return nil, err
		}
		if response.errorFlag {
			return nil, errors.New("error reading property value from device: " + KnxAddressToString(targetAddress))
		}
		return response.response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDevicePropertyDescriptionReadRequest(ctx context.Context, targetAddress driverModel.KnxAddress, objectId uint8, propertyId uint8) (driverModel.ApduDataExtPropertyDescriptionResponse, error) {
	// Next, read the device descriptor so we know how we have to communicate with the device.
	// Send the property read request and wait for a confirmation that this property is readable.
	counter := m.getNextCounter(targetAddress)
	propertyReadRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				false,
				6,
				0,
				driverModel.NewKnxAddress(0, 0, 0),
				KnxAddressToByteArray(targetAddress),
				driverModel.NewApduDataContainer(
					true,
					counter,
					driverModel.NewApduDataOther(
						driverModel.NewApduDataExtPropertyDescriptionRead(objectId, propertyId, 1),
					),
				),
			),
		),
	)

	result := make(chan deviceResponse[driverModel.ApduDataExtPropertyDescriptionResponse], 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(
		ctx,
		"send_device_property_description_read_request",
		propertyReadRequest,
		func(message spi.Message) bool {
			tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
			if !ok || tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
				return false
			}
			lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
			if !ok {
				return false
			}
			dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
			if !ok {
				return false
			}
			// Check if the address matches
			if !knxAddressEqual(dataFrameExt.GetSourceAddress(), targetAddress) {
				return false
			}
			// Check if the counter matches
			if dataFrameExt.GetApdu().GetCounter() != counter {
				return false
			}
			dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
			if !ok {
				return false
			}
			dataApduOther, ok := dataContainer.GetDataApdu().(driverModel.ApduDataOther)
			if !ok {
				return false
			}
			propertyDescriptionResponse, ok := dataApduOther.GetExtendedApdu().(driverModel.ApduDataExtPropertyDescriptionResponse)
			if !ok {
				return false
			}
			return propertyDescriptionResponse.GetObjectIndex() == objectId && propertyDescriptionResponse.GetPropertyId() == propertyId
		},
		func(message spi.Message) error {
			tunnelingRequest := message.(driverModel.TunnelingRequest)
			lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
			dataFrameExt := lDataInd.GetDataFrame().(driverModel.LDataExtended)
			dataContainer := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
			dataApduOther := dataContainer.GetDataApdu().(driverModel.ApduDataOther)
			propertyDescriptionResponse := dataApduOther.GetExtendedApdu().(driverModel.ApduDataExtPropertyDescriptionResponse)

			result <- deviceResponse[driverModel.ApduDataExtPropertyDescriptionResponse]{propertyDescriptionResponse, lDataInd.GetDataFrame().GetErrorFlag()}
			return nil
		},
		func(err error) error {
			// If this is a timeout, do a check if the connection requires a reconnection
			var timeoutError utils.TimeoutError
			if errors.As(err, &timeoutError) {
				m.handleTimeout()
			}
			errorResult <- errors.Wrapf(err, "got error processing request")
			return nil
		},
	); err != nil {
		return nil, errors.Wrap(err, "got error sending property description read request")
	}

	select {
	case response := <-result:
		if err := m.acknowledgeDeviceResponse(ctx, targetAddress, counter); err != nil {
			return nil, err
		}
		if response.errorFlag {
			return nil, errors.Errorf("error reading property description from device: %s", KnxAddressToString(targetAddress))
		}
		return response.response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

func (m *Connection) sendDeviceMemoryReadRequest(ctx context.Context, targetAddress driverModel.KnxAddress, address uint16, numBytes uint8) (driverModel.ApduDataMemoryResponse, error) {
	// Next, read the device descriptor so we know how we have to communicate with the device.
	counter := m.getNextCounter(targetAddress)

	// Send the property read request and wait for a confirmation that this property is readable.
	propertyReadRequest := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_LOW,
				false,
				false,
				false,
				6,
				0,
				driverModel.NewKnxAddress(0, 0, 0),
				KnxAddressToByteArray(targetAddress),
				driverModel.NewApduDataContainer(
					true,
					counter,
					driverModel.NewApduDataMemoryRead(numBytes, address),
				),
			),
		),
	)

	result := make(chan deviceResponse[driverModel.ApduDataMemoryResponse], 1)
	errorResult := make(chan error, 1)
	if err := m.messageCodec.SendRequest(
		ctx,
		"send_device_memory_read_request",
		propertyReadRequest,
		func(message spi.Message) bool {
			tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
			if !ok ||
				tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
				return false
			}
			lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
			if !ok {
				return false
			}
			dataFrameExt, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
			if !ok {
				return false
			}
			dataContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
			if !ok {
				return false
			}
			dataApduMemoryResponse, ok := dataContainer.GetDataApdu().(driverModel.ApduDataMemoryResponse)
			if !ok {
				return false
			}

			// Check if the address matches
			if !knxAddressEqual(dataFrameExt.GetSourceAddress(), targetAddress) {
				return false
			}
			// Check if the counter matches
			if dataFrameExt.GetApdu().GetCounter() != counter {
				return false
			}
			return dataApduMemoryResponse.GetAddress() == address
		},
		func(message spi.Message) error {
			tunnelingRequest := message.(driverModel.TunnelingRequest)
			lDataInd := tunnelingRequest.GetCemi().(driverModel.LDataInd)
			dataFrameExt := lDataInd.GetDataFrame().(driverModel.LDataExtended)
			dataContainer := dataFrameExt.GetApdu().(driverModel.ApduDataContainer)
			dataApduMemoryResponse := dataContainer.GetDataApdu().(driverModel.ApduDataMemoryResponse)

			result <- deviceResponse[driverModel.ApduDataMemoryResponse]{dataApduMemoryResponse, lDataInd.GetDataFrame().GetErrorFlag()}
			return nil
		},
		func(err error) error {
			// If this is a timeout, do a check if the connection requires a reconnection
			var timeoutError utils.TimeoutError
			if errors.As(err, &timeoutError) {
				m.handleTimeout()
			}
			errorResult <- errors.Wrap(err, "got error processing request")
			return nil
		},
	); err != nil {
		return nil, errors.Wrap(err, "got error sending memory read request")
	}

	select {
	case response := <-result:
		if err := m.acknowledgeDeviceResponse(ctx, targetAddress, counter); err != nil {
			return nil, err
		}
		if response.errorFlag {
			return nil, errors.Errorf("error reading memory from device: %s", KnxAddressToString(targetAddress))
		}
		return response.response, nil
	case errorResponse := <-errorResult:
		return nil, errorResponse
	case <-ctx.Done():
		// The codec reports a cancelled request only when its expire worker next runs: don't hold up the device
		// operation, which its caller waits for, until then.
		return nil, errors.Wrap(context.Cause(ctx), "cancelled while waiting for the device")
	}
}

// deviceResponse is a T_Data_Connected response of a device, handed from the expectation
// handler to the request waiting for it.
type deviceResponse[T any] struct {
	response  T
	errorFlag bool
}

// acknowledgeDeviceResponse sends the T_ACK for a T_Data_Connected response of a device and waits
// for the gateway to confirm it. It must never be called from an expectation handler: those run
// on the codec worker while it holds the expectation lock, which sending a request needs, so the
// worker would wait for itself, and with it every tunnelling ACK the gateway waits for.
func (m *Connection) acknowledgeDeviceResponse(ctx context.Context, targetAddress driverModel.KnxAddress, counter uint8) error {
	ackResult := make(chan error, 1)
	if err := m.sendDeviceAck(ctx, targetAddress, counter, func(err error) {
		select {
		case ackResult <- err:
		default:
		}
	}); err != nil {
		return errors.Wrapf(err, "error sending ack to device: %s", KnxAddressToString(targetAddress))
	}
	select {
	case err := <-ackResult:
		if err != nil {
			return errors.Wrapf(err, "error sending ack to device: %s", KnxAddressToString(targetAddress))
		}
		return nil
	case <-ctx.Done():
		return errors.Wrapf(ctx.Err(), "error sending ack to device: %s", KnxAddressToString(targetAddress))
	}
}

func (m *Connection) sendDeviceAck(ctx context.Context, targetAddress driverModel.KnxAddress, counter uint8, callback func(err error)) error {
	ack := driverModel.NewTunnelingRequest(
		driverModel.NewTunnelingRequestDataBlock(m.CommunicationChannelId, m.getNewSequenceCounter()),
		driverModel.NewLDataReq(
			0,
			nil,
			driverModel.NewLDataExtended(
				true,
				true,
				driverModel.CEMIPriority_SYSTEM,
				false,
				false,
				false,
				6,
				uint8(0),
				driverModel.NewKnxAddress(0, 0, 0), KnxAddressToByteArray(targetAddress),
				driverModel.NewApduControlContainer(true, counter, driverModel.NewApduControlAck()),
			),
		),
	)

	if err := m.messageCodec.SendRequest(
		ctx,
		"send_device_ack",
		ack,
		func(message spi.Message) bool {
			tunnelingRequest, ok := message.(driverModel.TunnelingRequest)
			if !ok ||
				tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
				return false
			}
			lDataCon, ok := tunnelingRequest.GetCemi().(driverModel.LDataCon)
			if !ok {
				return false
			}
			dataFrameExt, ok := lDataCon.GetDataFrame().(driverModel.LDataExtended)
			if !ok {
				return false
			}
			// Check if the addresses match
			if !knxAddressEqual(dataFrameExt.GetSourceAddress(), m.ClientKnxAddress) {
				return false
			}
			ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
			curTargetAddress := ByteArrayToKnxAddress(ctxForModel, dataFrameExt.GetDestinationAddress())
			if !knxAddressEqual(curTargetAddress, targetAddress) {
				return false
			}
			// Check if the counter matches
			if dataFrameExt.GetApdu().GetCounter() != counter {
				return false
			}
			controlContainer, ok := dataFrameExt.GetApdu().(driverModel.ApduControlContainer)
			if !ok {
				return false
			}
			_, ok = controlContainer.GetControlApdu().(driverModel.ApduControlAck)
			return ok
		},
		func(message spi.Message) error {
			callback(nil)
			return nil
		},
		func(err error) error {
			// If this is a timeout, do a check if the connection requires a reconnection
			var timeoutError utils.TimeoutError
			if errors.As(err, &timeoutError) {
				m.handleTimeout()
			}
			callback(errors.Wrap(err, "got error processing request"))
			return nil
		},
	); err != nil {
		return errors.Wrap(err, "got error sending ack request")
	}

	return nil
}
