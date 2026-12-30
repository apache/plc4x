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
	"bytes"
	"context"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// renderCountingMessage counts every way a logger can render a message.
type renderCountingMessage struct {
	renders *atomic.Int32
}

func (m renderCountingMessage) String() string {
	m.renders.Add(1)
	return "renderCountingMessage"
}

func (m renderCountingMessage) MarshalJSON() ([]byte, error) {
	m.renders.Add(1)
	return []byte(`"renderCountingMessage"`), nil
}

func (m renderCountingMessage) Serialize() ([]byte, error) {
	m.renders.Add(1)
	return nil, nil
}

func (m renderCountingMessage) SerializeWithWriteBuffer(context.Context, utils.WriteBuffer) error {
	m.renders.Add(1)
	return nil
}

func (renderCountingMessage) GetLengthInBytes(context.Context) uint64 { return 0 }

func (renderCountingMessage) GetLengthInBits(context.Context) uint64 { return 0 }

// Matching a message to the expectations does not render it for the trace log: that happened
// before the matching expectation got the message, so on the clock of the request waiting for
// it, and once per expectation checked. Rendering the ADS data-type table took longer than the
// ADS request timeout with the testing logger under the race detector.
func Test_defaultCodec_HandleMessages_doesNotRenderTheMessageForTheLog(t *testing.T) {
	var logOutput bytes.Buffer
	codec := buildDefaultCodec(
		NewMockDefaultCodecRequirements(t),
		NewMockTransportInstance(t),
		options.WithCustomLogger(zerolog.New(&logOutput).Level(zerolog.TraceLevel)),
	).(*defaultCodec)
	var handled atomic.Int32
	codec.Expect(t.Context(), "other", func(spi.Message) bool { return false },
		func(spi.Message) error { return nil }, func(error) error { return nil })
	codec.Expect(t.Context(), "matching", func(spi.Message) bool { return true },
		func(spi.Message) error { handled.Add(1); return nil }, func(error) error { return nil })
	var renders atomic.Int32

	assert.True(t, codec.HandleMessages(renderCountingMessage{renders: &renders}))

	assert.Equal(t, int32(1), handled.Load())
	assert.Equal(t, int32(0), renders.Load(), "the message was rendered for the log")
	// The log still says which message type each expectation was checked against.
	assert.Contains(t, logOutput.String(), `"handleMessage":"_default.renderCountingMessage"`)
	codec.wg.Wait()
}
