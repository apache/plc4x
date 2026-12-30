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

package s7

import (
	"io"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// The codec hands pushed user data (cyclic data, alarm indications) on through a channel that its
// Disconnect closes, once for the life of the codec. The codec connects again after a disconnect
// (the default codec starts a new run), but the channel stayed closed: the first push of the new run
// was sent on the closed channel, which panicked in the receive worker (recovered, logged, the
// worker started again) and lost the push, and so did every one after it. The same closed channel
// is reached when two Disconnects run at once: the second returns at once and closes the channel
// while the first still waits for the receive worker, which may be handing a push on.
func TestMessageCodec_deliversPushesAfterAReconnect(t *testing.T) {
	t.Skip("fails until the fix lands: the push channel closed by Disconnect stays closed when the codec connects again")
	var panics atomic.Int32
	logger := zerolog.New(io.Discard).Hook(zerolog.HookFunc(func(_ *zerolog.Event, _ zerolog.Level, message string) {
		if message == "panic-ed" || message == "panic-ed while receiving" {
			panics.Add(1)
		}
	}))
	_options := []options.WithOption{options.WithCustomLogger(logger)}
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance := transportInstance.(*test.TransportInstance)
	codec := NewMessageCodec(testTransportInstance, _options...)

	require.NoError(t, codec.Connect(t.Context()))
	require.NoError(t, codec.Disconnect())
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() { _ = codec.Disconnect() })

	push, err := newClass0DataTPKT(readWriteModel.NewS7MessageUserData(
		0,
		readWriteModel.NewS7ParameterUserData([]readWriteModel.S7ParameterUserDataItem{
			readWriteModel.NewS7ParameterUserDataItemCPUFunctions(
				0x12, 0x00, 0x02, 0x01, 3,
				new(uint8(0)), new(uint8(1)), nil,
			),
		}),
		readWriteModel.NewS7PayloadUserData([]readWriteModel.S7PayloadUserDataItem{
			readWriteModel.NewS7PayloadUserDataItemCyclicServicesPush(
				readWriteModel.DataTransportErrorCode_OK, readWriteModel.DataTransportSize_OCTET_STRING, 6,
				1,
				[]readWriteModel.AssociatedValueType{
					readWriteModel.NewAssociatedValueType(readWriteModel.DataTransportErrorCode_OK, readWriteModel.DataTransportSize_BYTE_WORD_DWORD, 2, []uint8{0x00, 0x04}),
				},
			),
		}),
	)).Serialize()
	require.NoError(t, err)
	testTransportInstance.FillReadBuffer(push)

	select {
	case pushed, open := <-codec.GetUnsolicitedUserData():
		require.True(t, open, "the push channel is closed on a connected codec")
		assert.NotNil(t, pushed)
	case <-time.After(5 * time.Second):
		t.Fatal("the push did not arrive after the reconnect")
	}
	assert.Zero(t, panics.Load(), "panics in the codec while it handed a push on")
}
