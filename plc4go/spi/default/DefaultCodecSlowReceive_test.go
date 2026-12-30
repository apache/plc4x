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

package _default

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// A Receive can take longer than the codec's receive timeout: a transport read that keeps getting a
// byte now and then before its poll deadline (a frame trickling in, one byte at a time) never times
// out on its own. The receive worker then stops waiting for it and goes round its loop, which
// starts another Receive while the first one still reads the transport. Two Receives at once read
// the same buffered reader side by side (a data race on the reader and its bytes split between
// them), and every further receive timeout adds one more goroutine that never ends while the slow
// read goes on.
//
// The test runs a Receive that outlasts several receive timeouts and counts the Receives running at
// the same time: one, until the slow one has returned.
func Test_defaultCodec_ReceiveWork_slowReceive_startsNoSecondReceive(t *testing.T) {
	t.Skip("fails until the fix lands: the receive worker starts a second Receive next to one that outlasts the receive timeout")
	synctest.Test(t, func(t *testing.T) {
		const receiveTimeout = time.Second
		var reading, maxReading, receives atomic.Int32
		requirements := NewMockDefaultCodecRequirements(t)
		requirements.EXPECT().Receive(mock.Anything).RunAndReturn(func(ctx context.Context) (spi.Message, error) {
			receives.Add(1)
			n := reading.Add(1)
			defer reading.Add(-1)
			for {
				if seen := maxReading.Load(); n <= seen || maxReading.CompareAndSwap(seen, n) {
					break
				}
			}
			// Still reading after five receive timeouts, as a trickling frame would be.
			select {
			case <-time.After(5 * receiveTimeout):
			case <-ctx.Done():
			}
			return nil, nil
		}).Maybe()
		instance := NewMockTransportInstance(t)
		instance.EXPECT().IsConnected().Return(true).Maybe()
		instance.EXPECT().Close().Return(nil).Maybe()

		codec := buildDefaultCodec(requirements, instance,
			options.WithCustomLogger(zerolog.New(io.Discard)),
			options.WithReceiveTimeout(receiveTimeout),
			// Receive also without expectations.
			WithCustomMessageHandler(func(context.Context, DefaultCodecRequirements, spi.Message) bool { return true }),
		).(*defaultCodec)

		require.NoError(t, codec.Connect(t.Context()))
		// Fake time in the bubble: three receive timeouts pass while the first Receive still reads.
		time.Sleep(3*receiveTimeout + receiveTimeout/2)
		synctest.Wait()
		readingDuringSlowReceive := reading.Load()

		require.NoError(t, codec.Disconnect())
		assert.EqualValues(t, 1, readingDuringSlowReceive, "Receives reading the transport while the first one is still slow")
		assert.EqualValues(t, 1, maxReading.Load(), "most Receives reading the transport at once")
		assert.EqualValues(t, 1, receives.Load(), "Receives started while the first one was still running")
	})
}
