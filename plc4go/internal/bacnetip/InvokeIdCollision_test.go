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

package bacnetip

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	model "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A device numbers the confirmed requests it sends - a ConfirmedCOVNotification - from its own
// invoke ids, which have nothing to do with ours. One that happens to carry the invoke id of a
// read we are waiting for is a request of the device's, not the answer to the read: the read still
// gets its ComplexAck.
func TestNativeBacnetRead_aConfirmedRequestOfTheDeviceWithTheSameInvokeIdIsNotTheAnswer(t *testing.T) {
	t.Skip("fails until the fix lands: the read's matcher takes any APDU with its invoke id, an APDUConfirmedRequest of the device included")
	log := testutils.ProduceTestingLogger(t)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	require.NoError(t, err)
	device := &fakeBacnetDevice{conn: conn, log: log, ctx: t.Context()}
	device.wg.Go(func() {
		buf := make([]byte, 4096)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			invokeId, ok := device.extractInvokeId(append([]byte(nil), buf[:n]...))
			if !ok {
				continue
			}
			device.mu.Lock()
			device.lastSrc = src
			device.mu.Unlock()
			// First a notification of the device's own, numbered with the same invoke id...
			uncf := buildCOVNotification(17, 99, model.BACnetObjectType_ANALOG_VALUE, 5, 42.0)
			notification := model.NewBACnetConfirmedServiceRequestConfirmedCOVNotification(0,
				uncf.GetSubscriberProcessIdentifier(), uncf.GetInitiatingDeviceIdentifier(),
				uncf.GetMonitoredObjectIdentifier(), uncf.GetLifetimeInSeconds(), uncf.GetListOfValues())
			request := model.NewAPDUConfirmedRequest(false, false, false, model.MaxSegmentsAccepted_UNSPECIFIED,
				model.MaxApduLengthAccepted_NUM_OCTETS_1476, invokeId, nil, nil, notification, nil, nil)
			for _, reply := range []model.BVLC{wrapAPDU(request, true, nil), device.buildReadPropertyAck(invokeId)} {
				// ...then the answer to the read.
				theBytes, err := reply.Serialize()
				if err != nil {
					continue
				}
				_, _ = conn.WriteToUDP(theBytes, src)
			}
		}
	})
	t.Cleanup(device.stop)
	connection := connectFakeDevice(t, log, device, map[string][]string{"ApduTimeoutMs": {"1000"}})
	t.Cleanup(func() { _ = connection.Close() })

	code, value, ok := readPresentValue(t, connection)

	require.True(t, ok, "the read must complete")
	assert.Equal(t, apiModel.PlcResponseCode_OK, code)
	assert.Equal(t, float32(23.5), value)
}
