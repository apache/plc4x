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

package cbus

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// A complete reply and, behind it in the same read, the '!' the interface sends for the next request it could
// not take. Receive (MessageCodec.go, "We need to ensure that there is no ! till the first /r") counts every '!'
// in the buffer, not only the ones before the end of the first frame (the branch for '\r' has no break), so it
// hands out a server error before the reply: the request waiting for the reply takes the error as its answer.
// The '!' is then reported a second time once it is the first byte in the buffer.
func TestMessageCodec_Receive_anErrorMarkerBehindAFrameIsReportedOnceAfterIt(t *testing.T) {
	t.Skip("fails until the fix lands: Receive in internal/cbus/MessageCodec.go counts the error markers behind the first frame too, so it reports a server error before the frame and the same marker again after it")
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	ti, err := test.NewTransport(_options...).CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	require.NoError(t, ti.Connect(t.Context()))
	ti.(*test.TransportInstance).FillReadBuffer([]byte("86040200F940380001000000000000000008000000000000000000000000FA\r\n!"))
	codec := NewMessageCodec(ti, _options...)

	var received []spi.Message
	for i := 0; i < 50 && len(received) < 3; i++ {
		message, err := codec.Receive(t.Context())
		if err == nil && message != nil {
			received = append(received, message)
		}
		if num, _ := ti.GetNumBytesAvailableInBuffer(); num == 0 && len(received) >= 2 {
			break
		}
	}

	require.NotEmpty(t, received)
	first, ok := received[0].(readWriteModel.CBusMessageToClient)
	require.True(t, ok, "first message %T", received[0])
	_, isServerError := first.GetReply().(readWriteModel.ServerErrorReply)
	assert.False(t, isServerError, "the error marker behind the reply was handed out before the reply")
	serverErrors := 0
	for _, message := range received {
		if toClient, ok := message.(readWriteModel.CBusMessageToClient); ok {
			if _, ok := toClient.GetReply().(readWriteModel.ServerErrorReply); ok {
				serverErrors++
			}
		}
	}
	assert.Equal(t, 1, serverErrors, "one '!' in the stream, messages handed out: %v", received)
}
