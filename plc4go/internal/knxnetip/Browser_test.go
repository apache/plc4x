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
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// browseTestDevice is a device on the line behind the browse tests' stubbed gateway: it accepts
// T_Disconnect, T_Connect unless the gateway leaves it unconfirmed (silentConnect), and answers a
// DeviceDescriptor_Read only when answersData is set. Optional descriptor, properties and memory
// let tests drive CommunicationObjectQuery as well.
type browseTestDevice struct {
	address       driverModel.KnxAddress
	answersData   bool
	silentConnect bool
	descriptor    []byte
	properties    map[[3]uint16][]byte // (objectIndex, propertyId, propertyIndex) -> value
	memory        map[uint16][]byte    // start address -> content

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
			switch dataApdu := apdu.GetDataApdu().(type) {
			case driverModel.ApduDataDeviceDescriptorRead:
				device.record("DeviceDescriptor_Read")
				if device.answersData {
					descriptor := device.descriptor
					if len(descriptor) == 0 {
						descriptor = []byte{0x07, 0xB0}
					}
					return handleMessage(indication(driverModel.NewApduDataContainer(true, apdu.GetCounter(),
						driverModel.NewApduDataDeviceDescriptorResponse(0, descriptor))))
				}
				return nil
			case driverModel.ApduDataMemoryRead:
				device.record("Memory_Read")
				for start, content := range device.memory {
					if dataApdu.GetAddress() >= start && int(dataApdu.GetAddress()-start)+int(dataApdu.GetNumBytes()) <= len(content) {
						offset := int(dataApdu.GetAddress() - start)
						return handleMessage(indication(driverModel.NewApduDataContainer(true, apdu.GetCounter(),
							driverModel.NewApduDataMemoryResponse(dataApdu.GetAddress(), content[offset:offset+int(dataApdu.GetNumBytes())]))))
					}
				}
				return handleMessage(indication(driverModel.NewApduDataContainer(true, apdu.GetCounter(),
					driverModel.NewApduDataMemoryResponse(dataApdu.GetAddress(), nil))))
			case driverModel.ApduDataOther:
				if propRead, ok := dataApdu.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueRead); ok {
					key := [3]uint16{uint16(propRead.GetObjectIndex()), uint16(propRead.GetPropertyId()), propRead.GetIndex()}
					if val, found := device.properties[key]; found {
						device.record("PropertyValue_Read")
						return handleMessage(indication(driverModel.NewApduDataContainer(true, apdu.GetCounter(),
							driverModel.NewApduDataOther(driverModel.NewApduDataExtPropertyValueResponse(
								propRead.GetObjectIndex(), propRead.GetPropertyId(), 1, propRead.GetIndex(), val)))))
					}
				}
				// PropertyValue_Read of the max APDU length: the device does not have it.
				device.record("data")
				return errors.New("no such property")
			default:
				device.record("data")
				return errors.New("no such property")
			}
		}
		return errors.Errorf("unexpected request %T", frame.GetApdu())
	})
	connection.messageCodec = &browseTestCodec{stubCodec: stub}
	connection.tagHandler = NewTagHandler()
	connection.valueHandler = NewValueHandler()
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
		connection.waitWorkers()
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
		connection.waitWorkers()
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
		connection.waitWorkers()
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
		connection.waitWorkers()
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

func newComObjectTestDevice(t *testing.T, system7 bool) *browseTestDevice {
	t.Helper()
	address := driverModel.NewKnxAddress(1, 1, 5)
	if !system7 {
		desc, err := driverModel.NewGroupObjectDescriptorRealisationTypeB(
			false, true, false, true, true, true,
			driverModel.CEMIPriority_LOW, driverModel.ComObjectValueType_BIT1,
		).Serialize()
		require.NoError(t, err)
		return &browseTestDevice{
			address:     address,
			answersData: true,
			descriptor:  []byte{0x07, 0xB0},
			properties: map[[3]uint16][]byte{
				{0, 56, 1}: {0x00, 0x3C}, // max APDU 60
				{1, 7, 1}:  {0x40, 0x00}, // group address table start
				{2, 7, 1}:  {0x41, 0x00}, // association table start
				{3, 23, 1}: desc,         // com object #1
				{3, 23, 2}: desc,         // com object #2
			},
			memory: map[uint16][]byte{
				0x4000: {0x00, 0x02, 0x09, 0x01, 0x09, 0x02},
				0x4100: {0x00, 0x02, 0x00, 0x01, 0x00, 0x01, 0x00, 0x02, 0x00, 0x02},
			},
		}
	}
	desc, err := driverModel.NewGroupObjectDescriptorRealisationType7(
		0x0100, false, true, false, true, true, true,
		driverModel.CEMIPriority_LOW, driverModel.ComObjectValueType_BIT1,
	).Serialize()
	require.NoError(t, err)
	tableBase := driverModel.ComObjectTableAddresses_DEV0001914201.ComObjectTableAddress()
	return &browseTestDevice{
		address:     address,
		answersData: true,
		descriptor:  []byte{0x07, 0x01},
		properties: map[[3]uint16][]byte{
			{0, 56, 1}: {0x00, 0x3C},                   // max APDU 60
			{1, 7, 1}:  {0x40, 0x00},                   // group address table start
			{2, 7, 1}:  {0x41, 0x00},                   // association table start
			{3, 13, 1}: {0x00, 0x01, 0x91, 0x42, 0x01}, // DEV0001914201
		},
		memory: map[uint16][]byte{
			0x4000:         {0x03, 0x00, 0x00, 0x09, 0x01, 0x09, 0x02},
			0x4100:         {0x02, 0x01, 0x01, 0x02, 0x02},
			tableBase + 7:  desc, // com object #1
			tableBase + 11: desc, // com object #2
		},
	}
}

func browseComObjects(ctx context.Context, t *testing.T, connection *Connection, device *browseTestDevice, interceptor func(apiModel.PlcBrowseItem) bool) <-chan apiModel.PlcBrowseRequestResult {
	browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
	query := NewCommunicationObjectQuery(
		device.address.GetMainGroup(),
		device.address.GetMiddleGroup(),
		device.address.GetSubGroup())
	request := spiModel.NewDefaultPlcBrowseRequest(map[string]apiModel.PlcQuery{"comObjects": query}, []string{"comObjects"}, browser)
	return browser.BrowseWithInterceptor(ctx, request, interceptor)
}

// CommunicationObjectQuery ignored the browse interceptor completely, so callers could neither
// stream nor filter communication objects, and cancelling or panicking in the interceptor was
// never exercised.
func Test_Browser_communicationObjectQueryHonorsInterceptor(t *testing.T) {
	for _, variant := range []struct {
		name    string
		system7 bool
	}{
		{"SystemB", false},
		{"System7", true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			t.Run("filters items", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					device := newComObjectTestDevice(t, variant.system7)
					connection := newBrowseTestConnection(t, device)

					var seen []string
					results := browseComObjects(t.Context(), t, connection, device, func(item apiModel.PlcBrowseItem) bool {
						seen = append(seen, item.GetName())
						return item.GetName() == "#1"
					})

					result := <-results
					require.NoError(t, result.GetErr())
					require.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("comObjects"))
					assert.Equal(t, []string{"#1", "#2"}, seen, "interceptor must see every com object in deterministic order")
					items := result.GetResponse().GetQueryResults("comObjects")
					require.Len(t, items, 1, "only items accepted by the interceptor belong in the result")
					assert.Equal(t, "#1", items[0].GetName())
					_, connected := connection.getDeviceConnection(device.address)
					assert.False(t, connected, "standalone com-object query must disconnect when done")
					connection.waitWorkers()
				})
			})

			t.Run("nil interceptor keeps every item", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					device := newComObjectTestDevice(t, variant.system7)
					connection := newBrowseTestConnection(t, device)

					result := <-browseComObjects(t.Context(), t, connection, device, nil)
					require.NoError(t, result.GetErr())
					require.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("comObjects"))
					assert.Len(t, result.GetResponse().GetQueryResults("comObjects"), 2)
					_, connected := connection.getDeviceConnection(device.address)
					assert.False(t, connected)
					connection.wg.Wait()
				})
			})

			t.Run("cancel during interceptor returns ctx.Err and disconnects", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					device := newComObjectTestDevice(t, variant.system7)
					connection := newBrowseTestConnection(t, device)
					browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
					query := NewCommunicationObjectQuery(
						device.address.GetMainGroup(),
						device.address.GetMiddleGroup(),
						device.address.GetSubGroup())

					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()

					var seen []string
					items, err := browser.executeCommunicationObjectQuery(ctx, query, func(item apiModel.PlcBrowseItem) bool {
						seen = append(seen, item.GetName())
						cancel()
						return true
					})

					assert.ErrorIs(t, err, context.Canceled, "a cancelled com-object query must return ctx.Err()")
					assert.Nil(t, items)
					assert.Equal(t, []string{"#1"}, seen, "a cancelled browse must not offer further com objects")
					_, connected := connection.getDeviceConnection(device.address)
					assert.False(t, connected, "device must be disconnected before returning")
					assert.Contains(t, device.requests(), "T_Disconnect")
					connection.waitWorkers()
				})
			})

			t.Run("panic in interceptor disconnects and delivers an error", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					device := newComObjectTestDevice(t, variant.system7)
					connection := newBrowseTestConnection(t, device)

					result := <-browseComObjects(t.Context(), t, connection, device, func(apiModel.PlcBrowseItem) bool {
						panic("com-object interceptor failed")
					})

					require.Error(t, result.GetErr())
					assert.ErrorContains(t, result.GetErr(), "com-object interceptor failed")
					_, connected := connection.getDeviceConnection(device.address)
					assert.False(t, connected, "device must be disconnected after an interceptor panic")
					assert.Contains(t, device.requests(), "T_Disconnect")
					connection.waitWorkers()
				})
			})
		})
	}
}

// A CommunicationObjectQuery run inside a DeviceQuery's interceptor shares the already-open device
// connection and must leave disconnecting it to the outer DeviceQuery.
func Test_Browser_nestedCommunicationObjectQueryLeavesDisconnectToDeviceQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := newComObjectTestDevice(t, false)
		connection := newBrowseTestConnection(t, device)

		var innerSeen []string
		var innerResults []apiModel.PlcBrowseItem
		outerResult := <-browseDevice(t.Context(), t, connection, device, func(apiModel.PlcBrowseItem) bool {
			res := <-browseComObjects(t.Context(), t, connection, device, func(item apiModel.PlcBrowseItem) bool {
				innerSeen = append(innerSeen, item.GetName())
				return item.GetName() == "#2"
			})
			require.NoError(t, res.GetErr())
			innerResults = res.GetResponse().GetQueryResults("comObjects")
			_, stillConnected := connection.getDeviceConnection(device.address)
			assert.True(t, stillConnected, "nested com-object query must not disconnect a connection it did not open")
			return true
		})

		require.NoError(t, outerResult.GetErr())
		assert.Equal(t, []string{"#1", "#2"}, innerSeen)
		require.Len(t, innerResults, 1)
		assert.Equal(t, "#2", innerResults[0].GetName())
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected, "outer device query must still disconnect once done")
		disconnects := 0
		for _, req := range device.requests() {
			if req == "T_Disconnect" {
				disconnects++
			}
		}
		assert.Equal(t, 1, disconnects)
		connection.waitWorkers()
	})
}

// A concurrent DeviceQuery and CommunicationObjectQuery targeting the same device share its
// transport layer connection via browser leases: whichever query finishes first must not pull
// the connection out from under the other, and T_Disconnect is sent once when the last finishes.
func Test_Browser_concurrentDeviceAndComObjectQuerySharesConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		device := newComObjectTestDevice(t, false)
		connection := newBrowseTestConnection(t, device)

		deviceInInterceptor := make(chan struct{})
		releaseDeviceQuery := make(chan struct{})
		comObjInInterceptor := make(chan struct{})
		releaseComObjQuery := make(chan struct{})

		deviceResCh := browseDevice(t.Context(), t, connection, device, func(apiModel.PlcBrowseItem) bool {
			close(deviceInInterceptor)
			<-releaseDeviceQuery
			return true
		})
		<-deviceInInterceptor

		comObjResCh := browseComObjects(t.Context(), t, connection, device, func(item apiModel.PlcBrowseItem) bool {
			if item.GetName() == "#1" {
				close(comObjInInterceptor)
				<-releaseComObjQuery
			}
			return true
		})
		<-comObjInInterceptor

		// Let DeviceQuery finish while CommunicationObjectQuery is still active.
		close(releaseDeviceQuery)
		deviceRes := <-deviceResCh
		require.NoError(t, deviceRes.GetErr())
		_, stillConnected := connection.getDeviceConnection(device.address)
		assert.True(t, stillConnected, "DeviceQuery must not disconnect while CommunicationObjectQuery holds a lease")
		assert.NotContains(t, device.requests(), "T_Disconnect")

		// Now let CommunicationObjectQuery finish: it holds the last lease and disconnects once.
		close(releaseComObjQuery)
		comObjRes := <-comObjResCh
		require.NoError(t, comObjRes.GetErr())
		assert.Len(t, comObjRes.GetResponse().GetQueryResults("comObjects"), 2)
		_, connected := connection.getDeviceConnection(device.address)
		assert.False(t, connected, "last lease holder must disconnect the device")
		disconnects := 0
		for _, req := range device.requests() {
			if req == "T_Disconnect" {
				disconnects++
			}
		}
		assert.Equal(t, 1, disconnects)
		connection.waitWorkers()
	})
}

// requireReadValue must return an error instead of panicking when a read result has a nil response
// or a nil value, and must surface ctx.Err() when cancelled.
func Test_Browser_requireReadValue_handlesNilResponse(t *testing.T) {
	nilRespResult := spiModel.NewDefaultPlcReadRequestResult(nil, nil, nil)
	val, err := requireReadValue(t.Context(), nilRespResult, "groupAddressTable", "the group address table content")
	assert.Nil(t, val)
	assert.ErrorContains(t, err, "empty response")

	nonOKResp := spiModel.NewDefaultPlcReadResponse(nil,
		map[string]apiModel.PlcResponseCode{"groupAddressTable": apiModel.PlcResponseCode_REMOTE_BUSY},
		nil)
	val, err = requireReadValue(t.Context(), spiModel.NewDefaultPlcReadRequestResult(nil, nonOKResp, nil), "groupAddressTable", "the group address table content")
	assert.Nil(t, val)
	assert.ErrorContains(t, err, "REMOTE_BUSY")

	nilValResp := spiModel.NewDefaultPlcReadResponse(nil,
		map[string]apiModel.PlcResponseCode{"groupAddressTable": apiModel.PlcResponseCode_OK},
		map[string]apiValues.PlcValue{"groupAddressTable": nil})
	val, err = requireReadValue(t.Context(), spiModel.NewDefaultPlcReadRequestResult(nil, nilValResp, nil), "groupAddressTable", "the group address table content")
	assert.Nil(t, val)
	assert.ErrorContains(t, err, "empty value")

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	val, err = requireReadValue(canceledCtx, spiModel.NewDefaultPlcReadRequestResult(nil, nonOKResp, nil), "groupAddressTable", "the group address table content")
	assert.Nil(t, val)
	assert.ErrorIs(t, err, context.Canceled)
}

// When releaseDevice drops the last browser lease and sends T_Disconnect, a concurrent
// acquireDeviceLease for the same device must wait until the disconnect completes and removes the
// old entry before inspecting DeviceConnections, so it does not reuse a closing connection.
func Test_Browser_acquireDeviceLeaseWaitsForInFlightDisconnect(t *testing.T) {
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
		res := <-connection.DeviceConnect(t.Context(), device.address)
		require.NoError(t, res.err)

		releaseDone := make(chan struct{})
		go func() {
			defer close(releaseDone)
			browser.releaseDevice(t.Context(), device.address)
		}()
		<-disconnectStarted

		// A cancelled caller waiting to acquire the lease must abort promptly.
		canceledCtx, cancelWait := context.WithCancel(t.Context())
		waitErr := make(chan error, 1)
		go func() { waitErr <- connection.acquireDeviceLease(canceledCtx, device.address) }()
		synctest.Wait()
		cancelWait()
		assert.ErrorIs(t, <-waitErr, context.Canceled)

		// A live caller must wait until the in-flight T_Disconnect finishes removing the device.
		acquireDone := make(chan error, 1)
		go func() { acquireDone <- connection.acquireDeviceLease(t.Context(), device.address) }()
		synctest.Wait()
		select {
		case err := <-acquireDone:
			t.Fatalf("acquireDeviceLease returned (%v) while T_Disconnect was still in flight", err)
		default:
		}

		close(releaseDisconnect)
		<-releaseDone
		require.NoError(t, <-acquireDone)
		_, stillConnected := connection.getDeviceConnection(device.address)
		assert.False(t, stillConnected, "old connection must be gone before the new lease holder proceeds")
		browser.releaseDevice(t.Context(), device.address)
		connection.waitWorkers()
	})
}

// Multiple group addresses associated with the same System B com-object number must not emit
// duplicate property reads, and cancelling during a read (including the non-SystemB/System7 else
// branch) must return ctx.Err() instead of REMOTE_BUSY or nil.
func Test_Browser_comObjectQuery_deduplicatesSystemBAndReturnsCtxErrOnCancelledRead(t *testing.T) {
	t.Run("SystemB deduplicates shared com-object number", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			desc, err := driverModel.NewGroupObjectDescriptorRealisationTypeB(
				false, true, false, true, true, true,
				driverModel.CEMIPriority_LOW, driverModel.ComObjectValueType_BIT1,
			).Serialize()
			require.NoError(t, err)
			address := driverModel.NewKnxAddress(1, 1, 5)
			device := &browseTestDevice{
				address:     address,
				answersData: true,
				descriptor:  []byte{0x07, 0xB0},
				properties: map[[3]uint16][]byte{
					{0, 56, 1}: {0x00, 0x3C},
					{1, 7, 1}:  {0x40, 0x00},
					{2, 7, 1}:  {0x41, 0x00},
					{3, 23, 1}: desc, // shared by both 1/1/1 and 1/1/2
				},
				memory: map[uint16][]byte{
					0x4000: {0x00, 0x02, 0x09, 0x01, 0x09, 0x02},
					0x4100: {0x00, 0x02, 0x00, 0x01, 0x00, 0x01, 0x00, 0x02, 0x00, 0x01},
				},
			}
			connection := newBrowseTestConnection(t, device)
			var comObjPropReads int
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if tr, ok := msg.(driverModel.TunnelingRequest); ok {
						if lreq, ok := tr.GetCemi().(driverModel.LDataReq); ok {
							if ext, ok := lreq.GetDataFrame().(driverModel.LDataExtended); ok {
								if dc, ok := ext.GetApdu().(driverModel.ApduDataContainer); ok {
									if other, ok := dc.GetDataApdu().(driverModel.ApduDataOther); ok {
										if pr, ok := other.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueRead); ok && pr.GetObjectIndex() == 3 && pr.GetPropertyId() == 23 {
											comObjPropReads++
										}
									}
								}
							}
						}
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			var seen []string
			res := <-browseComObjects(t.Context(), t, connection, device, func(item apiModel.PlcBrowseItem) bool {
				seen = append(seen, item.GetTag().GetAddressString())
				return true
			})
			require.NoError(t, res.GetErr())
			assert.Equal(t, 1, comObjPropReads, "shared com-object #1 must be read once, not duplicated")
			assert.Equal(t, []string{"1/1/1:BOOL", "1/1/2:BOOL"}, seen)
			connection.waitWorkers()
		})
	})

	t.Run("else branch returns ctx.Err when cancelled during read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			address := driverModel.NewKnxAddress(1, 1, 5)
			device := &browseTestDevice{
				address:     address,
				answersData: true,
				descriptor:  []byte{0x00, 0x12}, // neither SystemB nor System7
				properties: map[[3]uint16][]byte{
					{0, 56, 1}: {0x00, 0x3C},
					{1, 7, 1}:  {0x40, 0x00},
					{2, 7, 1}:  {0x41, 0x00},
					// 3/7 intentionally absent so we hold it until cancel
				},
				memory: map[uint16][]byte{
					0x4000: {0x02, 0x00, 0x00, 0x09, 0x01},
					0x4100: {0x01, 0x01, 0x01},
				},
			}
			connection := newBrowseTestConnection(t, device)
			inElseRead := make(chan struct{})
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if tr, ok := msg.(driverModel.TunnelingRequest); ok {
						if lreq, ok := tr.GetCemi().(driverModel.LDataReq); ok {
							if ext, ok := lreq.GetDataFrame().(driverModel.LDataExtended); ok {
								if dc, ok := ext.GetApdu().(driverModel.ApduDataContainer); ok {
									if other, ok := dc.GetDataApdu().(driverModel.ApduDataOther); ok {
										if pr, ok := other.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueRead); ok && pr.GetObjectIndex() == 3 && pr.GetPropertyId() == 7 {
											close(inElseRead)
											return nil // stays silent until ctx cancels
										}
									}
								}
							}
						}
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				_, err := browser.executeCommunicationObjectQuery(ctx, NewCommunicationObjectQuery(1, 1, 5), nil)
				errCh <- err
			}()
			<-inElseRead
			cancel()

			assert.ErrorIs(t, <-errCh, context.Canceled, "cancelled read in else branch must return ctx.Err()")
			_, connected := connection.getDeviceConnection(device.address)
			assert.False(t, connected)
			connection.waitWorkers()
		})
	})
}

// Connection.Close() must cancel and drain active DeviceQuery and CommunicationObjectQuery browses
// (tracked on opWg/opsCtx) and those closed browses must return INTERNAL_ERROR rather than OK.
func Test_Browser_Close_cancelsAndWaitsForActiveBrowseQueries(t *testing.T) {
	t.Run("DeviceQuery", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			device := &browseTestDevice{address: driverModel.NewKnxAddress(1, 1, 5)}
			connection := newBrowseTestConnection(t, device)
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if _, ok := msg.(driverModel.DisconnectRequest); ok {
						return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			browser := NewBrowser(connection, connection.messageCodec, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
			query := NewDeviceQuery("1", "1", "[5-6]")
			req := spiModel.NewDefaultPlcBrowseRequest(map[string]apiModel.PlcQuery{"devices": query}, []string{"devices"}, browser)
			resCh := browser.BrowseWithInterceptor(t.Context(), req, nil)
			synctest.Wait()
			require.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read"}, device.requests())

			require.NoError(t, connection.Close())
			res := <-resCh
			require.NoError(t, res.GetErr())
			assert.Equal(t, apiModel.PlcResponseCode_INTERNAL_ERROR, res.GetResponse().GetResponseCode("devices"))
			assert.Equal(t, []string{"T_Connect", "DeviceDescriptor_Read", "T_Disconnect"}, device.requests(),
				"must stop without probing 1.1.6 and disconnect 1.1.5 via Close()")

			// A browse started after Close must fail immediately with INTERNAL_ERROR.
			postCloseRes := <-browser.BrowseWithInterceptor(t.Context(), req, nil)
			require.NoError(t, postCloseRes.GetErr())
			assert.Equal(t, apiModel.PlcResponseCode_INTERNAL_ERROR, postCloseRes.GetResponse().GetResponseCode("devices"))
		})
	})

	t.Run("CommunicationObjectQuery", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			device := newComObjectTestDevice(t, false)
			delete(device.properties, [3]uint16{2, 7, 1}) // stall at association table read
			connection := newBrowseTestConnection(t, device)
			stalled := make(chan struct{})
			baseCodec := connection.messageCodec
			connection.messageCodec = &funcCodec{
				MessageCodec: baseCodec,
				transport:    baseCodec.(spi.TransportInstanceExposer).GetTransportInstance(),
				sendRequest: func(ctx context.Context, info string, msg spi.Message, acc spi.AcceptsMessage, hm spi.HandleMessage, he spi.HandleError) error {
					if _, ok := msg.(driverModel.DisconnectRequest); ok {
						return hm(driverModel.NewDisconnectResponse(1, driverModel.Status_NO_ERROR))
					}
					if tr, ok := msg.(driverModel.TunnelingRequest); ok {
						if lreq, ok := tr.GetCemi().(driverModel.LDataReq); ok {
							if ext, ok := lreq.GetDataFrame().(driverModel.LDataExtended); ok {
								if dc, ok := ext.GetApdu().(driverModel.ApduDataContainer); ok {
									if other, ok := dc.GetDataApdu().(driverModel.ApduDataOther); ok {
										if pr, ok := other.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueRead); ok && pr.GetObjectIndex() == 2 && pr.GetPropertyId() == 7 {
											close(stalled)
											return nil
										}
									}
								}
							}
						}
					}
					return baseCodec.SendRequest(ctx, info, msg, acc, hm, he)
				},
			}

			resCh := browseComObjects(t.Context(), t, connection, device, nil)
			<-stalled

			require.NoError(t, connection.Close())
			res := <-resCh
			require.NoError(t, res.GetErr())
			assert.Equal(t, apiModel.PlcResponseCode_INTERNAL_ERROR, res.GetResponse().GetResponseCode("comObjects"))
			_, stillConnected := connection.getDeviceConnection(device.address)
			assert.False(t, stillConnected)
			assert.Contains(t, device.requests(), "T_Disconnect")
		})
	})
}
