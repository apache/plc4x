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
	"io"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// An expectation accepts a message, its handler takes the message and fails (in the drivers: the handler hands
// the message to the waiting caller over a channel of capacity 1 and returns the error of EndRequest, which fails
// once the transaction manager has closed). HandleMessages runs the error handler and keeps the expectation:
// the next message it accepts is handed to the handler again (a blocking send in the drivers, under
// expectationsChangeMutex: the receive worker and Disconnect hang), and the expectation's timeout runs the error
// handler a second time.
func Test_defaultCodec_HandleMessages_anExpectationWhoseHandlerFailedIsDone(t *testing.T) {
	t.Skip("fails until the fix lands: an expectation stays registered after its message handler failed")
	codec := buildDefaultCodec(NewMockDefaultCodecRequirements(t), NewMockTransportInstance(t),
		options.WithCustomLogger(zerolog.New(io.Discard))).(*defaultCodec)
	var handled, errored atomic.Int32
	codec.Expect(t.Context(), "request",
		func(spi.Message) bool { return true },
		func(spi.Message) error {
			handled.Add(1)
			return errors.New("ending the transaction failed")
		},
		func(error) error {
			errored.Add(1)
			return nil
		})
	message := NewMockMessage(t)

	codec.HandleMessages(message)
	codec.HandleMessages(message)
	codec.wg.Wait()

	assert.EqualValues(t, 1, handled.Load(), "messages handed to the expectation")
	assert.EqualValues(t, 1, errored.Load(), "error handler calls")
	codec.expectationsChangeMutex.Lock()
	assert.Empty(t, codec.expectations)
	codec.expectationsChangeMutex.Unlock()
}
