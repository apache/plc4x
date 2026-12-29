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
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
)

// Serializing a defaultCodec (e.g. via String() when PlcConnectionCache logs a leased
// connection at Debug level) must be safe while expectations are concurrently added,
// handled, and expired under expectationsChangeMutex.
func Test_defaultCodec_SerializeWithWriteBuffer_concurrentExpectationMutation(t *testing.T) {
	instance := NewMockTransportInstance(t)
	instance.EXPECT().String().Return("mock-transport").Maybe()
	codec := buildDefaultCodec(
		NewMockDefaultCodecRequirements(t),
		instance,
		options.WithCustomLogger(zerolog.Nop()),
	).(*defaultCodec)
	msg := NewMockMessage(t)
	msg.EXPECT().SerializeWithWriteBuffer(mock.Anything, mock.Anything).Return(nil).Maybe()

	const iterations = 200
	start := make(chan struct{})
	var wg sync.WaitGroup

	wg.Go(func() {
		<-start
		for i := range iterations {
			codec.Expect(
				t.Context(),
				"concurrent-expectation",
				func(spi.Message) bool { return i%2 == 0 },
				func(spi.Message) error { return nil },
				func(error) error { return nil },
			)
			if i%2 == 0 {
				codec.HandleMessages(msg)
			} else {
				codec.TimeoutExpectations(time.Now().Add(2 * time.Minute))
			}
		}
	})

	wg.Go(func() {
		<-start
		for range iterations {
			s := codec.String()
			assert.Contains(t, s, "defaultCodec")
		}
	})

	close(start)
	wg.Wait()
	codec.wg.Wait()
}

// Serializing a defaultCodec must also remain race-free while Connect/Disconnect
// cycles replace its internal run context under stateChange.
func Test_defaultCodec_SerializeWithWriteBuffer_concurrentReconnect(t *testing.T) {
	requirements := NewMockDefaultCodecRequirements(t)
	requirements.EXPECT().Receive(mock.Anything).Return(nil, nil).Maybe()
	instance := NewMockTransportInstance(t)
	instance.EXPECT().IsConnected().Return(true)
	instance.EXPECT().Close().Return(nil)
	instance.EXPECT().ClassifyError(mock.Anything).Return(transports.TransportErrorTransient).Maybe()
	instance.EXPECT().String().Return("mock-transport").Maybe()

	codec := buildDefaultCodec(
		requirements,
		instance,
		options.WithCustomLogger(zerolog.Nop()),
	).(*defaultCodec)
	t.Cleanup(func() {
		if codec.IsRunning() {
			_ = codec.Disconnect()
		}
	})

	const iterations = 20
	start := make(chan struct{})
	done := make(chan struct{})
	var wg sync.WaitGroup

	wg.Go(func() {
		defer close(done)
		<-start
		for range iterations {
			require.NoError(t, codec.Connect(t.Context()))
			require.NoError(t, codec.Disconnect())
		}
	})

	wg.Go(func() {
		<-start
		for {
			select {
			case <-done:
				return
			default:
				s := codec.String()
				assert.Contains(t, s, "defaultCodec")
			}
		}
	})

	close(start)
	wg.Wait()
}

// A late Expect racing Disconnect must not race on m.expectations.
func Test_defaultCodec_Disconnect_concurrentExpect(t *testing.T) {
	requirements := NewMockDefaultCodecRequirements(t)
	requirements.EXPECT().Receive(mock.Anything).Return(nil, nil).Maybe()
	instance := NewMockTransportInstance(t)
	instance.EXPECT().IsConnected().Return(true)
	instance.EXPECT().Close().Return(nil)
	instance.EXPECT().ClassifyError(mock.Anything).Return(transports.TransportErrorTransient).Maybe()

	codec := buildDefaultCodec(
		requirements,
		instance,
		options.WithCustomLogger(zerolog.Nop()),
	).(*defaultCodec)
	t.Cleanup(func() {
		if codec.IsRunning() {
			_ = codec.Disconnect()
		}
	})

	const iterations = 20
	for range iterations {
		require.NoError(t, codec.Connect(t.Context()))
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			codec.Expect(
				t.Context(),
				"late-expect",
				func(spi.Message) bool { return false },
				func(spi.Message) error { return nil },
				func(error) error { return nil },
			)
		})
		wg.Go(func() {
			<-start
			_ = codec.Disconnect()
		})
		close(start)
		wg.Wait()
	}
}
