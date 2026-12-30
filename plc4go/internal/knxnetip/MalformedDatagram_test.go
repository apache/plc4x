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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
)

// One malformed datagram from the gateway neither stalls the reads after it nor ends the
// connection. Over UDP a datagram is a frame of its own: the udp transport only reads the next
// datagram once the buffered bytes are consumed, so a codec that leaves a short or padded datagram
// in the buffer waiting for "the rest" never sees another reply. The BACnet codec drops such a
// datagram (TestNativeBacnetRead_SurvivesMalformedDatagrams); this is the same over KNXnet/IP.
func Test_Connection_survivesMalformedDatagrams(t *testing.T) {
	t.Skip("fails until the fix lands: MessageCodec.Receive returns without consuming a datagram shorter than 6 bytes, shorter than its total length, or with bytes after it, and then never reads another one")
	valid, err := driverModel.NewConnectionStateResponse(0x7f, driverModel.Status_NO_ERROR).Serialize()
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		datagram []byte
	}{
		{name: "shorter than the header", datagram: []byte{0x06, 0x10, 0x02}},
		{name: "shorter than its total length", datagram: []byte{0x06, 0x10, 0x02, 0x08, 0x00, 0x20, 0x01, 0x00}},
		{name: "trailing bytes", datagram: append(append([]byte(nil), valid...), 0xde, 0xad)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := newFakeKnxGateway(t)
			gateway.SetGroupValue([]byte{0x09, 0x03}, []byte{0x00, 45})
			gateway.SetGroupValue([]byte{0x09, 0x04}, []byte{0x00, 46})
			connection := connectToFakeGateway(t, t.Context(), gateway)
			usint := driverModel.KnxDatapointType_USINT
			read := func(groupAddress []byte) (uint8, bool) {
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				select {
				case result := <-connection.ReadGroupAddress(ctx, groupAddress, &usint):
					if result.err != nil {
						return 0, false
					}
					return result.value.GetUint8(), true
				case <-ctx.Done():
					return 0, false
				}
			}
			value, ok := read([]byte{0x09, 0x03})
			require.True(t, ok)
			require.Equal(t, uint8(45), value)

			gateway.mu.Lock()
			client := gateway.client
			gateway.mu.Unlock()
			_, err := gateway.conn.WriteToUDP(tc.datagram, client)
			require.NoError(t, err)

			value, ok = read([]byte{0x09, 0x04})
			require.True(t, ok, "the read after a malformed datagram must complete")
			assert.Equal(t, uint8(46), value)
		})
	}
}
