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

package ads

import (
	"context"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// fakeDevice answers AddDeviceNotification and DeleteDeviceNotification on a test transport and
// records what it was asked. A result left out of the maps is OK.
type fakeDevice struct {
	mu            sync.Mutex
	addResults    []readWriteModel.ReturnCode
	addHandles    []uint32
	deleteResults map[uint32]readWriteModel.ReturnCode
	deleted       []uint32
	added         []readWriteModel.AdsAddDeviceNotificationRequest
}

func (d *fakeDevice) answer(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var response readWriteModel.AmsPacket
	switch request := packet.GetUserdata().(type) {
	case readWriteModel.AdsAddDeviceNotificationRequest:
		d.added = append(d.added, request)
		result, handle := readWriteModel.ReturnCode_OK, uint32(0)
		if len(d.addResults) > 0 {
			result, d.addResults = d.addResults[0], d.addResults[1:]
		}
		if len(d.addHandles) > 0 {
			handle, d.addHandles = d.addHandles[0], d.addHandles[1:]
		}
		response = readWriteModel.NewAdsAddDeviceNotificationResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), result, handle)
	case readWriteModel.AdsDeleteDeviceNotificationRequest:
		handle := request.GetNotificationHandle()
		d.deleted = append(d.deleted, handle)
		result, ok := d.deleteResults[handle]
		if !ok {
			result = readWriteModel.ReturnCode_OK
		}
		response = readWriteModel.NewAdsDeleteDeviceNotificationResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), result)
	default:
		return
	}
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func (d *fakeDevice) addRequests() []readWriteModel.AdsAddDeviceNotificationRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]readWriteModel.AdsAddDeviceNotificationRequest(nil), d.added...)
}

func (d *fakeDevice) deletedHandles() []uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]uint32(nil), d.deleted...)
}

// connectionWithFakeDevice is a connection whose codec talks to device over a test transport.
func connectionWithFakeDevice(t *testing.T, device *fakeDevice) *Connection {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance, ok := transportInstance.(*test.TransportInstance)
	require.True(t, ok)
	testTransportInstance.SetWriteInterceptor(device.answer)
	codec := NewMessageCodec(testTransportInstance, _options...)
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() {
		_ = codec.Disconnect()
	})
	connection, err := NewConnection(codec, model.Configuration{
		SourceAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1),
		SourceAmsPort:  65534,
		TargetAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1),
		TargetAmsPort:  851,
	}, nil, _options...)
	require.NoError(t, err)
	return connection
}

// subscribeWithoutDevice registers a subscription as if the device had answered with the given
// notification handle.
func subscribeWithoutDevice(connection *Connection, notificationHandle uint32) apiModel.PlcSubscriptionHandle {
	handle := model.NewAdsSubscriptionHandle(connection, "INT", model.DirectPlcTag{DataType: SynthesizePrimitiveType("INT")})
	connection.subscriptions[notificationHandle] = handle
	return handle
}

func unsubscribe(t *testing.T, handles ...apiModel.PlcSubscriptionHandle) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := <-spiModel.NewDefaultPlcUnsubscriptionRequest(handles).Execute(ctx)
	require.NotNil(t, result)
	return result.GetErr()
}

// Unsubscribing deletes the device notification behind the handle, and only that one; asking
// again sends nothing.
func TestUnsubscribe_deletesTheNotificationOfThatHandleOnly(t *testing.T) {
	device := &fakeDevice{}
	connection := connectionWithFakeDevice(t, device)
	first := subscribeWithoutDevice(connection, 7)
	subscribeWithoutDevice(connection, 9)

	require.NoError(t, unsubscribe(t, first))
	assert.Equal(t, []uint32{7}, device.deletedHandles())
	assert.NotContains(t, connection.subscriptions, uint32(7))
	assert.Contains(t, connection.subscriptions, uint32(9))

	require.NoError(t, unsubscribe(t, first))
	assert.Equal(t, []uint32{7}, device.deletedHandles(), "nothing is deleted twice")
}

// A notification the device no longer knows is not an error: TwinCAT 2 answers 0x715 once the
// connection that added it has closed, a restarted runtime 0x714. Any other refusal is.
func TestUnsubscribe_aNotificationAlreadyGoneIsNotAnError(t *testing.T) {
	device := &fakeDevice{deleteResults: map[uint32]readWriteModel.ReturnCode{
		3: readWriteModel.ReturnCode_ADSERR_DEVICE_NOTIFYHNDINVALID,
		4: readWriteModel.ReturnCode_ADSERR_DEVICE_CLIENTUNKNOWN,
		5: readWriteModel.ReturnCode_ADSERR_DEVICE_SRVNOTSUPP,
	}}
	connection := connectionWithFakeDevice(t, device)
	invalid := subscribeWithoutDevice(connection, 3)
	unknownClient := subscribeWithoutDevice(connection, 4)
	refused := subscribeWithoutDevice(connection, 5)

	assert.NoError(t, unsubscribe(t, invalid, unknownClient))
	assert.Error(t, unsubscribe(t, refused))
	assert.ElementsMatch(t, []uint32{3, 4, 5}, device.deletedHandles())
	assert.Empty(t, connection.subscriptions)
}

// Closing deletes every notification the connection still holds, before the connection goes.
func TestClose_deletesTheNotificationsLeft(t *testing.T) {
	device := &fakeDevice{}
	connection := connectionWithFakeDevice(t, device)
	subscribeWithoutDevice(connection, 12)
	subscribeWithoutDevice(connection, 13)

	require.NoError(t, connection.Close())
	assert.Equal(t, []uint32{12, 13}, device.deletedHandles())
	assert.Empty(t, connection.subscriptions)
}

// A notification the device refuses to add gives no subscription handle, and nothing is kept for
// it; one it accepts is kept under the handle the device returned.
func TestSubscribe_aRefusedNotificationIsAnError(t *testing.T) {
	device := &fakeDevice{
		addResults: []readWriteModel.ReturnCode{readWriteModel.ReturnCode_ADSERR_DEVICE_INVALIDSIZE, readWriteModel.ReturnCode_OK},
		addHandles: []uint32{0, 21},
	}
	connection := connectionWithFakeDevice(t, device)
	tag := model.DirectPlcTag{IndexGroup: 0x4040, IndexOffset: 0x3e, DataType: SynthesizePrimitiveType("INT")}
	request := spiModel.NewDefaultPlcSubscriptionRequest(connection, []string{"value"},
		map[string]apiModel.PlcSubscriptionTag{"value": tag},
		map[string]apiModel.PlcSubscriptionType{"value": apiModel.SubscriptionChangeOfState},
		map[string]time.Duration{"value": time.Second},
		map[string][]apiModel.PlcSubscriptionEventConsumer{"value": nil})

	refused := <-connection.subscribe(t.Context(), request)
	assert.Error(t, refused.GetErr())
	assert.Empty(t, connection.subscriptions)

	accepted := <-connection.subscribe(t.Context(), request)
	require.NoError(t, accepted.GetErr())
	assert.Contains(t, connection.subscriptions, uint32(21))
}

// The device reads the cycle time and the maximum delay of a notification in units of 100 ns
// (TwinCAT 2 and 3, GH-2917): the interval is sent in those units, and an interval the 32-bit
// field cannot hold is refused before anything is sent.
func TestSubscribe_theIntervalIsSentInUnitsOf100Nanoseconds(t *testing.T) {
	device := &fakeDevice{addHandles: []uint32{31}}
	connection := connectionWithFakeDevice(t, device)
	tag := model.DirectPlcTag{IndexGroup: 0x4040, IndexOffset: 0x3e, DataType: SynthesizePrimitiveType("INT")}
	subscriptionWithInterval := func(interval time.Duration) apiModel.PlcSubscriptionRequest {
		return spiModel.NewDefaultPlcSubscriptionRequest(connection, []string{"value"},
			map[string]apiModel.PlcSubscriptionTag{"value": tag},
			map[string]apiModel.PlcSubscriptionType{"value": apiModel.SubscriptionChangeOfState},
			map[string]time.Duration{"value": interval},
			map[string][]apiModel.PlcSubscriptionEventConsumer{"value": nil})
	}

	accepted := <-connection.subscribe(t.Context(), subscriptionWithInterval(500*time.Millisecond))
	require.NoError(t, accepted.GetErr())
	added := device.addRequests()
	require.Len(t, added, 1)
	assert.Equal(t, uint32(5_000_000), added[0].GetCycleTimeInMs())
	assert.Equal(t, uint32(0), added[0].GetMaxDelayInMs())

	for _, interval := range []time.Duration{10 * time.Minute, -time.Millisecond} {
		refused := <-connection.subscribe(t.Context(), subscriptionWithInterval(interval))
		require.Error(t, refused.GetErr(), interval)
		assert.Contains(t, refused.GetErr().Error(), interval.String())
	}
	assert.Len(t, device.addRequests(), 1, "a refused interval sends nothing")
}

// As in plc4j, one interval the device cannot take refuses the whole request before any
// notification is added, rather than leaving the other tags subscribed behind an error.
func TestSubscribe_anIntervalTooLongRefusesTheWholeRequest(t *testing.T) {
	device := &fakeDevice{}
	connection := connectionWithFakeDevice(t, device)
	tag := model.DirectPlcTag{IndexGroup: 0x4040, IndexOffset: 0x3e, DataType: SynthesizePrimitiveType("INT")}
	request := spiModel.NewDefaultPlcSubscriptionRequest(connection, []string{"fine", "tooLong"},
		map[string]apiModel.PlcSubscriptionTag{"fine": tag, "tooLong": tag},
		map[string]apiModel.PlcSubscriptionType{"fine": apiModel.SubscriptionChangeOfState, "tooLong": apiModel.SubscriptionChangeOfState},
		map[string]time.Duration{"fine": time.Second, "tooLong": 10 * time.Minute},
		map[string][]apiModel.PlcSubscriptionEventConsumer{"fine": nil, "tooLong": nil})

	result := <-connection.Subscribe(t.Context(), request)
	require.Error(t, result.GetErr())
	assert.Contains(t, result.GetErr().Error(), "tooLong")
	assert.Empty(t, device.addRequests(), "nothing is subscribed")
	assert.Empty(t, connection.subscriptions)
}

// A cyclic subscription was sent as an ON_CHANGE notification, so the device reported the value
// only when it changed instead of every interval. As in plc4j, a cyclic subscription is sent as
// CYCLIC and every other kind as ON_CHANGE.
func TestSubscribe_theTransmissionModeFollowsTheSubscriptionType(t *testing.T) {
	tag := model.DirectPlcTag{IndexGroup: 0x4040, IndexOffset: 0x3e, DataType: SynthesizePrimitiveType("INT")}
	for subscriptionType, mode := range map[apiModel.PlcSubscriptionType]readWriteModel.AdsTransMode{
		apiModel.SubscriptionCyclic:        readWriteModel.AdsTransMode_CYCLIC,
		apiModel.SubscriptionChangeOfState: readWriteModel.AdsTransMode_ON_CHANGE,
		apiModel.SubscriptionEvent:         readWriteModel.AdsTransMode_ON_CHANGE,
	} {
		t.Run(subscriptionType.String(), func(t *testing.T) {
			device := &fakeDevice{addHandles: []uint32{41}}
			connection := connectionWithFakeDevice(t, device)
			request := spiModel.NewDefaultPlcSubscriptionRequest(connection, []string{"value"},
				map[string]apiModel.PlcSubscriptionTag{"value": tag},
				map[string]apiModel.PlcSubscriptionType{"value": subscriptionType},
				map[string]time.Duration{"value": time.Second},
				map[string][]apiModel.PlcSubscriptionEventConsumer{"value": nil})

			result := <-connection.subscribe(t.Context(), request)
			require.NoError(t, result.GetErr())
			added := device.addRequests()
			require.Len(t, added, 1)
			assert.Equal(t, mode, added[0].GetTransmissionMode())
			assert.Equal(t, uint32(10_000_000), added[0].GetCycleTimeInMs())
		})
	}
}
