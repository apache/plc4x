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
	"strconv"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// browseTestDevice is a device on the line behind the browse tests' stubbed gateway: it accepts
// T_Disconnect, T_Connect unless the gateway leaves it unconfirmed (silentConnect), and answers a
// DeviceDescriptor_Read only when answersData is set.
type browseTestDevice struct {
	address       driverModel.KnxAddress
	answersData   bool
	silentConnect bool

	mu   sync.Mutex
	sent []string // the requests the client sent, in order
}

func (d *browseTestDevice) record(request string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, request)
}

func (d *browseTestDevice) requests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.sent...)
}

// browseTestCodec refuses a request whose context is done, as the default codec does, and hands
// every other one to the device.
type browseTestCodec struct {
	*stubCodec
}

func (c *browseTestCodec) SendRequest(ctx context.Context, interactionInfo string, message spi.Message, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) error {
	if err := ctx.Err(); err != nil {
		return errors.Wrap(err, "Not sending message as context is aborted")
	}
	return c.stubCodec.SendRequest(ctx, interactionInfo, message, acceptsMessage, handleMessage, handleError)
}

// newBrowseTestConnection returns a connection whose gateway puts every frame onto the line and
// confirms it, with the given device as the only one on the line.
func newBrowseTestConnection(t *testing.T, device *browseTestDevice) *Connection {
	t.Helper()
	client := driverModel.NewKnxAddress(1, 1, 250)
	frameFrom := func(source driverModel.KnxAddress, destination driverModel.KnxAddress, cemi func(driverModel.LDataFrame) driverModel.CEMI, apdu driverModel.Apdu) driverModel.TunnelingRequest {
		return driverModel.NewTunnelingRequest(
			driverModel.NewTunnelingRequestDataBlock(1, 0),
			cemi(driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_SYSTEM,
				false, false, false, 6, 0, source, KnxAddressToByteArray(destination), apdu)))
	}
	confirmation := func(apdu driverModel.Apdu) driverModel.TunnelingRequest {
		return frameFrom(client, device.address, func(frame driverModel.LDataFrame) driverModel.CEMI {
			return driverModel.NewLDataCon(0, nil, frame)
		}, apdu)
	}
	indication := func(apdu driverModel.Apdu) driverModel.TunnelingRequest {
		return frameFrom(device.address, client, func(frame driverModel.LDataFrame) driverModel.CEMI {
			return driverModel.NewLDataInd(0, nil, frame)
		}, apdu)
	}
	connection, stub := newStubbedConnection(t, nil, func(message spi.Message, handleMessage spi.HandleMessage, _ spi.HandleError) error {
		frame := message.(driverModel.TunnelingRequest).GetCemi().(driverModel.LDataReq).GetDataFrame().(driverModel.LDataExtended)
		switch apdu := frame.GetApdu().(type) {
		case driverModel.ApduControlContainer:
			switch apdu.GetControlApdu().(type) {
			case driverModel.ApduControlConnect:
				device.record("T_Connect")
				if device.silentConnect {
					return nil
				}
				return handleMessage(confirmation(apdu))
			case driverModel.ApduControlDisconnect:
				device.record("T_Disconnect")
				return handleMessage(confirmation(apdu))
			case driverModel.ApduControlAck:
				device.record("T_ACK")
				return handleMessage(confirmation(apdu))
			}
		case driverModel.ApduDataContainer:
			switch apdu.GetDataApdu().(type) {
			case driverModel.ApduDataDeviceDescriptorRead:
				device.record("DeviceDescriptor_Read")
				if device.answersData {
					return handleMessage(indication(driverModel.NewApduDataContainer(true, apdu.GetCounter(),
						driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0}))))
				}
				return nil
			default:
				// PropertyValue_Read of the max APDU length: the device does not have it.
				device.record("data")
				return errors.New("no such property")
			}
		}
		return errors.Errorf("unexpected request %T", frame.GetApdu())
	})
	connection.messageCodec = &browseTestCodec{stubCodec: stub}
	connection.ClientKnxAddress = client
	connection.CommunicationChannelId = 1
	connection.DeviceConnections = map[uint16]*KnxDeviceConnection{}
	return connection
}

func browseDevice(ctx context.Context, t *testing.T, connection *Connection, device *browseTestDevice, interceptor func(apiModel.PlcBrowseItem) bool) <-chan apiModel.PlcBrowseRequestResult {
	browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
	query := NewDeviceQuery(
		strconv.Itoa(int(device.address.GetMainGroup())),
		strconv.Itoa(int(device.address.GetMiddleGroup())),
		strconv.Itoa(int(device.address.GetSubGroup())))
	request := spiModel.NewDefaultPlcBrowseRequest(map[string]apiModel.PlcQuery{"devices": query}, []string{"devices"}, browser)
	return browser.BrowseWithInterceptor(ctx, request, interceptor)
}

// A browse cancelled while the device query waited for a device's descriptor returned its
// result at once, while the device connect it had started kept waiting for the codec to expire
// the request, and the device stayed registered (and connected) with a half set up connection.
// Now the result comes only after the device connect ended and the device was disconnected.
func Test_Browser_cancelledDeviceQueryEndsItsDeviceWorkBeforeTheResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5)}
		connection := newBrowseTestConnection(t, device)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		results := browseDevice(ctx, t, connection, device, nil)
		// The device query connected and waits for the descriptor of the silent device.
		synctest.Wait()
		require.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read"}, device.requests())
		cancel()

		result := <-results
		require.NoError(t, result.GetErr())
		assert.Empty(t, result.GetResponse().GetQueryResults("devices"))
		assert.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read", "T_Disconnect"}, device.requests(),
			"the device must be disconnected before the result")
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected, "the half set up device connection must be gone")
		// Every worker of the connection has ended: synctest.Test fails on one left blocked.
		connection.wg.Wait()
	})
}

// A browse cancelled while the device query waited for the confirmation of its T_Connect left the
// device connected, if the T_Connect had reached it, until the device's own connection timeout.
func Test_Browser_cancelledDuringTheConnectStillDisconnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), silentConnect: true}
		connection := newBrowseTestConnection(t, device)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		results := browseDevice(ctx, t, connection, device, nil)
		synctest.Wait()
		require.Equal(t, []string{"T_Connect"}, device.requests())
		cancel()

		result := <-results
		require.NoError(t, result.GetErr())
		assert.Empty(t, result.GetResponse().GetQueryResults("devices"))
		assert.Equal(t, []string{"T_Connect", "T_Disconnect"}, device.requests())
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected)
		connection.wg.Wait()
	})
}

// A browse cancelled while the interceptor looked at a device disconnected it with the cancelled
// context, which the codec refuses: the device stayed connected until its own timeout.
func Test_Browser_cancelledDuringTheInterceptorStillDisconnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), answersData: true}
		connection := newBrowseTestConnection(t, device)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		results := browseDevice(ctx, t, connection, device, func(apiModel.PlcBrowseItem) bool {
			cancel()
			return true
		})

		result := <-results
		require.NoError(t, result.GetErr())
		assert.Len(t, result.GetResponse().GetQueryResults("devices"), 1)
		assert.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read", "T_ACK", "data", "T_Disconnect"}, device.requests())
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected)
		connection.wg.Wait()
	})
}

// A panic in the interceptor was recovered without a result: the caller waited for it until its
// own context ended, and the device stayed connected.
func Test_Browser_panicInTheInterceptorDisconnectsAndDeliversAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5), answersData: true}
		connection := newBrowseTestConnection(t, device)

		results := browseDevice(t.Context(), t, connection, device, func(apiModel.PlcBrowseItem) bool {
			panic("interceptor failed")
		})

		result := <-results
		require.Error(t, result.GetErr())
		assert.ErrorContains(t, result.GetErr(), "interceptor failed")
		assert.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read", "T_ACK", "data", "T_Disconnect"}, device.requests())
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected)
		connection.wg.Wait()
	})
}

// Two DeviceConnects to the same device can run at once. The one that could not set up its
// connection must not forget or disconnect the one the other registered meanwhile.
func Test_Connection_abandonDeviceConnection_leavesAnotherConnectionAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5)}
		connection := newBrowseTestConnection(t, device)
		live := &KnxDeviceConnection{address: device.address}
		connection.addDeviceConnection(live)

		connection.abandonDeviceConnection(t.Context(), device.address, &KnxDeviceConnection{address: device.address})
		connection.abandonDeviceConnection(t.Context(), device.address, nil)

		registered, ok := connection.getDeviceConnection(device.address)
		require.True(t, ok)
		assert.Same(t, live, registered)
		assert.Empty(t, device.requests())

		connection.abandonDeviceConnection(t.Context(), device.address, live)
		_, ok = connection.getDeviceConnection(device.address)
		assert.False(t, ok)
		assert.Equal(t, []string{"T_Disconnect"}, device.requests())
	})
}
