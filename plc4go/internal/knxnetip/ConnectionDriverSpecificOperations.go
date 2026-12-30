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
	"math"
	"runtime/debug"
	"strconv"
	"sync"

	"github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

///////////////////////////////////////////////////////////////////////////////////////////////////////
// KNX Specific Operations used by the driver internally
//
// These functions all provide access to some of the internal KNX operations
// They provide this functionality to other parts of the KNX driver, which are
// not part of the PLC4Go API.
//
// Remarks about these functions:
// They expect the called private functions to handle timeouts, so these will not.
///////////////////////////////////////////////////////////////////////////////////////////////////////

func (m *Connection) ReadGroupAddress(ctx context.Context, groupAddress []byte, datapointType *driverModel.KnxDatapointType) <-chan KnxReadResult {
	result := make(chan KnxReadResult, 1)

	sendResponse := func(value values.PlcValue, numItems uint8, err error) {
		select {
		case result <- KnxReadResult{
			value:    value,
			numItems: numItems,
			err:      err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, 0, errors.Errorf("panic-ed %v", err))
			}
		}()
		groupAddressReadResponse, err := m.sendGroupAddressReadRequest(ctx, groupAddress)
		if err != nil {
			sendResponse(nil, 0, errors.Wrap(err, "error reading group address"))
			return
		}

		var payload []byte
		// TODO: maybe groupAddressReadResponse.DataFirstByte can be written as uint 6 so the we wouldn't need to cast
		// int 6 in the mspec: the read buffer sign-extends it, the payload wants the 6 bits only.
		payload = append(payload, byte(groupAddressReadResponse.GetDataFirstByte())&0x3F)
		payload = append(payload, groupAddressReadResponse.GetData()...)

		// Parse the response data. The payload is handed to the datapoint parser as-is:
		// the generated parser reads the reserved bits/byte of the datapoint-type itself,
		// so skipping the first byte here would consume the value of a small
		// datapoint-type and shift a bigger one by a byte.
		// (Java: KnxNetIpConnection hands the payload to KnxDatapoint.staticParse unchanged)
		rb := utils.NewReadBufferByteBased(payload)
		// Set a default datatype if none is provided
		if *datapointType == driverModel.KnxDatapointType_DPT_UNKNOWN {
			defaultDatapointType := driverModel.KnxDatapointType_USINT
			datapointType = &defaultDatapointType
		}
		// Parse the value
		plcValue, err := driverModel.KnxDatapointParseWithBuffer(ctx, rb, *datapointType)
		if err != nil {
			sendResponse(nil, 0, errors.Wrap(err, "error parsing group address response"))
			return
		}

		// Return the value
		sendResponse(plcValue, 1, nil)
	}) {
		sendResponse(nil, 0, errors.New("connection is closed"))
	}

	return result
}

// WriteGroupAddress serializes the given value according to the given datapoint-type and
// sends it as a GroupValueWrite to the given group address.
//
// The returned channel is always completed exactly once: with a nil error if the gateway
// acknowledged and confirmed the frame, and with an error on any failure, including the
// request-timeout-ms which is applied here. (Java: KnxNetIpConnection#onWrite)
func (m *Connection) WriteGroupAddress(ctx context.Context, groupAddress []byte, datapointType *driverModel.KnxDatapointType, value values.PlcValue) <-chan KnxWriteResult {
	result := make(chan KnxWriteResult, 1)

	sendResponse := func(err error) {
		select {
		case result <- KnxWriteResult{err: err}:
		default:
			m.log.Trace().Err(err).Msg("dropping write result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(errors.Errorf("panic-ed %v", err))
			}
		}()

		dataFirstByte, data, err := SerializeGroupValue(value, datapointType)
		if err != nil {
			sendResponse(err)
			return
		}

		// Don't wait forever for a gateway which never answers.
		// (Java: ackFuture.orTimeout(getConfiguration().getRequestTimeout(), MILLISECONDS))
		writeContext, cancel := context.WithTimeout(ctx, m.getRequestTimeout())
		defer cancel()
		if err := m.sendGroupAddressWriteRequest(writeContext, groupAddress, dataFirstByte, data); err != nil {
			sendResponse(errors.Wrap(err, "error writing group address"))
			return
		}

		sendResponse(nil)
	}) {
		sendResponse(errors.New("connection is closed"))
	}

	return result
}

// SerializeGroupValue turns a plc-value into the payload of a GroupValueWrite APDU: the
// 6 bit "data first byte" which is part of the APDU itself, and the data bytes which follow
// it.
//
// The generated datapoint serialization already produces exactly that layout: datapoint-types
// of up to 6 bits are packed into a single byte (which then is the small-payload), everything
// bigger is preceded by an empty reserved byte which becomes the (zero) first byte. Splitting
// the serialized bytes into first-byte and rest is therefore the exact inverse of the
// read-path, which glues them back together and hands the result to the datapoint parser
// unchanged.
// (Java: KnxNetIpConnection#serializePayload)
func SerializeGroupValue(value values.PlcValue, datapointType *driverModel.KnxDatapointType) (int8, []byte, error) {
	if value == nil {
		return 0, nil, errors.New("no value given to write")
	}
	if datapointType == nil || *datapointType == driverModel.KnxDatapointType_DPT_UNKNOWN {
		return 0, nil, errors.New("no datapoint-type given, unable to serialize the value")
	}
	serialized, err := driverModel.KnxDatapointSerialize(value, *datapointType)
	if err != nil {
		return 0, nil, errors.Wrap(err, "error serializing value")
	}
	if len(serialized) == 0 {
		return 0, nil, errors.Errorf("serializing a value of type %s didn't produce any data", datapointType)
	}
	// The apdu only has room for 6 bits here, so anything bigger would silently be truncated.
	// (Java: KnxNetIpConnection#checkSixBitByte)
	if serialized[0] > 0x3F {
		return 0, nil, errors.Errorf("the first byte of a value of type %s doesn't fit into the 6 bit small-payload", datapointType)
	}
	if len(serialized) == 1 {
		return int8(serialized[0]), nil, nil
	}
	return int8(serialized[0]), serialized[1:], nil
}

func (m *Connection) DeviceConnect(ctx context.Context, targetAddress driverModel.KnxAddress) <-chan KnxDeviceConnectResult {
	result := make(chan KnxDeviceConnectResult, 1)

	sendResponse := func(connection *KnxDeviceConnection, err error) {
		select {
		case result <- KnxDeviceConnectResult{
			connection: connection,
			err:        err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, errors.Errorf("panic-ed %v", err))
			}
		}()
		// Single-flight per device address: wait if another DeviceConnect is already initializing
		// this device so no caller observes a half-initialized KnxDeviceConnection (zero
		// deviceDescriptor/maxApdu) or races on those fields.
		key := knxAddressKey(targetAddress)
		var finishConnecting func()
		for {
			m.Lock()
			if ch := m.deviceDisconnecting[key]; ch != nil {
				m.Unlock()
				select {
				case <-ch:
					continue
				case <-ctx.Done():
					sendResponse(nil, errors.Wrap(ctx.Err(), "error creating device connection"))
					return
				}
			}
			if ch := m.deviceConnecting[key]; ch != nil {
				m.Unlock()
				select {
				case <-ch:
					continue
				case <-ctx.Done():
					sendResponse(nil, errors.Wrap(ctx.Err(), "error creating device connection"))
					return
				}
			}
			if connection, ok := m.DeviceConnections[key]; ok {
				m.Unlock()
				sendResponse(connection, nil)
				return
			}
			// A done context sends no connection request at all.
			if err := ctx.Err(); err != nil {
				m.Unlock()
				sendResponse(nil, errors.Wrap(err, "error creating device connection"))
				return
			}
			if m.deviceConnecting == nil {
				m.deviceConnecting = map[uint16]chan struct{}{}
			}
			done := make(chan struct{})
			m.deviceConnecting[key] = done
			m.Unlock()
			var finishOnce sync.Once
			finishConnecting = func() {
				finishOnce.Do(func() {
					m.Lock()
					if m.deviceConnecting[key] == done {
						delete(m.deviceConnecting, key)
					}
					m.Unlock()
					close(done)
				})
			}
			break
		}
		defer finishConnecting()

		// First send a connection request
		controlConnectResponse, err := m.sendDeviceConnectionRequest(ctx, targetAddress)
		if err != nil {
			if ctx.Err() != nil {
				// Cancelled while waiting for the confirmation: the T_Connect may be on the bus
				// already and the device connected. Disconnect, a device that is not connected
				// ignores it.
				m.abandonDeviceConnection(ctx, targetAddress, nil)
			}
			sendResponse(nil, errors.Wrap(err, "error creating device connection"))
			return
		}
		if controlConnectResponse == nil {
			sendResponse(nil, errors.New("error creating device connection"))
			return
		}

		// Create the new connection object.
		connection := &KnxDeviceConnection{
			address: targetAddress,
			counter: 0,
		}
		m.addDeviceConnection(connection)

		// If the connection request was successful, try to read the device-descriptor
		deviceDescriptorResponse, err := m.sendDeviceDeviceDescriptorReadRequest(ctx, targetAddress)
		if err != nil {
			m.abandonDeviceConnection(ctx, targetAddress, connection)
			sendResponse(nil, errors.New(
				"error reading device descriptor: "+err.Error()))
			return
		}
		// Save the device-descriptor value. The wire format permits an empty
		// data array, so the 16-bit descriptor must be length-checked before
		// indexing.
		descriptorData := deviceDescriptorResponse.GetData()
		if len(descriptorData) < 2 {
			m.abandonDeviceConnection(ctx, targetAddress, connection)
			sendResponse(nil, errors.Errorf("device descriptor response contains %d data bytes (expected at least 2)", len(descriptorData)))
			return
		}
		deviceDescriptor := uint16(descriptorData[0])<<8 | (uint16(descriptorData[1]) & 0xFF)
		connection.deviceDescriptor = deviceDescriptor

		// Last, not least, read the max APDU size
		// If we were able to read the max APDU size, then use the minimum of
		// the connection APDU size and the device APDU size, otherwise use the
		// default APDU Size of 15
		// Defined in: 03_05_01 Resources v01.09.03 AS Page 40
		deviceApduSize := uint16(15)
		propertyValueResponse, err := m.sendDevicePropertyReadRequest(ctx, targetAddress, 0, 56, 1, 1)
		if err != nil {
			if ctx.Err() != nil {
				m.abandonDeviceConnection(ctx, targetAddress, connection)
				sendResponse(nil, errors.Wrap(ctx.Err(), "error reading device max APDU size"))
				return
			}
		} else {
			// If the count is 0, then this property doesn't exist or the user has no permission to read it.
			// In all other cases we expect the response to contain the value.
			if propertyValueResponse.GetCount() > 0 {
				dataLength := uint8(len(propertyValueResponse.GetData()))
				data := propertyValueResponse.GetData()
				ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
				plcValue, err := driverModel.KnxPropertyParse(ctxForModel, data,
					driverModel.KnxInterfaceObjectProperty_PID_DEVICE_MAX_APDULENGTH.PropertyDataType(), dataLength)

				// Return the result
				if err == nil {
					deviceApduSize = plcValue.GetUint16()
				} else {
					m.log.Debug().Err(err).Msg("Error parsing knx property")
				}
			}
		}

		// Set the max apdu size for this connection before publishing it to concurrent callers.
		connection.setMaxApdu(uint16(math.Min(float64(deviceApduSize), 240)))
		finishConnecting()

		sendResponse(connection, nil)
	}) {
		sendResponse(nil, errors.New("connection is closed"))
	}

	return result
}

// abandonDeviceConnection ends the transport layer connection to a device that DeviceConnect
// connected to (or, with a nil connection, may have connected to) but could not set up: it forgets
// the connection, so a later DeviceConnect does not find the half set up one, and disconnects from
// the device. The disconnect is sent also when ctx is done (a cancelled browse, say), bounded by
// the request timeout, so the device is not left connected until its own connection timeout.
//
// If another DeviceConnect to the same device registered its connection meanwhile, that one is
// live: it is neither forgotten nor disconnected.
func (m *Connection) abandonDeviceConnection(ctx context.Context, targetAddress driverModel.KnxAddress, connection *KnxDeviceConnection) {
	// If the connection itself is closing, leave any registered device connection in place so
	// Close() sends T_Disconnect once under its own shutdown timeout after all operations drain.
	if m.isClosing() {
		return
	}
	// Forget it first: nobody may pick up the half set up connection while the disconnect is sent.
	if !m.removeOwnDeviceConnection(targetAddress, connection) {
		return
	}
	disconnectCtx, cancel := m.detachedRequestContext(ctx)
	defer cancel()
	if disconnectCtx.Err() != nil {
		return
	}
	if _, err := m.sendDeviceDisconnectionRequest(disconnectCtx, targetAddress); err != nil {
		m.log.Debug().Err(err).Str("targetAddress", KnxAddressToString(targetAddress)).Msg("Error disconnecting from a device whose connection could not be set up")
	}
}

// detachedRequestContext returns a context for a request that must still be sent when ctx is done,
// such as the disconnect from a device: it keeps ctx's values, not its cancellation, ends after
// the request timeout, and still cancels if the connection itself starts closing.
func (m *Connection) detachedRequestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	m.wgMu.Lock()
	opsCtx := m.ensureOperationsContextLocked()
	m.wgMu.Unlock()
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.getRequestTimeout())
	if opsCtx.Err() != nil {
		cancel()
		return detached, cancel
	}
	stop := context.AfterFunc(opsCtx, cancel)
	return detached, func() {
		stop()
		cancel()
	}
}

// parseMemoryValue decodes one value of the given datapoint type from device memory. The datapoint
// parser expects the layout of a group value payload, where a value of up to 6 bits shares the
// first byte with the APCI and any value of 8 bits or more follows a reserved byte. Memory holds
// the bare value, so that reserved byte is put in front of it here.
func parseMemoryValue(ctx context.Context, data []byte, datapointType driverModel.KnxDatapointType) (values.PlcValue, error) {
	payload := data
	if datapointType.DatapointMainType().SizeInBits() >= 8 {
		payload = append([]byte{0}, data...)
	}
	return driverModel.KnxDatapointParseWithBuffer(ctx, utils.NewReadBufferByteBased(payload), datapointType)
}

// connectedDevice returns the transport layer connection to the device at the given address,
// connecting to it first if there is none yet.
func (m *Connection) connectedDevice(ctx context.Context, targetAddress driverModel.KnxAddress) (*KnxDeviceConnection, error) {
	if connection, ok := m.getReadyDeviceConnection(targetAddress); ok {
		return connection, nil
	}
	// DeviceConnect always delivers a result and gives up soon once ctx is done. Waiting for it
	// also then makes sure no connect is under way any more when this returns.
	result := <-m.DeviceConnect(ctx, targetAddress)
	if result.err != nil {
		if ctx.Err() != nil {
			return nil, errors.Wrap(ctx.Err(), "context done while connecting to device")
		}
		return nil, errors.Wrapf(result.err, "error connecting to device at: %s", KnxAddressToString(targetAddress))
	}
	if result.connection == nil {
		return nil, errors.Errorf("unable to connect to device at: %s", KnxAddressToString(targetAddress))
	}
	return result.connection, nil
}

func (m *Connection) DeviceDisconnect(ctx context.Context, targetAddress driverModel.KnxAddress) <-chan KnxDeviceDisconnectResult {
	result := make(chan KnxDeviceDisconnectResult, 1)

	sendResponse := func(connection *KnxDeviceConnection, err error) {
		select {
		case result <- KnxDeviceDisconnectResult{
			connection: connection,
			err:        err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, errors.Errorf("panic-ed %v", err))
			}
		}()
		if connection, ok := m.getDeviceConnection(targetAddress); ok {
			_, err := m.sendDeviceDisconnectionRequest(ctx, targetAddress)

			// If Close() cancelled this operation before T_Disconnect could finish, leave the
			// entry registered so Close()'s device-disconnect loop sends T_Disconnect on its own
			// fresh shutdown context after opWg drains.
			if err != nil && ctx.Err() != nil && m.isClosing() {
				sendResponse(connection, err)
				return
			}

			// Remove the connection from the list.
			m.removeDeviceConnection(targetAddress)

			sendResponse(connection, err)
		} else {
			sendResponse(connection, nil)
		}
	}) {
		sendResponse(nil, errors.New("connection is closed"))
	}

	return result
}

func (m *Connection) DeviceAuthenticate(ctx context.Context, targetAddress driverModel.KnxAddress, buildingKey []byte) <-chan KnxDeviceAuthenticateResult {
	result := make(chan KnxDeviceAuthenticateResult, 1)

	sendResponse := func(err error) {
		select {
		case result <- KnxDeviceAuthenticateResult{
			err: err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(errors.Errorf("panic-ed %v", err))
			}
		}()
		// Connect to the device, if there is no connection yet.
		if _, err := m.connectedDevice(ctx, targetAddress); err != nil {
			sendResponse(err)
			return
		}
		authenticationLevel := uint8(0)
		authenticationResponse, err := m.sendDeviceAuthentication(ctx, targetAddress, authenticationLevel, buildingKey)
		if err == nil {
			if authenticationResponse.GetLevel() == authenticationLevel {
				sendResponse(nil)
			} else {
				// We authenticated correctly but not to the level requested.
				sendResponse(errors.Errorf("got error authenticating at device %s",
					KnxAddressToString(targetAddress)))
			}
		} else {
			sendResponse(errors.Errorf("got error authenticating at device %s", KnxAddressToString(targetAddress)))
		}
	}) {
		sendResponse(errors.New("connection is closed"))
	}

	return result
}

func (m *Connection) DeviceReadProperty(ctx context.Context, targetAddress driverModel.KnxAddress, objectId uint8, propertyId uint8, propertyIndex uint16, numElements uint8) <-chan KnxReadResult {
	result := make(chan KnxReadResult, 1)

	sendResponse := func(value values.PlcValue, numItems uint8, err error) {
		select {
		case result <- KnxReadResult{
			value:    value,
			numItems: numItems,
			err:      err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, 0, errors.Errorf("panic-ed %v", err))
			}
		}()
		// Connect to the device, if there is no connection yet.
		if _, err := m.connectedDevice(ctx, targetAddress); err != nil {
			sendResponse(nil, 0, err)
			return
		}
		propertyValueResponse, err := m.sendDevicePropertyReadRequest(ctx, targetAddress, objectId, propertyId, propertyIndex, numElements)
		if err != nil {
			sendResponse(nil, 0, err)
			return
		}
		// A count of 0 is the KNX negative response: the property does not exist or cannot be read.
		if propertyValueResponse.GetCount() == 0 {
			sendResponse(nil, 0, errors.Errorf("device %s refused property read for object %d property %d (count 0)", KnxAddressToString(targetAddress), objectId, propertyId))
			return
		}

		// Find out the type of the property
		var objectType *driverModel.KnxInterfaceObjectType
		for curObjectType := driverModel.KnxInterfaceObjectType_OT_UNKNOWN; curObjectType <= driverModel.KnxInterfaceObjectType_OT_SUNBLIND_SENSOR_BASIC; curObjectType++ {
			if curObjectType.Code() == strconv.Itoa(int(objectId)) {
				objectType = &curObjectType
				break
			}
		}
		property := driverModel.KnxInterfaceObjectProperty_PID_UNKNOWN
		if objectType != nil {
			for curProperty := driverModel.KnxInterfaceObjectProperty_PID_UNKNOWN; curProperty <= driverModel.KnxInterfaceObjectProperty_PID_SUNBLIND_SENSOR_BASIC_ENABLE_TOGGLE_MODE; curProperty++ {
				if curProperty.PropertyId() == propertyId &&
					(curProperty.ObjectType() == driverModel.KnxInterfaceObjectType_OT_GENERAL ||
						curProperty.ObjectType() == *objectType) {
					property = curProperty
					break
				}
			}
		}

		dataLength := uint8(len(propertyValueResponse.GetData()))
		data := propertyValueResponse.GetData()
		ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
		plcValue, err := driverModel.KnxPropertyParse(ctxForModel, data, property.PropertyDataType(), dataLength)
		if err != nil {
			sendResponse(nil, 0, err)
		} else {
			sendResponse(plcValue, 1, err)
		}
	}) {
		sendResponse(nil, 0, errors.New("connection is closed"))
	}

	return result
}

func (m *Connection) DeviceReadPropertyDescriptor(ctx context.Context, targetAddress driverModel.KnxAddress, objectId uint8, propertyId uint8) <-chan KnxReadResult {
	result := make(chan KnxReadResult, 1)

	sendResponse := func(value values.PlcValue, numItems uint8, err error) {
		select {
		case result <- KnxReadResult{
			value:    value,
			numItems: numItems,
			err:      err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, 0, errors.Errorf("panic-ed %v", err))
			}
		}()
		// Connect to the device, if there is no connection yet.
		if _, err := m.connectedDevice(ctx, targetAddress); err != nil {
			sendResponse(nil, 0, err)
			return
		}
		propertyDescriptionResponse, err := m.sendDevicePropertyDescriptionReadRequest(ctx, targetAddress, objectId, propertyId)
		if err != nil {
			sendResponse(nil, 0, err)
			return
		}

		val := map[string]values.PlcValue{}
		val["writable"] = spiValues.NewPlcBOOL(propertyDescriptionResponse.GetWriteEnabled())
		val["dataType"] = spiValues.NewPlcSTRING(propertyDescriptionResponse.GetPropertyDataType().Name())
		val["maxElements"] = spiValues.NewPlcUINT(propertyDescriptionResponse.GetMaxNrOfElements())
		val["readLevel"] = spiValues.NewPlcSTRING(propertyDescriptionResponse.GetReadLevel().String())
		val["writeLevel"] = spiValues.NewPlcSTRING(propertyDescriptionResponse.GetWriteLevel().String())
		str := spiValues.NewPlcStruct(val)
		sendResponse(&str, 1, nil)
	}) {
		sendResponse(nil, 0, errors.New("connection is closed"))
	}

	return result
}

func (m *Connection) DeviceReadMemory(ctx context.Context, targetAddress driverModel.KnxAddress, address uint16, numElements uint8, datapointType *driverModel.KnxDatapointType) <-chan KnxReadResult {
	result := make(chan KnxReadResult, 1)

	sendResponse := func(value values.PlcValue, numItems uint8, err error) {
		select {
		case result <- KnxReadResult{
			value:    value,
			numItems: numItems,
			err:      err,
		}:
		default:
			m.log.Trace().Err(err).Msg("dropping read result")
		}
	}

	if !m.startOperation(ctx, func(ctx context.Context) {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				// Always complete the result channel, otherwise callers
				// blocked on it would hang forever after a recovered panic.
				sendResponse(nil, 0, errors.Errorf("panic-ed %v", err))
			}
		}()
		// Set a default datatype, if none is specified
		if datapointType == nil {
			dpt := driverModel.KnxDatapointType_USINT
			datapointType = &dpt
		}

		// Connect to the device, if there is no connection yet.
		connection, err := m.connectedDevice(ctx, targetAddress)
		if err != nil {
			sendResponse(nil, 0, err)
			return
		}
		// Depending on the gateway Max APDU and the device Max APDU, split this up into multiple requests.
		// An APDU starts with the last 6 bits of the first data byte containing the count
		// followed by the 16-bit address, so these are already used.
		// A value of less than 8 bits still takes a byte of memory.
		elementSize := uint8(max(1, datapointType.DatapointMainType().SizeInBits()/8))
		remainingRequestElements := numElements
		curStartingAddress := address
		var results []values.PlcValue
		for remainingRequestElements > 0 {
			// As the maxApdu can change, we have to do this in the loop.
			maxNumBytes := uint8(min(max(int(connection.getMaxApdu())-3, 1), 63))
			numElements := min(remainingRequestElements, max(1, maxNumBytes/elementSize))
			numBytes := numElements * elementSize
			memoryReadResponse, err := m.sendDeviceMemoryReadRequest(ctx, targetAddress, curStartingAddress, numBytes)
			if err != nil {
				// Complete the result channel so callers blocked on it don't hang forever.
				sendResponse(nil, 0, errors.Wrap(err, "error reading device memory"))
				return
			}
			data := memoryReadResponse.GetData()
			// A device answers memory it doesn't have, or more than it can send at once, with no
			// data at all. Retrying would ask for the same again.
			if len(data) < int(elementSize) {
				sendResponse(nil, 0, errors.Errorf("the device at %s returned no data for %d bytes at 0x%04X",
					KnxAddressToString(targetAddress), numBytes, curStartingAddress))
				return
			}

			// If the number of bytes read is less than expected,
			// Update the connection.maxApdu value. This is required
			// as some devices seem to be sending back less than the
			// number of bytes specified than the maxApdu.
			if uint8(len(data)) < numBytes {
				connection.setMaxApdu(uint16(len(data) + 3))
			}

			// Parse the data according to the property type information
			for len(data) >= int(elementSize) && remainingRequestElements > 0 {
				plcValue, err := parseMemoryValue(ctx, data[:elementSize], *datapointType)
				// Return the result
				if err != nil {
					sendResponse(nil, 0, err)
					return
				}
				results = append(results, plcValue)

				// Update the counters and addresses.
				data = data[elementSize:]
				remainingRequestElements--
				curStartingAddress = curStartingAddress + uint16(elementSize)
			}
		}
		if len(results) > 1 {
			var plcList values.PlcValue
			plcList = spiValues.NewPlcList(results)
			sendResponse(plcList, 1, nil)
		} else if len(results) == 1 {
			sendResponse(results[0], 1, nil)
		} else {
			sendResponse(nil, 0, errors.New("no elements to read"))
		}
	}) {
		sendResponse(nil, 0, errors.New("connection is closed"))
	}

	return result
}
