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
	"encoding/hex"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// Device notifications recorded from real devices, AMS/TCP header included, with the AMS net ids
// replaced by 192.0.2.1.1.1 (the device) and 192.0.2.2.1.1 (the client). Each carries one stamp with
// the samples listed next to it.
const (
	// TwinCAT 2.11, CX9020: handle 11 an INT (54 00 = 84), handle 12 a REAL (00 08 8f 45 = 4577).
	twinCat2Notification = "00004a000000c000020201012003c000020101012103080004002a000000000000000000" +
		"00002600000001000000602862dcf30ec601020000000b0000000200000054000c00000004000000" +
		"00088f45"
	// TwinCAT 3.1.4026: handle 8 an INT (b8 05 = 1464).
	twinCat3Notification = "00003e000000c00002020101feffc000020101015303080004001e000000000000000000" +
		"00001a000000010000004037525ad086dd01010000000800000002000000b805"
)

// ADS is little endian. The values a device sends in a notification have to be decoded that way,
// as every read response already is; a buffer left at its default order reads 84 as 21504.
func TestHandleIncomingDeviceNotification_decodesLittleEndian(t *testing.T) {
	for _, test := range []struct {
		name         string
		notification string
		samples      map[uint32]string // notification handle -> data type
		check        func(t *testing.T, handle uint32, value apiValues.PlcValue)
	}{
		{
			name:         "TwinCAT 2",
			notification: twinCat2Notification,
			samples:      map[uint32]string{11: "INT", 12: "REAL"},
			check: func(t *testing.T, handle uint32, value apiValues.PlcValue) {
				switch handle {
				case 11:
					assert.Equal(t, int16(84), value.GetInt16())
				case 12:
					assert.Equal(t, float32(4577), value.GetFloat32())
				}
			},
		},
		{
			name:         "TwinCAT 3",
			notification: twinCat3Notification,
			samples:      map[uint32]string{8: "INT"},
			check: func(t *testing.T, handle uint32, value apiValues.PlcValue) {
				assert.Equal(t, int16(1464), value.GetInt16())
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			frame, err := hex.DecodeString(test.notification)
			require.NoError(t, err)
			packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), frame)
			require.NoError(t, err)
			request, ok := packet.GetUserdata().(readWriteModel.AdsDeviceNotificationRequest)
			require.True(t, ok, "the recorded frame is a device notification")

			connection := &Connection{
				subscriptions: map[uint32]apiModel.PlcSubscriptionHandle{},
				log:           zerolog.Nop(),
			}
			received := map[uint32]apiValues.PlcValue{}
			for handle, dataType := range test.samples {
				tagName := dataType
				subscriptionHandle := model.NewAdsSubscriptionHandle(connection, tagName, model.DirectPlcTag{
					DataType: SynthesizePrimitiveType(dataType),
				})
				subscriptionHandle.Register(func(event apiModel.PlcSubscriptionEvent) {
					received[handle] = event.GetValue(tagName)
				})
				connection.subscriptions[handle] = subscriptionHandle
			}

			connection.handleIncomingDeviceNotificationRequest(request)

			require.Len(t, received, len(test.samples), "every sample reaches its subscriber")
			for handle, value := range received {
				test.check(t, handle, value)
			}
		})
	}
}
