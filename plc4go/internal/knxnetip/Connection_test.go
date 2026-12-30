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
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/udp"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// stubCodec is a minimal spi.MessageCodec test double. Only the methods which
// the connection-lifecycle actually needs are implemented; everything else is
// inherited from the (nil) embedded interface and would panic if it ever got
// called, which is exactly what we want from a test double.
type stubCodec struct {
	spi.MessageCodec

	mu                sync.Mutex
	transportInstance transports.TransportInstance
	sentRequests      []spi.Message
	accepts           []spi.AcceptsMessage
	// respond is invoked for every SendRequest. Returning an error makes the
	// codec report a send-failure, otherwise the (optional) reply is handed to
	// the handleMessage / handleError callbacks.
	respond func(message spi.Message, handleMessage spi.HandleMessage, handleError spi.HandleError) error
}

func (s *stubCodec) GetTransportInstance() transports.TransportInstance {
	return s.transportInstance
}

func (s *stubCodec) IsRunning() bool { return false }

func (s *stubCodec) Disconnect() error { return nil }

func (s *stubCodec) SendRequest(_ context.Context, _ string, message spi.Message, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) error {
	s.mu.Lock()
	s.sentRequests = append(s.sentRequests, message)
	s.accepts = append(s.accepts, acceptsMessage)
	respond := s.respond
	s.mu.Unlock()
	if respond == nil {
		return nil
	}
	return respond(message, handleMessage, handleError)
}

// newStubbedConnection builds a Connection which talks to a stubCodec. The udp
// transport-instance is never connected, it only supplies the local address the
// request-builders need.
func newStubbedConnection(t *testing.T, connectionOptions map[string][]string, respond func(message spi.Message, handleMessage spi.HandleMessage, handleError spi.HandleError) error) (*Connection, *stubCodec) {
	t.Helper()
	transportInstance := udp.NewTransportInstance(
		&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
	codec := &stubCodec{transportInstance: transportInstance, respond: respond}
	connection := &Connection{
		messageCodec: codec,
		options:      connectionOptions,
		metadata:     &ConnectionMetadata{},
		log:          testutils.ProduceTestingLogger(t),
	}
	return connection, codec
}

func respondWithConnectionState(status driverModel.Status) func(spi.Message, spi.HandleMessage, spi.HandleError) error {
	return func(_ spi.Message, handleMessage spi.HandleMessage, _ spi.HandleError) error {
		return handleMessage(driverModel.NewConnectionStateResponse(1, status))
	}
}

func Test_Connection_IsConnected(t *testing.T) {
	t.Run("no codec at all", func(t *testing.T) {
		connection := &Connection{log: testutils.ProduceTestingLogger(t)}
		assert.False(t, connection.IsConnected())
	})
	t.Run("gateway answers", func(t *testing.T) {
		connection, codec := newStubbedConnection(t, nil, respondWithConnectionState(driverModel.Status_NO_ERROR))
		assert.True(t, connection.IsConnected(), "a successful ping means we are connected")
		require.Len(t, codec.sentRequests, 1)
		assert.IsType(t, driverModel.NewConnectionStateRequest(0, newTestHPAIControlEndpoint()), codec.sentRequests[0])
	})
	t.Run("gateway reports an error", func(t *testing.T) {
		connection, _ := newStubbedConnection(t, nil,
			func(_ spi.Message, _ spi.HandleMessage, handleError spi.HandleError) error {
				return handleError(errors.New("nope"))
			})
		assert.False(t, connection.IsConnected())
	})
	t.Run("sending fails", func(t *testing.T) {
		connection, _ := newStubbedConnection(t, nil,
			func(spi.Message, spi.HandleMessage, spi.HandleError) error {
				return errors.New("transport is gone")
			})
		assert.False(t, connection.IsConnected())
	})
	t.Run("invalidated connection", func(t *testing.T) {
		connection, codec := newStubbedConnection(t, nil, respondWithConnectionState(driverModel.Status_NO_ERROR))
		connection.invalidated.Store(true)
		assert.False(t, connection.IsConnected())
		assert.Empty(t, codec.sentRequests, "an invalidated connection must not even try to ping")
	})
}

func Test_Connection_connectionStateTimer(t *testing.T) {
	t.Run("start creates the ticker and stop tears it down", func(t *testing.T) {
		connection, _ := newStubbedConnection(t, nil, respondWithConnectionState(driverModel.Status_NO_ERROR))

		connection.startConnectionStateTimer()
		require.NotNil(t, connection.connectionStateTimer, "a keepalive ticker must be created on connect")
		require.NotNil(t, connection.quitConnectionStateTimer)
		quit := connection.quitConnectionStateTimer

		// Starting twice must not replace the running ticker.
		connection.startConnectionStateTimer()
		assert.True(t, quit == connection.quitConnectionStateTimer, "starting twice must not swap the quit channel")

		connection.stopConnectionStateTimer()
		assert.Nil(t, connection.connectionStateTimer)
		assert.Nil(t, connection.quitConnectionStateTimer)
		select {
		case <-quit:
		default:
			t.Error("the keepalive goroutine was never told to quit")
		}
		// Stopping twice must be safe.
		assert.NotPanics(t, connection.stopConnectionStateTimer)
		connection.wg.Wait()
	})
	// The keepalive used to be reset by interceptIncomingMessage, so on any installation
	// with group telegrams more often than every 60s the ConnectionStateRequest was never
	// sent and the gateway dropped the tunnel. The heartbeat has to run at a fixed rate.
	t.Run("incoming traffic must not postpone the keepalive", func(t *testing.T) {
		var keepalives atomic.Int32
		connection, _ := newStubbedConnection(t, nil,
			func(message spi.Message, handleMessage spi.HandleMessage, _ spi.HandleError) error {
				if _, ok := message.(driverModel.ConnectionStateRequest); ok {
					keepalives.Add(1)
				}
				return handleMessage(driverModel.NewConnectionStateResponse(1, driverModel.Status_NO_ERROR))
			})
		// Without a ticker the interceptor must be a no-op instead of a nil-dereference.
		assert.NotPanics(t, func() { connection.interceptIncomingMessage(nil) })

		connection.keepaliveInterval = 20 * time.Millisecond
		connection.startConnectionStateTimer()
		t.Cleanup(func() {
			connection.stopConnectionStateTimer()
			connection.wg.Wait()
		})

		// Feed the interceptor far more often than the keepalive interval.
		const wantKeepalives = 3
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && keepalives.Load() < wantKeepalives {
			assert.NotPanics(t, func() { connection.interceptIncomingMessage(nil) })
			time.Sleep(time.Millisecond)
		}
		assert.GreaterOrEqual(t, keepalives.Load(), int32(wantKeepalives),
			"the heartbeat has to run at a fixed interval, independent of the incoming traffic")
	})
	t.Run("keepalive sends a connection state request", func(t *testing.T) {
		var gotStatusRequest atomic.Bool
		connection, codec := newStubbedConnection(t, nil,
			func(message spi.Message, handleMessage spi.HandleMessage, _ spi.HandleError) error {
				if _, ok := message.(driverModel.ConnectionStateRequest); ok {
					gotStatusRequest.Store(true)
				}
				return handleMessage(driverModel.NewConnectionStateResponse(1, driverModel.Status_NO_ERROR))
			})
		connection.CommunicationChannelId = 42

		connection.sendKeepalive(t.Context())

		assert.True(t, gotStatusRequest.Load())
		require.Len(t, codec.sentRequests, 1)
		connectionStateRequest, ok := codec.sentRequests[0].(driverModel.ConnectionStateRequest)
		require.True(t, ok)
		assert.Equal(t, uint8(42), connectionStateRequest.GetCommunicationChannelId())
	})
	t.Run("keepalive survives a failing gateway", func(t *testing.T) {
		connection, _ := newStubbedConnection(t, nil,
			func(spi.Message, spi.HandleMessage, spi.HandleError) error {
				return errors.New("gateway is gone")
			})
		assert.NotPanics(t, func() { connection.sendKeepalive(t.Context()) })
	})
}

func Test_Connection_getTunnelConnectionType(t *testing.T) {
	tests := []struct {
		name    string
		options map[string][]string
		want    driverModel.KnxLayer
	}{
		{"no option", nil, driverModel.KnxLayer_TUNNEL_LINK_LAYER},
		{"empty option", map[string][]string{"connection-type": {}}, driverModel.KnxLayer_TUNNEL_LINK_LAYER},
		{"link layer", map[string][]string{"connection-type": {"LINK_LAYER"}}, driverModel.KnxLayer_TUNNEL_LINK_LAYER},
		{"lowercase", map[string][]string{"connection-type": {"link_layer"}}, driverModel.KnxLayer_TUNNEL_LINK_LAYER},
		{"raw", map[string][]string{"connection-type": {"RAW"}}, driverModel.KnxLayer_TUNNEL_RAW},
		{"busmonitor", map[string][]string{"connection-type": {"BUSMONITOR"}}, driverModel.KnxLayer_TUNNEL_BUSMONITOR},
		{"prefixed", map[string][]string{"connection-type": {"TUNNEL_BUSMONITOR"}}, driverModel.KnxLayer_TUNNEL_BUSMONITOR},
		{"garbage falls back", map[string][]string{"connection-type": {"nonsense"}}, driverModel.KnxLayer_TUNNEL_LINK_LAYER},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connection, _ := newStubbedConnection(t, tt.options, nil)
			assert.Equal(t, tt.want, connection.getTunnelConnectionType())
		})
	}
}

func Test_Connection_getRequestTimeout(t *testing.T) {
	tests := []struct {
		name    string
		options map[string][]string
		want    time.Duration
	}{
		{"no option", nil, defaultRequestTimeout},
		{"empty option", map[string][]string{"request-timeout-ms": {}}, defaultRequestTimeout},
		{"explicit value", map[string][]string{"request-timeout-ms": {"1500"}}, 1500 * time.Millisecond},
		{"zero falls back", map[string][]string{"request-timeout-ms": {"0"}}, defaultRequestTimeout},
		{"garbage falls back", map[string][]string{"request-timeout-ms": {"soon"}}, defaultRequestTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connection, _ := newStubbedConnection(t, tt.options, nil)
			assert.Equal(t, tt.want, connection.getRequestTimeout())
		})
	}
}

func Test_Connection_getNatMode(t *testing.T) {
	tests := []struct {
		name    string
		options map[string][]string
		want    bool
	}{
		{"no option", nil, false},
		{"empty option", map[string][]string{"nat-mode": {}}, false},
		{"true", map[string][]string{"nat-mode": {"true"}}, true},
		{"uppercase true", map[string][]string{"nat-mode": {"TRUE"}}, true},
		{"numeric 1", map[string][]string{"nat-mode": {"1"}}, true},
		{"trimmed true", map[string][]string{"nat-mode": {" true "}}, true},
		{"false", map[string][]string{"nat-mode": {"false"}}, false},
		{"numeric 0", map[string][]string{"nat-mode": {"0"}}, false},
		{"empty string falls back", map[string][]string{"nat-mode": {""}}, false},
		{"garbage falls back", map[string][]string{"nat-mode": {"maybe"}}, false},
		{"repeated last false wins", map[string][]string{"nat-mode": {"true", "false"}}, false},
		{"repeated last true wins", map[string][]string{"nat-mode": {"false", "true"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connection, _ := newStubbedConnection(t, tt.options, nil)
			assert.Equal(t, tt.want, connection.getNatMode())
		})
	}
}

func Test_Connection_clientEndpoint(t *testing.T) {
	t.Run("nat-mode true returns 0.0.0.0:0", func(t *testing.T) {
		connection, _ := newStubbedConnection(t, map[string][]string{"nat-mode": {"true"}}, nil)
		ip, port, err := connection.clientEndpoint()
		require.NoError(t, err)
		assert.Equal(t, []byte{0, 0, 0, 0}, ip.GetAddr())
		assert.Equal(t, uint16(0), port)
	})

	t.Run("nat-mode false normalizes IPv4-mapped local address to 4 bytes", func(t *testing.T) {
		ti := udp.NewTransportInstance(&net.UDPAddr{IP: net.IPv4(192, 168, 250, 88), Port: 54321}, nil, false, nil)
		connection := NewConnection(ti, map[string][]string{"nat-mode": {"false"}}, NewTagHandler())
		ip, port, err := connection.clientEndpoint()
		require.NoError(t, err)
		assert.Equal(t, []byte{192, 168, 250, 88}, ip.GetAddr())
		assert.Equal(t, uint16(54321), port)
	})

	t.Run("nat-mode false rejects nil local address", func(t *testing.T) {
		ti := udp.NewTransportInstance(nil, nil, false, nil)
		connection := NewConnection(ti, nil, NewTagHandler())
		_, _, err := connection.clientEndpoint()
		require.Error(t, err)
		assert.ErrorContains(t, err, "error getting local address")
	})

	t.Run("nat-mode false rejects non-IPv4 local address", func(t *testing.T) {
		ti := udp.NewTransportInstance(&net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 3671}, nil, false, nil)
		connection := NewConnection(ti, nil, NewTagHandler())
		_, _, err := connection.clientEndpoint()
		require.Error(t, err)
		assert.ErrorContains(t, err, "not an IPv4 address")
	})

	t.Run("nat-mode false rejects out-of-range port", func(t *testing.T) {
		ti := udp.NewTransportInstance(&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 70000}, nil, false, nil)
		connection := NewConnection(ti, nil, NewTagHandler())
		_, _, err := connection.clientEndpoint()
		require.Error(t, err)
		assert.ErrorContains(t, err, "port 70000 out of range")
	})
}

// Test_ConnectionMetadata_GetConnectionAttributes guards against the copy-paste
// bug which rendered the multicast- and mac-address from the serial number.
func Test_ConnectionMetadata_GetConnectionAttributes(t *testing.T) {
	metadata := &ConnectionMetadata{
		KnxMedium:              driverModel.KnxMedium_MEDIUM_TP1,
		GatewayName:            "gateway",
		GatewayKnxAddress:      "1.1.0",
		ClientKnxAddress:       "1.1.255",
		ProjectNumber:          1,
		InstallationNumber:     2,
		DeviceSerialNumber:     []byte{1, 2, 3, 4, 5, 6},
		DeviceMulticastAddress: []byte{224, 0, 23, 12},
		DeviceMacAddress:       []byte{10, 20, 30, 40, 50, 60},
		SupportedServices:      []string{"core", "tunneling"},
	}

	attributes := metadata.GetConnectionAttributes()

	assert.Equal(t, "1 2 3 4 5 6", attributes["DeviceSerialNumber"])
	assert.Equal(t, "224.0.23.12", attributes["DeviceMulticastAddress"])
	assert.Equal(t, "10:20:30:40:50:60", attributes["DeviceMacAddress"])
	assert.Equal(t, "core, tunneling", attributes["SupportedServices"])
}

// A T_ACK is sent for a T_Data_Connected, and for nothing else (KNX 3/3/4, transport layer):
// not for an unnumbered T_Data_Individual, and not for a control PDU like a T_ACK, T_NAK or
// T_Connect, which would answer the device's acknowledgement with one of ours.
func Test_Connection_handleIncomingTunnelingRequest_acknowledgesOnlyConnectedData(t *testing.T) {
	device := driverModel.NewKnxAddress(1, 1, 5)
	client := driverModel.NewKnxAddress(1, 1, 250)
	frameTo := func(apdu driverModel.Apdu) driverModel.TunnelingRequest {
		return driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, device, KnxAddressToByteArray(client), apdu)))
	}
	descriptor := driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0})
	for _, test := range []struct {
		name    string
		apdu    driverModel.Apdu
		wantAck bool
	}{
		{"T_Data_Connected", driverModel.NewApduDataContainer(true, 3, descriptor), true},
		{"T_Data_Individual", driverModel.NewApduDataContainer(false, 0, descriptor), false},
		{"T_ACK", driverModel.NewApduControlContainer(true, 3, driverModel.NewApduControlAck()), false},
		{"T_NAK", driverModel.NewApduControlContainer(true, 3, driverModel.NewApduControlNack()), false},
		{"T_Connect", driverModel.NewApduControlContainer(false, 0, driverModel.NewApduControlConnect()), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			connection, codec := newStubbedConnection(t, nil, nil)
			connection.ClientKnxAddress = client
			connection.CommunicationChannelId = 1

			connection.handleIncomingTunnelingRequest(t.Context(), frameTo(test.apdu))
			connection.wg.Wait()

			if !test.wantAck {
				assert.Empty(t, codec.sentRequests)
				return
			}
			require.Len(t, codec.sentRequests, 1)
			frame := codec.sentRequests[0].(driverModel.TunnelingRequest).GetCemi().(driverModel.LDataReq).GetDataFrame().(driverModel.LDataExtended)
			ack, ok := frame.GetApdu().(driverModel.ApduControlContainer)
			require.True(t, ok)
			assert.IsType(t, driverModel.NewApduControlAck(), ack.GetControlApdu())
			assert.Equal(t, uint8(3), ack.GetCounter())
			assert.Equal(t, KnxAddressToByteArray(device), frame.GetDestinationAddress())
		})
	}
}

// The expectations of a device disconnect and of an authorization type-asserted the frames they
// were offered without checking: the confirmation of any other control PDU to the same device,
// or any L_Data.con at all, panicked the codec worker, which lost the frame.
func Test_Connection_deviceExpectationsDontPanicOnOtherFrames(t *testing.T) {
	device := driverModel.NewKnxAddress(1, 1, 5)
	client := driverModel.NewKnxAddress(1, 1, 250)
	confirmation := func(apdu driverModel.Apdu) driverModel.TunnelingRequest {
		return driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataCon(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, client, KnxAddressToByteArray(device), apdu)))
	}
	ackConfirmation := confirmation(driverModel.NewApduControlContainer(true, 0, driverModel.NewApduControlAck()))

	// Nothing answers: each request fails right after it was sent.
	connection, codec := newStubbedConnection(t, nil, func(_ spi.Message, _ spi.HandleMessage, handleError spi.HandleError) error {
		return handleError(errors.New("no answer"))
	})
	connection.ClientKnxAddress = client
	connection.CommunicationChannelId = 1
	connection.DeviceConnections = map[uint16]*KnxDeviceConnection{}
	connection.addDeviceConnection(&KnxDeviceConnection{address: device})

	_, _ = connection.sendDeviceDisconnectionRequest(t.Context(), device)
	_, _ = connection.sendDeviceAuthentication(t.Context(), device, 0, []byte{1, 2, 3, 4})
	require.Len(t, codec.accepts, 2)
	for _, accepts := range codec.accepts {
		assert.NotPanics(t, func() {
			assert.False(t, accepts(ackConfirmation))
		})
	}
	assert.True(t, codec.accepts[0](confirmation(driverModel.NewApduControlContainer(false, 0, driverModel.NewApduControlDisconnect()))))
}

// blockingKeepaliveCodec holds every ConnectionStateRequest until the request's context ends and
// answers the DisconnectRequest right away.
type blockingKeepaliveCodec struct {
	*stubCodec
	keepaliveSent  chan struct{}
	keepaliveEnded atomic.Bool
}

func (c *blockingKeepaliveCodec) IsRunning() bool { return false }

func (c *blockingKeepaliveCodec) SendRequest(ctx context.Context, interactionInfo string, message spi.Message, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) error {
	switch message.(type) {
	case driverModel.ConnectionStateRequest:
		close(c.keepaliveSent)
		<-ctx.Done()
		c.keepaliveEnded.Store(true)
		return ctx.Err()
	case driverModel.DisconnectRequest:
		return handleMessage(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
	}
	return c.stubCodec.SendRequest(ctx, interactionInfo, message, acceptsMessage, handleMessage, handleError)
}

// Close stopped the keepalive ticker but did not wait for the keepalive sender: one in the middle
// of a ConnectionStateRequest kept running, up to the request timeout, after Close returned and
// the codec was disconnected.
func Test_Connection_Close_waitsForTheKeepaliveSender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		connection, stub := newStubbedConnection(t, nil, nil)
		codec := &blockingKeepaliveCodec{stubCodec: stub, keepaliveSent: make(chan struct{})}
		connection.messageCodec = codec
		connection.keepaliveInterval = time.Second
		connection.startConnectionStateTimer()
		<-codec.keepaliveSent

		_ = connection.Close()

		assert.True(t, codec.keepaliveEnded.Load(), "Close returned while the keepalive sender was still running")
		connection.wg.Wait()
	})
}

// closeWaitCodec answers DisconnectRequest right away, refuses requests with a done context,
// and lets a test block a specific interaction (like an unsolicited T_ACK) on a gate channel.
type closeWaitCodec struct {
	spi.MessageCodec
	transportInstance transports.TransportInstance

	ackStarted chan struct{}
	ackRelease chan struct{}
	ackDone    atomic.Bool
}

func (c *closeWaitCodec) GetTransportInstance() transports.TransportInstance {
	return c.transportInstance
}

func (c *closeWaitCodec) IsRunning() bool { return false }

func (c *closeWaitCodec) SendRequest(ctx context.Context, interactionInfo string, message spi.Message, _ spi.AcceptsMessage, handleMessage spi.HandleMessage, _ spi.HandleError) error {
	if err := ctx.Err(); err != nil {
		return errors.Wrap(err, "Not sending message as context is aborted")
	}
	if _, ok := message.(driverModel.DisconnectRequest); ok {
		return handleMessage(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
	}
	if interactionInfo == "send_device_ack" && c.ackStarted != nil {
		close(c.ackStarted)
		<-c.ackRelease
		c.ackDone.Store(true)
	}
	return nil
}

// Close did not wait for its wait group: workers on Connection.wg (in-flight device operations,
// group reads, and incoming tunneling handlers) kept running after Close returned, and operations
// using context.Background() never even got cancelled.
func Test_Connection_Close_waitsForAllWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		codec := &closeWaitCodec{
			transportInstance: transportInstance,
			ackStarted:        make(chan struct{}),
			ackRelease:        make(chan struct{}),
		}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}

		// Start an incoming tunneling handler blocked in sendDeviceAck, plus a DeviceConnect
		// and ReadGroupAddress with uncancelled caller contexts.
		frame := driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, device, KnxAddressToByteArray(client),
				driverModel.NewApduDataContainer(true, 1, driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0})))))
		connection.handleIncomingTunnelingRequest(t.Context(), frame)
		<-codec.ackStarted

		connectResults := connection.DeviceConnect(t.Context(), device)
		usint := driverModel.KnxDatapointType_USINT
		readResults := connection.ReadGroupAddress(t.Context(), []byte{0x09, 0x01}, &usint)
		synctest.Wait()

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- connection.Close()
		}()
		synctest.Wait()

		select {
		case err := <-closeDone:
			t.Fatalf("Close returned (%v) while a worker on wg was still running", err)
		default:
		}

		close(codec.ackRelease)
		require.NoError(t, <-closeDone)
		assert.True(t, codec.ackDone.Load(), "Close must not return until every wg worker has ended")

		connectResult := <-connectResults
		assert.Error(t, connectResult.err, "in-flight DeviceConnect must fail once the connection closes")
		readResult := <-readResults
		assert.Error(t, readResult.err, "in-flight ReadGroupAddress must fail once the connection closes")
	})
}

// Starting new workers on Connection.wg concurrently with or after Close must never panic with a
// WaitGroup reuse error, and every channel-returning operation must still deliver an error result.
func Test_Connection_Close_guardsAgainstNewWorkersAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		codec := &closeWaitCodec{transportInstance: transportInstance}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}

		// Concurrent Close calls and concurrent operations must not race or panic.
		var callers sync.WaitGroup
		callers.Go(func() { _ = connection.Close() })
		callers.Go(func() { _ = connection.Close() })
		for range 4 {
			callers.Go(func() {
				<-connection.DeviceConnect(t.Context(), device)
			})
		}
		callers.Wait()

		// After Close has returned, every operation fails promptly without spawning on wg.
		usint := driverModel.KnxDatapointType_USINT
		assert.Error(t, (<-connection.DeviceConnect(t.Context(), device)).err)
		assert.Error(t, (<-connection.DeviceDisconnect(t.Context(), device)).err)
		assert.Error(t, (<-connection.DeviceAuthenticate(t.Context(), device, []byte{1, 2, 3, 4})).err)
		assert.Error(t, (<-connection.DeviceReadProperty(t.Context(), device, 0, 56, 1, 1)).err)
		assert.Error(t, (<-connection.DeviceReadPropertyDescriptor(t.Context(), device, 0, 56)).err)
		assert.Error(t, (<-connection.DeviceReadMemory(t.Context(), device, 0x4000, 1, &usint)).err)
		assert.Error(t, (<-connection.ReadGroupAddress(t.Context(), []byte{0x09, 0x01}, &usint)).err)
		assert.Error(t, (<-connection.WriteGroupAddress(t.Context(), []byte{0x09, 0x01}, &usint, spiValues.NewPlcUSINT(1))).err)

		writeReq, err := connection.WriteRequestBuilder().AddTagAddress("g", "1/1/1:USINT", uint8(1)).Build()
		require.NoError(t, err)
		assert.Error(t, (<-writeReq.Execute(t.Context())).GetErr())

		connection.startConnectionStateTimer()
		assert.Nil(t, connection.connectionStateTimer, "startConnectionStateTimer must be a no-op after Close")
		connection.handleIncomingTunnelingRequest(t.Context(), driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, device, KnxAddressToByteArray(client),
				driverModel.NewApduDataContainer(true, 1, driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0}))))))
	})
}

// Calling Close() from inside a subscription event consumer used to deadlock because
// handleIncomingTunnelingRequest ran the consumer synchronously on Connection.wg while Close()
// waited on Connection.wg.
func Test_Connection_Close_fromSubscriptionConsumerDoesNotDeadlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		codec := &closeWaitCodec{transportInstance: transportInstance}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			options:                map[string][]string{"group-address-num-levels": {"3"}},
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			valueCache:             map[uint16][]byte{},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}
		subscriber := NewSubscriber(connection, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
		handles := subscribe(t, connection, subscriber, apiModel.SubscriptionEvent, map[string]string{
			"switch": "1/2/3:DPT_Switch",
		})

		closedFromConsumer := make(chan error, 1)
		handles["switch"].Register(func(_ apiModel.PlcSubscriptionEvent) {
			closedFromConsumer <- connection.Close()
		})

		frame := driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
				false, false, true, 6, 0, device, groupAddress123,
				driverModel.NewApduDataContainer(false, 0, driverModel.NewApduDataGroupValueWrite(1, nil)))))
		connection.handleIncomingTunnelingRequest(t.Context(), frame)

		require.NoError(t, <-closedFromConsumer)
		synctest.Wait()
	})
}

// Close() must cancel and drain in-flight caller operations (like DeviceConnect) BEFORE snapshotting
// DeviceConnections and sending T_Disconnect + gateway DISCONNECT, so no in-flight DeviceConnect
// can register a device after the snapshot or send frames after gateway DISCONNECT.
func Test_Connection_Close_drainsInFlightDeviceConnectBeforeGatewayDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5)}
		connection := newBrowseTestConnection(t, device)
		var mu sync.Mutex
		var events []string
		record := func(event string) {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, event)
		}
		baseCodec := connection.messageCodec
		connection.messageCodec = &funcCodec{
			MessageCodec: baseCodec,
			transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					record("gateway_disconnect")
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				}
				if info == "send_device_disconnection_request" {
					record("device_disconnect")
				}
				return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
			},
		}

		// DeviceConnect confirms T_Connect, registers the device, and blocks waiting on DeviceDescriptor_Read.
		connectRes := connection.DeviceConnect(t.Context(), device.address)
		synctest.Wait()
		require.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read"}, device.requests())

		require.NoError(t, connection.Close())
		res := <-connectRes
		assert.Error(t, res.err)
		_, stillConnected := connection.getDeviceConnection(device.address)
		assert.False(t, stillConnected, "registered device must be disconnected and removed by Close")
		mu.Lock()
		gotEvents := append([]string(nil), events...)
		mu.Unlock()
		assert.Equal(t, []string{"device_disconnect", "gateway_disconnect"}, gotEvents,
			"device T_Disconnect must run after DeviceConnect unwound and before gateway DISCONNECT")
	})
}

// funcCodec delegates SendRequest to a test-provided callback and reports IsRunning() == false.
type funcCodec struct {
	spi.MessageCodec
	transport   transports.TransportInstance
	connectErr  error
	send        func(ctx context.Context, info string, msg spi.Message) error
	sendRequest func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error
}

func (c *funcCodec) GetTransportInstance() transports.TransportInstance { return c.transport }
func (c *funcCodec) IsRunning() bool                                    { return false }
func (c *funcCodec) Connect(context.Context) error                      { return c.connectErr }
func (c *funcCodec) Disconnect() error                                  { return nil }
func (c *funcCodec) Send(ctx context.Context, info string, msg spi.Message) error {
	if c.send != nil {
		return c.send(ctx, info, msg)
	}
	return nil
}
func (c *funcCodec) SendRequest(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
	return c.sendRequest(ctx, info, msg, acc, hm, he)
}

// Connect() called while a previous Close() is still waiting on its WaitGroup must wait for that
// Close() to complete before resetting lifecycle state or starting new workers.
func Test_Connection_Connect_waitsForInFlightClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		ackStarted := make(chan struct{})
		ackRelease := make(chan struct{})
		connectEntered := make(chan struct{})
		var closeFinished atomic.Bool

		codec := &funcCodec{
			transport:  transportInstance,
			connectErr: errors.New("stop after waiting for close"),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				}
				if info == "send_device_ack" {
					close(ackStarted)
					<-ackRelease
				}
				return nil
			},
		}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}

		frame := driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, device, KnxAddressToByteArray(client),
				driverModel.NewApduDataContainer(true, 1, driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0})))))
		connection.handleIncomingTunnelingRequest(t.Context(), frame)
		<-ackStarted

		closeDone := make(chan error, 1)
		go func() {
			err := connection.Close()
			closeFinished.Store(true)
			closeDone <- err
		}()
		synctest.Wait()

		connectDone := make(chan error, 1)
		go func() {
			close(connectEntered)
			connectDone <- connection.Connect(t.Context())
		}()
		<-connectEntered
		synctest.Wait()

		select {
		case err := <-connectDone:
			t.Fatalf("Connect returned (%v) while Close was still waiting on wg", err)
		default:
		}
		assert.False(t, closeFinished.Load())

		close(ackRelease)
		require.NoError(t, <-closeDone)
		assert.ErrorContains(t, <-connectDone, "stop after waiting for close")
	})
}

// Concurrent and repeat Close() calls must receive the first Close()'s error rather than nil.
func Test_Connection_Close_propagatesFirstErrorToConcurrentAndRepeatCallers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		disconnectStarted := make(chan struct{})
		disconnectRelease := make(chan struct{})
		codec := &funcCodec{
			transport: transportInstance,
			sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, _ spi.HandleError) error {
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					close(disconnectStarted)
					<-disconnectRelease
					return errors.New("gateway disconnect failed")
				}
				return nil
			},
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			log:               testutils.ProduceTestingLogger(t),
		}

		err1 := make(chan error, 1)
		err2 := make(chan error, 1)
		go func() { err1 <- connection.Close() }()
		<-disconnectStarted
		go func() { err2 <- connection.Close() }()
		synctest.Wait()

		close(disconnectRelease)
		firstErr := <-err1
		secondErr := <-err2
		thirdErr := connection.Close()

		require.ErrorContains(t, firstErr, "gateway disconnect failed")
		require.ErrorContains(t, secondErr, "gateway disconnect failed")
		require.ErrorContains(t, thirdErr, "gateway disconnect failed")
	})
}

// Concurrent Connect() and Close() must serialize/couple cleanly: Close() cancels an in-flight
// Connect(), tears down any opened codec/tunnel, and Connect() returns an error instead of
// returning nil with a leaked socket/tunnel.
func Test_Connection_Connect_concurrentCloseTearsDownAndReturnsError(t *testing.T) {
	t.Run("Close cancels Connect during SearchRequest", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			transportInstance := udp.NewTransportInstance(
				&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
			searchStarted := make(chan struct{})
			var codecRunning atomic.Bool
			var disconnectCalls atomic.Int32
			var gatewayDisconnects atomic.Int32
			codec := &funcCodec{
				transport: transportInstance,
				sendRequest: func(ctx context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						close(searchStarted)
						return nil // waits for ctx.Done()
					case driverModel.DisconnectRequest:
						gatewayDisconnects.Add(1)
						return errors.New("unexpected disconnect")
					}
					return nil
				},
			}
			c := &lifecycleCodec{
				funcCodec:   codec,
				running:     &codecRunning,
				disconnects: &disconnectCalls,
			}
			connection := &Connection{
				messageCodec:      c,
				metadata:          &ConnectionMetadata{},
				DeviceConnections: map[uint16]*KnxDeviceConnection{},
				log:               testutils.ProduceTestingLogger(t),
			}

			connectErr := make(chan error, 1)
			go func() { connectErr <- connection.Connect(t.Context()) }()
			<-searchStarted

			require.NoError(t, connection.Close())
			assert.Error(t, <-connectErr)
			assert.False(t, codecRunning.Load(), "codec must be disconnected")
			assert.GreaterOrEqual(t, disconnectCalls.Load(), int32(1))
			assert.Equal(t, int32(0), gatewayDisconnects.Load(), "no gateway DISCONNECT when no tunnel was opened")
		})
	})

	t.Run("Close right after ConnectionResponse releases tunnel and fails Connect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			transportInstance := udp.NewTransportInstance(
				&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
			var codecRunning atomic.Bool
			var disconnectCalls atomic.Int32
			var gatewayDisconnects atomic.Int32
			connectRespHook := make(chan struct{})
			releaseConnectResp := make(chan struct{})

			searchResp := driverModel.NewSearchResponse(
				driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
				driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
					driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
					driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
				driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
			)
			connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
				driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
				driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
			)

			codec := &funcCodec{
				transport: transportInstance,
				sendRequest: func(ctx context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						close(connectRespHook)
						<-releaseConnectResp
						return hm(connResp)
					case driverModel.DisconnectRequest:
						gatewayDisconnects.Add(1)
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			}
			c := &lifecycleCodec{
				funcCodec:   codec,
				running:     &codecRunning,
				disconnects: &disconnectCalls,
				incoming:    make(chan spi.Message, 1),
			}
			connection := &Connection{
				messageCodec:             c,
				metadata:                 &ConnectionMetadata{},
				DeviceConnections:        map[uint16]*KnxDeviceConnection{},
				lateConnectResponseGrace: time.Second,
				log:                      testutils.ProduceTestingLogger(t),
			}

			connectErr := make(chan error, 1)
			go func() { connectErr <- connection.Connect(t.Context()) }()
			<-connectRespHook

			closeErr := make(chan error, 1)
			go func() { closeErr <- connection.Close() }()
			synctest.Wait()
			close(releaseConnectResp)

			require.NoError(t, <-closeErr)
			assert.Error(t, <-connectErr, "Connect must not return nil after concurrent Close")
			assert.False(t, codecRunning.Load(), "codec must be disconnected")
			assert.Equal(t, int32(1), gatewayDisconnects.Load(), "the late-assigned tunnel must be released once")
		})
	})
}

type lifecycleCodec struct {
	*funcCodec
	running     *atomic.Bool
	disconnects *atomic.Int32
	incoming    chan spi.Message
}

func (c *lifecycleCodec) IsRunning() bool { return c.running.Load() }
func (c *lifecycleCodec) Connect(context.Context) error {
	c.running.Store(true)
	return nil
}
func (c *lifecycleCodec) Disconnect() error {
	c.running.Store(false)
	c.disconnects.Add(1)
	return nil
}
func (c *lifecycleCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return c.incoming }

// Reader.Read runs on Connection.opWg with a context linked to opsCtx, so Connection.Close()
// cancels and drains an in-flight wildcard group-address read instead of letting it loop 256
// addresses or return OK.
func Test_Reader_Read_unblocksOnConnectionClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		var groupReadRequests atomic.Int32
		codec := &funcCodec{
			transport: transportInstance,
			sendRequest: func(ctx context.Context, info string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				}
				if info == "send_group_address_read_request" {
					groupReadRequests.Add(1)
				}
				return nil // silent bus
			},
		}
		connection := &Connection{
			messageCodec:           codec,
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			valueCache:             map[uint16][]byte{},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       driverModel.NewKnxAddress(1, 1, 250),
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}

		readReq, err := connection.ReadRequestBuilder().AddTagAddress("all", "1/2/*:DPT_Switch").Build()
		require.NoError(t, err)
		readResCh := readReq.Execute(t.Context())
		synctest.Wait()
		require.Equal(t, int32(1), groupReadRequests.Load())

		require.NoError(t, connection.Close())
		readRes := <-readResCh
		require.NoError(t, readRes.GetErr())
		assert.Equal(t, apiModel.PlcResponseCode_REQUEST_TIMEOUT, readRes.GetResponse().GetResponseCode("all"))
		assert.Equal(t, int32(1), groupReadRequests.Load(), "wildcard read must stop immediately on Close, not loop 256 addresses")

		// A new Read after Close must immediately return an error without spawning on opWg.
		postCloseRes := <-readReq.Execute(t.Context())
		assert.Error(t, postCloseRes.GetErr())
	})
}

// Close cancels the caller operations as it marks the connection closing. An operation that runs
// into the closing connection (a nested operation it starts is refused) must find its own context
// done already. The cancellation used to come later in Close and through a context.AfterFunc
// goroutine: in between, a wildcard read took its refused group reads for addresses without a
// value, went through the rest of the range and reported OK.
func Test_Connection_Close_cancelsOperationsBeforeRefusingNewOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		codec := &funcCodec{
			transport: transportInstance,
			sendRequest: func(ctx context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				}
				return nil
			},
		}
		connection := &Connection{
			messageCodec:           codec,
			valueCache:             map[uint16][]byte{},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       driverModel.NewKnxAddress(1, 1, 250),
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}
		// Close waits for the keepalive sender after marking the connection closing: hold it there.
		keepaliveDone := make(chan struct{})
		connection.connectionStateTimer = time.NewTicker(time.Hour)
		connection.quitConnectionStateTimer = make(chan struct{})
		connection.cancelKeepalive = func() {}
		connection.keepaliveDone = keepaliveDone

		check := make(chan struct{})
		type outcome struct {
			refused bool
			err     error
		}
		outcomes := make(chan outcome, 1)
		require.True(t, connection.startOperation(t.Context(), func(ctx context.Context) {
			<-check
			refused := !connection.startOperation(ctx, func(context.Context) {})
			outcomes <- outcome{refused: refused, err: ctx.Err()}
		}))
		closed := make(chan error, 1)
		go func() { closed <- connection.Close() }()
		synctest.Wait()
		require.True(t, connection.isClosing())

		close(check)
		got := <-outcomes
		assert.True(t, got.refused, "a closing connection starts no operation")
		assert.ErrorIs(t, got.err, context.Canceled, "the operation's context must be done once new operations are refused")

		close(keepaliveDone)
		require.NoError(t, <-closed)
	})
}

// Incoming GroupValueWrite telegrams must be delivered in strict FIFO order on a single serial
// consumer worker, and Close() called from inside a consumer must return cleanly and stop
// delivering queued follow-up events.
func Test_Connection_consumerDeliveryIsOrderedAndCloseSafe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		codec := &closeWaitCodec{transportInstance: transportInstance}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			options:                map[string][]string{"group-address-num-levels": {"3"}},
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			valueCache:             map[uint16][]byte{},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}
		subscriber := NewSubscriber(connection, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
		handles := subscribe(t, connection, subscriber, apiModel.SubscriptionEvent, map[string]string{
			"val": "1/2/3:USINT",
		})

		var received []uint8
		closeErrCh := make(chan error, 1)
		handles["val"].Register(func(event apiModel.PlcSubscriptionEvent) {
			v := event.GetValue("val").GetUint8()
			received = append(received, v)
			if v == 3 {
				closeErrCh <- connection.Close()
			}
		})

		for v := uint8(1); v <= 5; v++ {
			frame := driverModel.NewTunnelingRequest(
				driverModel.NewTunnelingRequestDataBlock(1, v),
				driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
					false, false, true, 6, 0, device, groupAddress123,
					driverModel.NewApduDataContainer(false, 0, driverModel.NewApduDataGroupValueWrite(0, []byte{v})))))
			connection.handleIncomingTunnelingRequest(t.Context(), frame)
		}

		require.NoError(t, <-closeErrCh)
		connection.consumerWg.Wait()
		assert.Equal(t, []uint8{1, 2, 3}, received, "events must arrive in FIFO order and stop once Close() starts")
	})
}

// Concurrent DeviceConnect calls to the same address must single-flight so only one T_Connect is
// sent and no caller ever sees a half-initialized KnxDeviceConnection (zero descriptor/maxApdu).
func Test_Connection_DeviceConnect_concurrentSingleFlightNoHalfInitializedState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{
			address:     driverModel.NewKnxAddress(1, 1, 5),
			answersData: true,
			properties:  map[[3]uint16][]byte{{0, 56, 1}: {0x00, 0x3C}},
		}
		connection := newBrowseTestConnection(t, device)
		descriptorStarted := make(chan struct{})
		releaseDescriptor := make(chan struct{})
		baseCodec := connection.messageCodec
		connection.messageCodec = &funcCodec{
			MessageCodec: baseCodec,
			transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
				if info == "send_device_descriptor_read_request" {
					close(descriptorStarted)
					<-releaseDescriptor
				}
				return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
			},
		}

		ch1 := connection.DeviceConnect(t.Context(), device.address)
		<-descriptorStarted

		// While ch1 is mid-initialization, getDeviceConnection must hide the half-built entry
		// and concurrent DeviceConnect callers must wait instead of returning zero fields.
		_, visible := connection.getDeviceConnection(device.address)
		assert.False(t, visible, "half-initialized device connection must not be exposed")

		const extraCallers = 3
		others := make([]<-chan KnxDeviceConnectResult, extraCallers)
		for i := range others {
			others[i] = connection.DeviceConnect(t.Context(), device.address)
		}
		synctest.Wait()

		close(releaseDescriptor)
		res1 := <-ch1
		require.NoError(t, res1.err)
		require.NotNil(t, res1.connection)
		assert.Equal(t, uint16(0x07B0), res1.connection.deviceDescriptor)
		assert.Equal(t, uint16(60), res1.connection.getMaxApdu())

		for _, ch := range others {
			res := <-ch
			require.NoError(t, res.err)
			assert.Same(t, res1.connection, res.connection)
			assert.Equal(t, uint16(0x07B0), res.connection.deviceDescriptor)
			assert.Equal(t, uint16(60), res.connection.getMaxApdu())
		}

		connects := 0
		for _, req := range device.requests() {
			if req == "T_Connect" {
				connects++
			}
		}
		assert.Equal(t, 1, connects, "concurrent DeviceConnects must single-flight to a single T_Connect")
		connection.waitWorkers()
	})
}

// Cancelling ctx while DeviceConnect is reading PID_DEVICE_MAX_APDULENGTH must abandon/disconnect
// the device and return ctx.Err() instead of silently defaulting maxApdu to 15 and returning nil.
func Test_Connection_DeviceConnect_cancelledDuringMaxApduReadAbandonsAndErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{
			address:     driverModel.NewKnxAddress(1, 1, 5),
			answersData: true,
		}
		connection := newBrowseTestConnection(t, device)
		maxApduStarted := make(chan struct{})
		baseCodec := connection.messageCodec
		connection.messageCodec = &funcCodec{
			MessageCodec: baseCodec,
			transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
				if info == "send_device_property_read_request" {
					close(maxApduStarted)
					return nil // silent until ctx cancels
				}
				return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
			},
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		resCh := connection.DeviceConnect(ctx, device.address)
		<-maxApduStarted
		cancel()

		res := <-resCh
		assert.ErrorIs(t, res.err, context.Canceled)
		assert.Nil(t, res.connection)
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected, "abandoned device connection must be removed")
		assert.Contains(t, device.requests(), "T_Disconnect")
		connection.waitWorkers()
	})
}

// An unresponsive device T_Disconnect burning the device-disconnect timeout must not starve the
// gateway DISCONNECT_REQUEST, which gets its own fresh bounded timeout context.
func Test_Connection_Close_gatewayDisconnectGetsFreshTimeoutAfterDeviceTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		var gatewayDisconnectCtxErr error
		var gatewayDisconnected atomic.Bool
		codec := &funcCodec{
			transport: transportInstance,
			sendRequest: func(ctx context.Context, info string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				switch msg.(type) {
				case driverModel.DisconnectRequest:
					gatewayDisconnectCtxErr = ctx.Err()
					gatewayDisconnected.Store(true)
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				default:
					if info == "send_device_disconnection_request" {
						return nil // unresponsive device burns deviceDisconnectCtx timeout
					}
				}
				return nil
			},
		}
		connection := &Connection{
			messageCodec:           codec,
			options:                map[string][]string{"request-timeout-ms": {"100"}},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       driverModel.NewKnxAddress(1, 1, 250),
			CommunicationChannelId: 1,
			log:                    testutils.ProduceTestingLogger(t),
		}
		connection.addDeviceConnection(&KnxDeviceConnection{address: driverModel.NewKnxAddress(1, 1, 5)})

		require.NoError(t, connection.Close())
		assert.NoError(t, gatewayDisconnectCtxErr)
		assert.True(t, gatewayDisconnected.Load(), "gateway DISCONNECT_REQUEST must still run on a fresh timeout")
	})
}

// Reconnecting via Connect() after Close() must wait for the old consumer loop to exit and must
// never allow the old session's loop to drain buffered stale pre-close events once Connect()
// resets m.closing = false.
func Test_Connection_consumerLoop_discardsStaleEventsAcrossReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
		)
		var running atomic.Bool
		var disconnects atomic.Int32
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						return hm(connResp)
					case driverModel.DisconnectRequest:
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &disconnects,
			incoming:    make(chan spi.Message, 1),
		}
		client := driverModel.NewKnxAddress(1, 1, 250)
		device := driverModel.NewKnxAddress(1, 1, 5)
		connection := &Connection{
			messageCodec:           codec,
			options:                map[string][]string{"group-address-num-levels": {"3"}},
			tagHandler:             NewTagHandler(),
			valueHandler:           NewValueHandler(),
			valueCache:             map[uint16][]byte{},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			ClientKnxAddress:       client,
			CommunicationChannelId: 7,
			log:                    testutils.ProduceTestingLogger(t),
		}
		subscriber := NewSubscriber(connection, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
		handles := subscribe(t, connection, subscriber, apiModel.SubscriptionEvent, map[string]string{
			"val": "1/2/3:USINT",
		})

		firstInConsumer := make(chan struct{})
		releaseFirst := make(chan struct{})
		freshDelivered := make(chan struct{})
		var mu sync.Mutex
		var received []uint8
		handles["val"].Register(func(event apiModel.PlcSubscriptionEvent) {
			v := event.GetValue("val").GetUint8()
			mu.Lock()
			received = append(received, v)
			mu.Unlock()
			if v == 1 {
				close(firstInConsumer)
				<-releaseFirst
			}
			if v == 6 {
				close(freshDelivered)
			}
		})

		sendVal := func(v uint8) {
			frame := driverModel.NewTunnelingRequest(
				driverModel.NewTunnelingRequestDataBlock(7, v),
				driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
					false, false, true, 6, 0, device, groupAddress123,
					driverModel.NewApduDataContainer(false, 0, driverModel.NewApduDataGroupValueWrite(0, []byte{v})))))
			connection.handleIncomingTunnelingRequest(t.Context(), frame)
		}

		sendVal(1)
		<-firstInConsumer
		// Queue stale events 2..5 while consumer #1 is still running.
		for v := uint8(2); v <= 5; v++ {
			sendVal(v)
		}
		require.NoError(t, connection.Close())

		// Reconnect concurrently while old consumer #1 is still blocked: Connect must wait for it.
		reconnectDone := make(chan error, 1)
		go func() { reconnectDone <- connection.Connect(t.Context()) }()
		synctest.Wait()
		select {
		case err := <-reconnectDone:
			t.Fatalf("Connect returned (%v) while previous consumer loop was still running", err)
		default:
		}

		close(releaseFirst)
		require.NoError(t, <-reconnectDone)

		// Deliver a fresh post-reconnect event and confirm stale 2..5 were never delivered.
		sendVal(6)
		<-freshDelivered
		require.NoError(t, connection.Close())
		connection.consumerWg.Wait()

		mu.Lock()
		got := append([]uint8(nil), received...)
		mu.Unlock()
		assert.Equal(t, []uint8{1, 6}, got, "stale pre-close events 2..5 must be discarded even across reconnect")
	})
}

// acquireDeviceLease must not steal ownership of an in-flight non-browser DeviceConnect, and a
// non-browser DeviceConnect must wait for an in-flight browser T_Disconnect before checking
// DeviceConnections.
func Test_Connection_deviceLeaseAndConnect_coordinateWithConnectingAndDisconnecting(t *testing.T) {
	t.Run("acquireDeviceLease respects in-flight non-browser DeviceConnect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), answersData: true}
			connection := newBrowseTestConnection(t, device)
			connectStarted := make(chan struct{})
			releaseConnect := make(chan struct{})
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if info == "send_device_connection_request" {
						close(connectStarted)
						<-releaseConnect
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			// Non-browser caller starts DeviceConnect (deviceConnecting[key] set, DeviceConnections[key] not yet set).
			nonBrowserRes := connection.DeviceConnect(t.Context(), device.address)
			<-connectStarted

			// Browser acquires and releases a lease while non-browser DeviceConnect is in flight.
			browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
			require.NoError(t, connection.acquireDeviceLease(t.Context(), device.address))
			close(releaseConnect)
			require.NoError(t, (<-nonBrowserRes).err)

			browser.releaseDevice(t.Context(), device.address)
			_, stillConnected := connection.getDeviceConnection(device.address)
			assert.True(t, stillConnected, "browser must not disconnect a connection opened by a non-browser caller")
			assert.NotContains(t, device.requests(), "T_Disconnect")
			connection.waitWorkers()
		})
	})

	t.Run("DeviceConnect waits for in-flight browser T_Disconnect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), answersData: true}
			connection := newBrowseTestConnection(t, device)
			disconnectStarted := make(chan struct{})
			releaseDisconnect := make(chan struct{})
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if info == "send_device_disconnection_request" {
						close(disconnectStarted)
						<-releaseDisconnect
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
			require.NoError(t, connection.acquireDeviceLease(t.Context(), device.address))
			firstConn := (<-connection.DeviceConnect(t.Context(), device.address)).connection
			require.NotNil(t, firstConn)

			releaseDone := make(chan struct{})
			go func() {
				defer close(releaseDone)
				browser.releaseDevice(t.Context(), device.address)
			}()
			<-disconnectStarted

			// Non-browser caller calls DeviceConnect while T_Disconnect is in flight.
			secondCh := connection.DeviceConnect(t.Context(), device.address)
			synctest.Wait()
			select {
			case res := <-secondCh:
				t.Fatalf("DeviceConnect returned (%v) while T_Disconnect was still in flight", res)
			default:
			}

			close(releaseDisconnect)
			<-releaseDone
			secondRes := <-secondCh
			require.NoError(t, secondRes.err)
			require.NotNil(t, secondRes.connection)
			assert.NotSame(t, firstConn, secondRes.connection, "must open a fresh connection after T_Disconnect finishes")
			connection.waitWorkers()
		})
	})
}

// If Close() cancels an in-flight DeviceDisconnect before T_Disconnect completes, DeviceDisconnect
// must leave the device registered so Close()'s own device-disconnect loop sends T_Disconnect on
// its fresh shutdown context.
func Test_Connection_DeviceDisconnect_abortedByCloseLeavesEntryForClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), answersData: true}
		connection := newBrowseTestConnection(t, device)
		firstDisconnectBlocked := make(chan struct{})
		var disconnectAttempts atomic.Int32
		var closeSentDisconnect atomic.Bool
		baseCodec := connection.messageCodec
		connection.messageCodec = &funcCodec{
			MessageCodec: baseCodec,
			transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
				if _, ok := msg.(driverModel.DisconnectRequest); ok {
					return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
				}
				if info == "send_device_disconnection_request" {
					if disconnectAttempts.Add(1) == 1 {
						close(firstDisconnectBlocked)
						return nil // first attempt stalls until Close cancels opCtx
					}
					closeSentDisconnect.Store(true)
				}
				return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
			},
		}

		require.NoError(t, (<-connection.DeviceConnect(t.Context(), device.address)).err)
		disconnectCh := connection.DeviceDisconnect(t.Context(), device.address)
		<-firstDisconnectBlocked

		require.NoError(t, connection.Close())
		assert.Error(t, (<-disconnectCh).err)
		assert.True(t, closeSentDisconnect.Load(), "Close() must still send T_Disconnect when the earlier DeviceDisconnect was aborted")
		_, stillConnected := connection.getDeviceConnection(device.address)
		assert.False(t, stillConnected)
	})
}

// Concurrent DeviceReadMemory calls shrinking maxApdu on short device replies must be race-free.
func Test_Connection_DeviceReadMemory_concurrentMaxApduUpdateIsRaceFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		address := driverModel.NewKnxAddress(1, 1, 5)
		device := &browseTestDevice{
			address:     address,
			answersData: true,
			properties:  map[[3]uint16][]byte{{0, 56, 1}: {0x00, 0x3C}}, // maxApdu 60
		}
		connection := newBrowseTestConnection(t, device)
		baseCodec := connection.messageCodec
		client := connection.ClientKnxAddress
		connection.messageCodec = &funcCodec{
			MessageCodec: baseCodec,
			transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
			sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
				if info == "send_device_memory_read_request" {
					tr := msg.(driverModel.TunnelingRequest)
					ext := tr.GetCemi().(driverModel.LDataReq).GetDataFrame().(driverModel.LDataExtended)
					dc := ext.GetApdu().(driverModel.ApduDataContainer)
					mr := dc.GetDataApdu().(driverModel.ApduDataMemoryRead)
					// Always return at most 2 bytes to force maxApdu shrinking concurrently.
					n := min(int(mr.GetNumBytes()), 2)
					resp := driverModel.NewTunnelingRequest(
						driverModel.NewTunnelingRequestDataBlock(1, 0),
						driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
							false, false, false, 6, 0, address, KnxAddressToByteArray(client),
							driverModel.NewApduDataContainer(true, dc.GetCounter(),
								driverModel.NewApduDataMemoryResponse(mr.GetAddress(), make([]byte, n))))))
					return hm(resp)
				}
				return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
			},
		}

		require.NoError(t, (<-connection.DeviceConnect(t.Context(), address)).err)
		usint := driverModel.KnxDatapointType_USINT
		r1 := connection.DeviceReadMemory(t.Context(), address, 0x4000, 4, &usint)
		r2 := connection.DeviceReadMemory(t.Context(), address, 0x4010, 4, &usint)
		require.NoError(t, (<-r1).err)
		require.NoError(t, (<-r2).err)
		conn, ok := connection.getDeviceConnection(address)
		require.True(t, ok)
		assert.Equal(t, uint16(5), conn.getMaxApdu())
		connection.waitWorkers()
	})
}

func Test_Connection_Ping_checksConnectionStateStatusAndClosedState(t *testing.T) {
	t.Run("NO_ERROR succeeds and resets consecutive keepalive failures", func(t *testing.T) {
		connection, codec := newStubbedConnection(t, nil, respondWithConnectionState(driverModel.Status_NO_ERROR))
		connection.keepaliveFailures.Store(2)

		require.NoError(t, connection.Ping(t.Context()))
		assert.Equal(t, int32(0), connection.keepaliveFailures.Load())
		assert.False(t, connection.IsInvalidated())
		require.Len(t, codec.sentRequests, 1)
	})

	t.Run("INVALID_CONNECTION_ID fails Ping, invalidates, and skips DISCONNECT_REQUEST", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			transportInstance := udp.NewTransportInstance(
				&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
			var running atomic.Bool
			running.Store(true)
			var codecDisconnects atomic.Int32
			var gatewayDisconnects atomic.Int32
			var deviceDisconnects atomic.Int32
			var stateRequests atomic.Int32
			codec := &lifecycleCodec{
				funcCodec: &funcCodec{
					transport: transportInstance,
					sendRequest: func(_ context.Context, info string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
						switch msg.(type) {
						case driverModel.ConnectionStateRequest:
							stateRequests.Add(1)
							return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_INVALID_CONNECTION_ID))
						case driverModel.DisconnectRequest:
							gatewayDisconnects.Add(1)
							return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
						default:
							if info == "send_device_disconnection_request" {
								deviceDisconnects.Add(1)
							}
						}
						return nil
					},
				},
				running:     &running,
				disconnects: &codecDisconnects,
			}
			connection := &Connection{
				messageCodec:           codec,
				metadata:               &ConnectionMetadata{},
				DeviceConnections:      map[uint16]*KnxDeviceConnection{},
				ClientKnxAddress:       driverModel.NewKnxAddress(1, 1, 250),
				CommunicationChannelId: 7,
				log:                    testutils.ProduceTestingLogger(t),
			}
			connection.addDeviceConnection(&KnxDeviceConnection{address: driverModel.NewKnxAddress(1, 1, 5)})

			err := connection.Ping(t.Context())
			require.Error(t, err)
			assert.ErrorContains(t, err, driverModel.Status_INVALID_CONNECTION_ID.String())
			assert.True(t, connection.IsInvalidated())
			assert.False(t, running.Load(), "codec must be disconnected")
			assert.Equal(t, int32(1), codecDisconnects.Load())
			assert.Equal(t, int32(0), gatewayDisconnects.Load(), "must not send DISCONNECT_REQUEST for an unknown channel")
			assert.Equal(t, int32(0), deviceDisconnects.Load(), "must not send device T_Disconnect on an unknown channel")
			assert.Empty(t, connection.deviceConnectionAddresses())

			// Subsequent Ping and IsConnected must fail immediately without sending another request.
			require.Error(t, connection.Ping(t.Context()))
			assert.False(t, connection.IsConnected())
			assert.Equal(t, int32(1), stateRequests.Load())
		})
	})

	t.Run("non-NO_ERROR status like DATA_CONNECTION fails Ping and closes with DISCONNECT_REQUEST", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			transportInstance := udp.NewTransportInstance(
				&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
			var running atomic.Bool
			running.Store(true)
			var codecDisconnects atomic.Int32
			var gatewayDisconnects atomic.Int32
			codec := &lifecycleCodec{
				funcCodec: &funcCodec{
					transport: transportInstance,
					sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
						switch msg.(type) {
						case driverModel.ConnectionStateRequest:
							return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_DATA_CONNECTION))
						case driverModel.DisconnectRequest:
							gatewayDisconnects.Add(1)
							return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
						}
						return nil
					},
				},
				running:     &running,
				disconnects: &codecDisconnects,
			}
			connection := &Connection{
				messageCodec:           codec,
				metadata:               &ConnectionMetadata{},
				DeviceConnections:      map[uint16]*KnxDeviceConnection{},
				CommunicationChannelId: 7,
				log:                    testutils.ProduceTestingLogger(t),
			}

			err := connection.Ping(t.Context())
			require.Error(t, err)
			assert.ErrorContains(t, err, driverModel.Status_DATA_CONNECTION.String())
			assert.True(t, connection.IsInvalidated())
			assert.False(t, running.Load())
			assert.Equal(t, int32(1), gatewayDisconnects.Load())
		})
	})

	t.Run("Ping fails immediately after Close without sending a request", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			transportInstance := udp.NewTransportInstance(
				&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
			var stateRequests atomic.Int32
			codec := &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.ConnectionStateRequest:
						stateRequests.Add(1)
						return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR))
					case driverModel.DisconnectRequest:
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			}
			connection := &Connection{
				messageCodec:           codec,
				metadata:               &ConnectionMetadata{},
				DeviceConnections:      map[uint16]*KnxDeviceConnection{},
				CommunicationChannelId: 7,
				log:                    testutils.ProduceTestingLogger(t),
			}

			require.NoError(t, connection.Close())
			require.Error(t, connection.Ping(t.Context()))
			assert.False(t, connection.IsConnected())
			assert.Equal(t, int32(0), stateRequests.Load())
		})
	})
}

func Test_Connection_keepalive_stopsAndInvalidatesOnNonOkStatus(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		status                 driverModel.Status
		wantGatewayDisconnects int32
	}{
		{
			name:                   "INVALID_CONNECTION_ID skips gateway DISCONNECT_REQUEST",
			status:                 driverModel.Status_INVALID_CONNECTION_ID,
			wantGatewayDisconnects: 0,
		},
		{
			name:                   "DATA_CONNECTION sends gateway DISCONNECT_REQUEST",
			status:                 driverModel.Status_DATA_CONNECTION,
			wantGatewayDisconnects: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transportInstance := udp.NewTransportInstance(
					&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
				var running atomic.Bool
				running.Store(true)
				var codecDisconnects atomic.Int32
				var stateRequests atomic.Int32
				var gatewayDisconnects atomic.Int32
				codec := &lifecycleCodec{
					funcCodec: &funcCodec{
						transport: transportInstance,
						sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
							switch msg.(type) {
							case driverModel.ConnectionStateRequest:
								stateRequests.Add(1)
								return hm(driverModel.NewConnectionStateResponse(7, tc.status))
							case driverModel.DisconnectRequest:
								gatewayDisconnects.Add(1)
								return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
							}
							return nil
						},
					},
					running:     &running,
					disconnects: &codecDisconnects,
				}
				connection := &Connection{
					messageCodec:           codec,
					metadata:               &ConnectionMetadata{},
					DeviceConnections:      map[uint16]*KnxDeviceConnection{},
					CommunicationChannelId: 7,
					keepaliveInterval:      time.Second,
					log:                    testutils.ProduceTestingLogger(t),
				}
				connection.startConnectionStateTimer()

				time.Sleep(time.Second)
				synctest.Wait()

				assert.True(t, connection.IsInvalidated())
				assert.False(t, running.Load(), "codec must be disconnected")
				assert.Equal(t, int32(1), codecDisconnects.Load())
				assert.Equal(t, tc.wantGatewayDisconnects, gatewayDisconnects.Load())
				assert.Equal(t, int32(1), stateRequests.Load())

				// Keepalive must have stopped ticking; advancing time must not send more heartbeats.
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				assert.Equal(t, int32(1), stateRequests.Load())

				// Subsequent Close() must be an idempotent no-op and must not deadlock.
				require.NoError(t, connection.Close())
				assert.Equal(t, tc.wantGatewayDisconnects, gatewayDisconnects.Load())
			})
		})
	}
}

func Test_Connection_keepalive_stopsAfterThreeConsecutiveFailuresAndResetsOnSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		var running atomic.Bool
		running.Store(true)
		var codecDisconnects atomic.Int32
		var stateRequests atomic.Int32
		var gatewayDisconnects atomic.Int32
		// Sequence: fail #1, fail #2, NO_ERROR (resets counter), fail #1, fail #2, fail #3 -> close.
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.ConnectionStateRequest:
						n := stateRequests.Add(1)
						if n == 3 {
							return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR))
						}
						return nil // unanswered: times out at request-timeout-ms
					case driverModel.DisconnectRequest:
						gatewayDisconnects.Add(1)
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
		}
		connection := &Connection{
			messageCodec:           codec,
			options:                map[string][]string{"request-timeout-ms": {"100"}},
			metadata:               &ConnectionMetadata{},
			DeviceConnections:      map[uint16]*KnxDeviceConnection{},
			CommunicationChannelId: 7,
			keepaliveInterval:      time.Second,
			log:                    testutils.ProduceTestingLogger(t),
		}
		connection.startConnectionStateTimer()

		// Tick 1 at t=1.0s: attempt 1 times out (1.1s), immediate retry 2 times out (1.2s),
		// immediate retry 3 succeeds with Status_NO_ERROR and resets the failure counter.
		time.Sleep(1300 * time.Millisecond)
		synctest.Wait()
		assert.Equal(t, int32(3), stateRequests.Load())
		assert.Equal(t, int32(0), connection.keepaliveFailures.Load())
		assert.False(t, connection.IsInvalidated())
		assert.True(t, running.Load())

		// Tick 2 at t=2.0s: 3 consecutive timeouts (2.1s, 2.2s, 2.3s) close the connection.
		time.Sleep(1200 * time.Millisecond)
		synctest.Wait()
		assert.Equal(t, int32(6), stateRequests.Load())
		assert.True(t, connection.IsInvalidated())
		assert.False(t, running.Load(), "codec must be disconnected after 3 consecutive keepalive timeouts")
		assert.Equal(t, int32(1), codecDisconnects.Load())
		assert.Equal(t, int32(1), gatewayDisconnects.Load(), "KNXnet/IP Core §5.4 sends DISCONNECT_REQUEST after 3 unanswered heartbeats")

		// No further heartbeats after close.
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(6), stateRequests.Load())
		require.NoError(t, connection.Close())
	})
}

func Test_Connection_incomingDisconnectRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
		)
		var running atomic.Bool
		var codecDisconnects atomic.Int32
		var clientDisconnectRequests atomic.Int32
		var sentMu sync.Mutex
		var sentResponses []driverModel.DisconnectResponse
		incoming := make(chan spi.Message, 4)
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				send: func(_ context.Context, _ string, msg spi.Message) error {
					if resp, ok := msg.(driverModel.DisconnectResponse); ok {
						sentMu.Lock()
						sentResponses = append(sentResponses, resp)
						sentMu.Unlock()
					}
					return nil
				},
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						return hm(connResp)
					case driverModel.ConnectionStateRequest:
						return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR))
					case driverModel.DisconnectRequest:
						clientDisconnectRequests.Add(1)
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
			incoming:    incoming,
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			keepaliveInterval: time.Minute,
			log:               testutils.ProduceTestingLogger(t),
		}
		require.NoError(t, connection.Connect(t.Context()))
		require.True(t, running.Load())

		// A DisconnectRequest for another channel must receive INVALID_CONNECTION_ID and leave our tunnel alive.
		incoming <- driverModel.NewDisconnectRequest(99, newTestHPAIControlEndpoint())
		synctest.Wait()
		sentMu.Lock()
		require.Len(t, sentResponses, 1)
		assert.Equal(t, uint8(99), sentResponses[0].GetCommunicationChannelId())
		assert.Equal(t, driverModel.Status_INVALID_CONNECTION_ID, sentResponses[0].GetStatus())
		sentMu.Unlock()
		assert.False(t, connection.IsInvalidated())
		assert.True(t, running.Load())
		require.NoError(t, connection.Ping(t.Context()))

		// A DisconnectRequest for our channel must receive NO_ERROR and tear down the connection cleanly
		// without sending a client DISCONNECT_REQUEST.
		incoming <- driverModel.NewDisconnectRequest(7, newTestHPAIControlEndpoint())
		synctest.Wait()

		sentMu.Lock()
		require.Len(t, sentResponses, 2)
		assert.Equal(t, uint8(7), sentResponses[1].GetCommunicationChannelId())
		assert.Equal(t, driverModel.Status_NO_ERROR, sentResponses[1].GetStatus())
		sentMu.Unlock()
		assert.True(t, connection.IsInvalidated())
		assert.False(t, running.Load(), "codec must be disconnected after gateway DisconnectRequest")
		assert.Equal(t, int32(1), codecDisconnects.Load())
		assert.Equal(t, int32(0), clientDisconnectRequests.Load(), "must not send client DISCONNECT_REQUEST after gateway disconnect")

		// Subsequent Close() and Ping() must be safe and idempotent.
		require.NoError(t, connection.Close())
		require.Error(t, connection.Ping(t.Context()))
		assert.Equal(t, int32(0), clientDisconnectRequests.Load())
	})
}

func Test_Connection_Close_concurrentWithKeepaliveAndDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
		)
		var running atomic.Bool
		var codecDisconnects atomic.Int32
		var clientDisconnectRequests atomic.Int32
		incoming := make(chan spi.Message, 4)
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						return hm(connResp)
					case driverModel.ConnectionStateRequest:
						return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_INVALID_CONNECTION_ID))
					case driverModel.DisconnectRequest:
						clientDisconnectRequests.Add(1)
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
			incoming:    incoming,
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			keepaliveInterval: 10 * time.Millisecond,
			log:               testutils.ProduceTestingLogger(t),
		}
		require.NoError(t, connection.Connect(t.Context()))

		// Race incoming gateway DisconnectRequest, failing keepalive, and multiple user Close() calls.
		var wg sync.WaitGroup
		wg.Go(func() { incoming <- driverModel.NewDisconnectRequest(7, newTestHPAIControlEndpoint()) })
		for range 4 {
			wg.Go(func() { _ = connection.Close() })
		}
		time.Sleep(50 * time.Millisecond)
		wg.Wait()

		require.NoError(t, connection.Close())
		assert.False(t, running.Load())
		assert.Equal(t, int32(1), codecDisconnects.Load(), "codec must be disconnected exactly once")
		assert.LessOrEqual(t, clientDisconnectRequests.Load(), int32(1), "at most one client DISCONNECT_REQUEST may be sent")
		require.Error(t, connection.Ping(t.Context()))
	})
}

// Reconnecting via Connect() after a worker-triggered close (e.g., keepalive received
// INVALID_CONNECTION_ID) must wait for the previous close goroutine to exit and reset
// invalidated, channelInvalid, and keepaliveFailures so the new session behaves cleanly.
func Test_Connection_Connect_resetsChannelInvalidAndKeepaliveStateAfterWorkerClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		var session atomic.Int32
		var running atomic.Bool
		var codecDisconnects atomic.Int32
		var clientDisconnectRequests atomic.Int32
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						ch := uint8(7 + session.Add(1))
						return hm(driverModel.NewConnectionResponse(ch, driverModel.Status_NO_ERROR,
							driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
							driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250))))
					case driverModel.ConnectionStateRequest:
						if session.Load() == 1 {
							return hm(driverModel.NewConnectionStateResponse(8, driverModel.Status_INVALID_CONNECTION_ID))
						}
						return hm(driverModel.NewConnectionStateResponse(9, driverModel.Status_NO_ERROR))
					case driverModel.DisconnectRequest:
						clientDisconnectRequests.Add(1)
						return hm(driverModel.NewDisconnectResponse(9, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
			incoming:    make(chan spi.Message, 1),
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			keepaliveInterval: time.Second,
			log:               testutils.ProduceTestingLogger(t),
		}

		// Session 1: keepalive receives INVALID_CONNECTION_ID and tears down without DISCONNECT_REQUEST.
		require.NoError(t, connection.Connect(t.Context()))
		time.Sleep(time.Second)
		synctest.Wait()
		assert.True(t, connection.IsInvalidated())
		assert.True(t, connection.channelInvalid.Load())
		assert.False(t, running.Load())
		assert.Equal(t, int32(0), clientDisconnectRequests.Load())

		// Session 2: Connect() waits for session 1's close goroutine and resets state.
		require.NoError(t, connection.Connect(t.Context()))
		assert.False(t, connection.IsInvalidated())
		assert.False(t, connection.channelInvalid.Load())
		assert.Equal(t, int32(0), connection.keepaliveFailures.Load())
		require.NoError(t, connection.Ping(t.Context()))

		// Closing session 2 cleanly must send DISCONNECT_REQUEST (proving channelInvalid was reset).
		require.NoError(t, connection.Close())
		assert.Equal(t, int32(1), clientDisconnectRequests.Load())
	})
}

// A stale DisconnectRequest left buffered in defaultIncomingMessageChannel from a previous
// session must be drained before opening a new tunnel so it cannot tear down a reconnected
// session that reuses the same communication channel ID.
func Test_Connection_Connect_drainsStaleDisconnectRequestFromPreviousSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
		)
		var running atomic.Bool
		var codecDisconnects atomic.Int32
		var clientDisconnectRequests atomic.Int32
		incoming := make(chan spi.Message, 2)
		// Buffer a stale DisconnectRequest for channel 7 left over before Connect().
		incoming <- driverModel.NewDisconnectRequest(7, newTestHPAIControlEndpoint())
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						return hm(connResp)
					case driverModel.ConnectionStateRequest:
						return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR))
					case driverModel.DisconnectRequest:
						clientDisconnectRequests.Add(1)
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
			incoming:    incoming,
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			keepaliveInterval: time.Minute,
			log:               testutils.ProduceTestingLogger(t),
		}

		require.NoError(t, connection.Connect(t.Context()))
		synctest.Wait()

		assert.False(t, connection.IsInvalidated(), "stale DisconnectRequest must be drained and not kill the new session")
		assert.True(t, running.Load())
		require.NoError(t, connection.Ping(t.Context()))

		require.NoError(t, connection.Close())
		assert.Equal(t, int32(1), clientDisconnectRequests.Load())
	})
}

// sendConnectionStateRequest must ignore ConnectionStateResponse frames for other channels
// so a delayed error response from a previous channel cannot invalidate the active tunnel.
func Test_Connection_sendConnectionStateRequest_filtersByCommunicationChannelId(t *testing.T) {
	connection, codec := newStubbedConnection(t, nil, func(_ spi.Message, _ spi.HandleMessage, handleError spi.HandleError) error {
		return handleError(errors.New("done"))
	})
	connection.CommunicationChannelId = 7

	_, _ = connection.sendConnectionStateRequest(t.Context())
	require.Len(t, codec.accepts, 1)
	accepts := codec.accepts[0]

	assert.True(t, accepts(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR)))
	assert.True(t, accepts(driverModel.NewConnectionStateResponse(7, driverModel.Status_INVALID_CONNECTION_ID)))
	assert.True(t, accepts(driverModel.NewConnectionStateResponse(0, driverModel.Status_INVALID_CONNECTION_ID)))
	assert.False(t, accepts(driverModel.NewConnectionStateResponse(6, driverModel.Status_INVALID_CONNECTION_ID)))
	assert.False(t, accepts(driverModel.NewConnectionStateResponse(6, driverModel.Status_NO_ERROR)))
	assert.False(t, accepts(driverModel.NewConnectionStateResponse(0, driverModel.Status_NO_ERROR)))
}

// A Ping from an older session that completes after Close() and a subsequent Connect() must
// not invalidate the new session or reset its keepalive state.
func Test_Connection_Ping_staleSessionCannotInvalidateReconnectedSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transportInstance := udp.NewTransportInstance(
			&net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3671}, nil, false, nil)
		searchResp := driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				driverModel.NewKnxAddress(1, 1, 0), driverModel.NewProjectInstallationIdentifier(0, 0), []byte{1, 2, 3, 4, 5, 6},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{1, 2, 3, 4, 5, 6}), []byte("gw")),
			driverModel.NewDIBSuppSvcFamilies(2, []driverModel.ServiceId{driverModel.NewKnxNetIpTunneling(1)}),
		)
		connResp := driverModel.NewConnectionResponse(7, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, driverModel.NewIPAddress([]byte{127, 0, 0, 1}), 3671),
			driverModel.NewConnectionResponseDataBlockTunnelConnection(driverModel.NewKnxAddress(1, 1, 250)),
		)
		var running atomic.Bool
		var codecDisconnects atomic.Int32
		codec := &lifecycleCodec{
			funcCodec: &funcCodec{
				transport: transportInstance,
				sendRequest: func(_ context.Context, _ string, msg spi.Message, _ spi.AcceptsMessage, hm spi.HandleMessage, _ spi.HandleError) error {
					switch msg.(type) {
					case driverModel.SearchRequest:
						return hm(searchResp)
					case driverModel.ConnectionRequest:
						return hm(connResp)
					case driverModel.ConnectionStateRequest:
						return hm(driverModel.NewConnectionStateResponse(7, driverModel.Status_NO_ERROR))
					case driverModel.DisconnectRequest:
						return hm(driverModel.NewDisconnectResponse(7, driverModel.Status_NO_ERROR))
					}
					return nil
				},
			},
			running:     &running,
			disconnects: &codecDisconnects,
			incoming:    make(chan spi.Message, 1),
		}
		connection := &Connection{
			messageCodec:      codec,
			metadata:          &ConnectionMetadata{},
			DeviceConnections: map[uint16]*KnxDeviceConnection{},
			keepaliveInterval: time.Minute,
			log:               testutils.ProduceTestingLogger(t),
		}

		require.NoError(t, connection.Connect(t.Context()))
		oldGen := connection.sessionGen.Load()
		require.NoError(t, connection.Close())
		require.NoError(t, connection.Connect(t.Context()))
		require.NotEqual(t, oldGen, connection.sessionGen.Load())

		// Calling invalidateSession with the old generation must be a complete no-op on Session 2.
		connection.invalidateSession(oldGen, true)
		assert.False(t, connection.IsInvalidated())
		assert.False(t, connection.channelInvalid.Load())
		assert.True(t, running.Load())
		require.NoError(t, connection.Ping(t.Context()))

		require.NoError(t, connection.Close())
	})
}
