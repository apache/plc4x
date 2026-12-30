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

package slmp

import (
	"context"
	"encoding/hex"
	"io"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/slmp/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// A 3E response carries no correlation id, so a response that arrives while no request waits (the late answer to
// a request that timed out) has to be read and dropped while the connection is idle; startStrayMessageDrain is
// there for that. But the codec's receive worker does not read the socket while no expectation is registered
// (DefaultCodec.ReceiveWork sleeps until one is), so the late frame stays in the socket buffer and the next request
// takes it as its answer: the read reports OK with the value of an earlier request.
func TestSendTransactedRequestAndWait_aResponseThatArrivedWhileIdleIsNotTheNextAnswer(t *testing.T) {
	t.Skip("fails until the fix lands: a frame that arrives while no request waits is read only once the next request waits, and answers it")
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	logger := options.WithCustomLogger(zerolog.Nop())
	transport := tcp.NewTcpTransportInstance(listener.Addr().(*net.TCPAddr), 0, tcp.NewTransport(), logger)
	require.NoError(t, transport.Connect(t.Context()))
	t.Cleanup(func() { _ = transport.Close() })
	peer, err := listener.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	codec := NewMessageCodec(transport, logger)
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() { _ = codec.Disconnect() })
	// What the connection does after connecting: drop frames no request waits for.
	go func() {
		for range codec.GetDefaultIncomingMessageChannel() {
		}
	}()

	stale, _ := hex.DecodeString("d00000ffff030006000000" + "11111111")
	fresh, _ := hex.DecodeString("d00000ffff030006000000" + "22222222")
	request, _ := hex.DecodeString("500000ffff03000c000000010400005e0100a80200")

	// The late answer to an earlier request, while nothing waits.
	_, err = peer.Write(stale)
	require.NoError(t, err)
	time.Sleep(500 * time.Millisecond)

	// The device answers the next read with its own response.
	go func() {
		buffer := make([]byte, len(request))
		if _, err := io.ReadFull(peer, buffer); err == nil {
			_, _ = peer.Write(fresh)
		}
	}()

	tm := transactions.NewRequestTransactionManager(1)
	t.Cleanup(func() { _ = tm.Close() })
	readRequest := readWriteModel.NewSlmpRequestFrame3E(0x0000, commandBatchRead, subCommandWordUnits,
		readWriteModel.NewSlmpReadRequest(350, readWriteModel.SlmpDeviceCode_D, 2))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	response, err := sendTransactedRequestAndWait(ctx, zerolog.Nop(), codec, tm, "read", readRequest)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x22, 0x22, 0x22, 0x22}, response.GetResponseData(), "the read was answered with the frame that arrived before it was sent")
}
