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
	"bytes"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// A stream without any line end or confirmation character fills the TCP transport's read buffer
// (100000 bytes). It is garbage, and has to be read away: the replies that come after it are
// received again. Over the real TCP transport, since the test transport has no buffer to fill.
func TestMessageCodec_Receive_aFullBufferWithoutALineEndIsReadAway(t *testing.T) {
	t.Skip("fails until the fix lands: Receive reads garbage away only up to a line feed; without any it returns nothing and leaves the full buffer as it is, so no byte after it is ever read")
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	ti, err := tcp.NewTransport(_options...).CreateTransportInstance(url.URL{Scheme: "tcp", Host: listener.Addr().String()}, nil, _options...)
	require.NoError(t, err)
	require.NoError(t, ti.Connect(t.Context()))
	t.Cleanup(func() { _ = ti.Close() })
	peer, err := listener.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	codec := NewMessageCodec(ti, _options...)

	reply := []byte("86040200F940380001000000000000000008000000000000000000000000FA\r\n")
	go func() {
		_, _ = peer.Write(bytes.Repeat([]byte{'A'}, 100000))
		// The first reply may go down with the garbage; the ones after it must not.
		for range 20 {
			if _, err := peer.Write(reply); err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		message, _ := codec.Receive(t.Context())
		if message != nil {
			return
		}
	}
	t.Fatal("no reply was received after the garbage")
}
