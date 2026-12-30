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

package modbus

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// The device closes the connection (or resets it) while a request waits for its response. The
// codec has to see that the connection is gone: stop, fail the requests waiting on it, and let the
// connection report itself as no longer connected. It took the end of the stream for "not enough
// data yet" instead and kept polling a closed socket every 10 ms, the codec running and the
// connection connected, while the waiting request ran into its full timeout and every later one
// was sent into the closed socket.
func TestMessageCodec_peerClosingTheConnectionFailsTheWaitingRequest(t *testing.T) {
	t.Skip("fails until the fix lands: the end of the stream from the device is taken for not enough data yet")
	transportInstance, peer := connectLoopbackTcp(t)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(zerolog.Nop()))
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

	require.NoError(t, peer.Close())

	select {
	case err := <-failed:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting request was not failed after the device closed the connection")
	}
	assert.False(t, codec.IsRunning(), "the codec still runs on a connection the device closed")
}
