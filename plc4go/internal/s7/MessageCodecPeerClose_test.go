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
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// The PLC closes the connection (or resets it) while a request waits for its response, with
// nothing buffered or after the first bytes of a frame. The codec has to see that the connection is
// gone: stop, fail the requests waiting on it, and let the connection report itself as no longer
// connected. It took the end of the stream for "not enough data yet" instead and kept polling the
// closed socket every 10 ms, the codec running and the connection connected, while the waiting
// request ran into its full timeout.
func TestMessageCodec_peerClosingTheConnectionFailsTheWaitingRequest(t *testing.T) {
	t.Skip("fails until the fix lands: the end of the stream from the plc is taken for not enough data yet")
	tests := []struct {
		name      string
		lastBytes []byte
	}{
		{name: "between frames"},
		{name: "after a tpkt header", lastBytes: []byte{0x03, 0x00, 0x00, 0x1b}},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			require.NoError(t, err)
			t.Cleanup(func() { _ = listener.Close() })
			logger := options.WithCustomLogger(zerolog.Nop())
			transport := tcp.NewTcpTransportInstance(listener.Addr().(*net.TCPAddr), 0, tcp.NewTransport(), logger)
			require.NoError(t, transport.Connect(t.Context()))
			t.Cleanup(func() { _ = transport.Close() })
			peer, err := listener.Accept()
			require.NoError(t, err)
			codec := NewMessageCodec(transport, logger)
			require.NoError(t, codec.Connect(t.Context()))
			t.Cleanup(func() { _ = codec.Disconnect() })

			failed := make(chan error, 1)
			codec.Expect(t.Context(), "a request waiting for its response",
				func(spi.Message) bool { return false },
				func(spi.Message) error { return nil },
				func(err error) error {
					failed <- err
					return nil
				})

			if len(testCase.lastBytes) > 0 {
				_, err = peer.Write(testCase.lastBytes)
				require.NoError(t, err)
			}
			require.NoError(t, peer.Close())

			select {
			case err := <-failed:
				assert.Error(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("the waiting request was not failed after the plc closed the connection")
			}
			assert.False(t, codec.IsRunning(), "the codec still runs on a connection the plc closed")
		})
	}
}
