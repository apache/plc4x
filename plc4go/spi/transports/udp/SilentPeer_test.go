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

package udp

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
)

// The codec's receive worker calls Receive with a context that has no deadline, and the modbus
// codecs start Receive with FillBuffer. On a connection that has not received anything yet the
// UDP transport arms no read deadline for that fill, so against a peer that never answers it reads
// for good: the receive worker's timeout gives up on it and starts the next Receive next to it, on
// the same reader. The TCP transport bounds such a read by its poll timeout (one second) and
// returns a retryable timeout instead; the UDP one has to return in a bounded time as well.
func TestTransportInstance_FillBufferWithoutDeadlineReturnsOnASilentPeer(t *testing.T) {
	t.Skip("fails until the fix lands: a fill without a context deadline reads a silent UDP peer forever")
	silentPeer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = silentPeer.Close() })

	transportInstance := NewTransportInstance(nil, silentPeer.LocalAddr().(*net.UDPAddr), false, nil,
		options.WithCustomLogger(zerolog.Nop()))
	require.NoError(t, transportInstance.Connect(t.Context()))
	t.Cleanup(func() { _ = transportInstance.Close() })

	filled := make(chan error, 1)
	go func() {
		filled <- transportInstance.FillBuffer(context.Background(), func(uint, byte, transports.ExtendedReader) bool {
			return true
		})
	}()
	select {
	case err := <-filled:
		require.Error(t, err, "nothing arrived, so the fill cannot have succeeded")
	case <-time.After(5 * time.Second):
		t.Fatal("the fill did not return while the peer stayed silent")
	}
}
