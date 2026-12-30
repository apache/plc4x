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

package firmata

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// A sysex start (0xF0) followed by more bytes than the transport's buffer holds (100000 on TCP, 4096 on serial)
// and no terminator. firmataFrameSize answers "not enough data" as long as no 0xF7 is buffered, FillBuffer stops
// with a full buffer, and Receive returns nil, nil without consuming anything: the buffer stays full for good and
// nothing the board sends afterwards is ever read. Every fill also rescans the whole buffer once per byte.
// Correct: a sysex that cannot fit the buffer is dropped (or read away) and the stream resynchronizes.
func TestMessageCodec_Receive_anUnterminatedSysexLargerThanTheBufferIsDropped(t *testing.T) {
	t.Skip("fails until the fix lands: an unterminated sysex that fills the buffer wedges receiving for good")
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

	garbage := append([]byte{0xF0}, bytes.Repeat([]byte{0x01}, 100_000)...)
	// protocol version 2.5, a complete message after the garbage
	go func() { _, _ = peer.Write(append(garbage, 0xF9, 0x02, 0x05)) }()

	var message spi.Message
	for deadline := time.Now().Add(20 * time.Second); message == nil && time.Now().Before(deadline); {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		message, _ = codec.Receive(ctx)
		cancel()
	}
	require.NotNil(t, message, "nothing was received after the unterminated sysex")
}
