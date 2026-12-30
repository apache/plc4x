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
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

func notificationFrame(t *testing.T, handle uint32, data []byte) []byte {
	t.Helper()
	sample := readWriteModel.NewAdsNotificationSample(handle, uint32(len(data)), data)
	stamp := readWriteModel.NewAdsStampHeader(0, 1, []readWriteModel.AdsNotificationSample{sample})
	request := readWriteModel.NewAdsDeviceNotificationRequest(
		readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1), 65534,
		readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1), 851,
		readWriteModel.ReturnCode_OK, 0, 0, 1, []readWriteModel.AdsStampHeader{stamp})
	frame, err := readWriteModel.NewAmsTCPPacket(request).Serialize()
	require.NoError(t, err)
	return frame
}

// The version watch reads the value of OnlineChangeCnt with GetUint32, whatever type the device's
// symbol table gave the symbol. A notification of a value of another type makes that consumer
// panic. The worker that hands out the notifications must survive it: the notifications of every
// other subscription of the connection keep arriving.
func TestIncomingMessageWorker_survivesAConsumerThatPanics(t *testing.T) {
	t.Skip("fails until the fix lands: the recover of startIncomingMessageWorker is outside its loop, so one panicking consumer ends the worker for good")
	connection := tablelessConnection(t, &tablelessDevice{})
	transportInstance := connection.messageCodec.(spi.TransportInstanceExposer).GetTransportInstance().(*test.TransportInstance)

	// The device declared the version as a BOOL; the version watch reads it as a UDINT.
	versionHandle := model.NewAdsSubscriptionHandle(connection, "onlineVersion", model.DirectPlcTag{
		DataType: SynthesizePrimitiveType("BOOL"),
	})
	versionHandle.Register(func(event apiModel.PlcSubscriptionEvent) {
		_ = event.GetValue("onlineVersion").GetUint32()
	})
	received := make(chan int16, 1)
	valueHandle := model.NewAdsSubscriptionHandle(connection, "value", model.DirectPlcTag{
		DataType: SynthesizePrimitiveType("INT"),
	})
	valueHandle.Register(func(event apiModel.PlcSubscriptionEvent) {
		received <- event.GetValue("value").GetInt16()
	})
	connection.subscriptionsMutex.Lock()
	connection.subscriptions[1] = versionHandle
	connection.subscriptions[2] = valueHandle
	connection.subscriptionsMutex.Unlock()

	transportInstance.FillReadBuffer(notificationFrame(t, 1, []byte{0x01}))
	transportInstance.FillReadBuffer(notificationFrame(t, 2, []byte{0x2a, 0x00}))

	select {
	case value := <-received:
		require.Equal(t, int16(42), value)
	case <-time.After(3 * time.Second):
		t.Fatal("the notification of the other subscription never arrived")
	}
}

// A subscription's notifications can arrive as soon as the device confirmed it, while the caller
// is still registering its consumers on the handle it got back. Registering a consumer and handing
// out a notification at the same time must be safe. This test fails under -race only.
func TestSubscriptionHandle_registeringWhileNotificationsArriveIsSafe(t *testing.T) {
	t.Skip("fails until the fix lands: AdsSubscriptionHandle.consumers is appended to by Register and read by PublishPlcValue without a lock (fails under -race)")
	connection := &Connection{subscriptions: map[uint32]apiModel.PlcSubscriptionHandle{}}
	handle := model.NewAdsSubscriptionHandle(connection, "value", model.DirectPlcTag{
		DataType: SynthesizePrimitiveType("INT"),
	})
	handle.Register(func(apiModel.PlcSubscriptionEvent) {})
	connection.subscriptions[2] = handle
	sample := readWriteModel.NewAdsNotificationSample(2, 2, []byte{0x2a, 0x00})
	stamp := readWriteModel.NewAdsStampHeader(0, 1, []readWriteModel.AdsNotificationSample{sample})
	notification := readWriteModel.NewAdsDeviceNotificationRequest(
		readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1), 65534,
		readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1), 851,
		readWriteModel.ReturnCode_OK, 0, 0, 1, []readWriteModel.AdsStampHeader{stamp})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			connection.handleIncomingDeviceNotificationRequest(notification)
		}
	}()
	for range 100 {
		handle.Register(func(apiModel.PlcSubscriptionEvent) {})
	}
	<-done
}
