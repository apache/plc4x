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

package umas

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/umas/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// sendTransactedRequestAndWait ties the end of its request to the context the transaction manager runs the
// operation with: the shared executor's context, which lives as long as any connection uses it. It registers a
// callback on that context with context.AfterFunc for every request and never takes it off again (the stop
// function is dropped), so a connection that polls collects one registration per request for as long as the
// process talks to any device. The same pattern is in slmp/Requests.go, abeth/Requests.go, eip/Requests.go,
// bacnetip/Reader.go and Writer.go, cbus/Reader.go and Writer.go.
func TestSendTransactedRequestAndWait_leavesNothingRegisteredOnTheTransactionContext(t *testing.T) {
	t.Skip("fails until the fix lands: every request leaves a callback registered on the transaction manager's context")
	transactionContext := newCountingContext()
	executor := &contextReplacingExecutor{Executor: pool.NewFixedSizeExecutor(1, 10), ctx: transactionContext}
	executor.Start()
	t.Cleanup(executor.Stop)
	tm := transactions.NewRequestTransactionManager(1, transactions.WithCustomExecutor(executor))
	t.Cleanup(func() { _ = tm.Close() })
	codec := &failingCodec{}

	const requests = 10
	for range requests {
		_, err := sendTransactedRequestAndWait(t.Context(), zerolog.Nop(), codec, tm, "read",
			readWriteModel.NewModbusTcpADU(1, 0, readWriteModel.NewUmasPDU(readWriteModel.NewUmasPDUPlcIdentRequest(0))), func(spi.Message) bool { return false })
		require.Error(t, err)
	}

	require.EqualValues(t, requests, transactionContext.registered.Load(), "every request ran with the transaction context")
	assert.Eventually(t, func() bool { return transactionContext.active() == 0 }, 2*time.Second, 10*time.Millisecond,
		"callbacks still registered on the transaction context after every request returned: %d", transactionContext.active())
}

// countingContext is a context that never ends and counts the callbacks registered on it with
// context.AfterFunc (which uses its AfterFunc method) and the ones taken off again.
type countingContext struct {
	done       chan struct{}
	registered atomic.Int32
	stopped    atomic.Int32
}

func newCountingContext() *countingContext {
	return &countingContext{done: make(chan struct{})}
}

func (c *countingContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *countingContext) Done() <-chan struct{}       { return c.done }
func (c *countingContext) Err() error                  { return nil }
func (c *countingContext) Value(any) any               { return nil }
func (c *countingContext) active() int32               { return c.registered.Load() - c.stopped.Load() }

func (c *countingContext) AfterFunc(func()) func() bool {
	c.registered.Add(1)
	var once sync.Once
	return func() bool {
		stopped := false
		once.Do(func() {
			c.stopped.Add(1)
			stopped = true
		})
		return stopped
	}
}

// contextReplacingExecutor runs every operation with ctx instead of the context it was submitted with.
type contextReplacingExecutor struct {
	pool.Executor
	ctx context.Context
}

func (e *contextReplacingExecutor) Submit(ctx context.Context, workItemId int32, runnable pool.Runnable) pool.CompletionFuture {
	return e.Executor.Submit(ctx, workItemId, func(context.Context) { runnable(e.ctx) })
}

// failingCodec answers every request at once with an error, as a codec does for a request that
// cannot be sent.
type failingCodec struct{}

func (*failingCodec) Connect(context.Context) error                      { return nil }
func (*failingCodec) Disconnect() error                                  { return nil }
func (*failingCodec) IsRunning() bool                                    { return true }
func (*failingCodec) Send(context.Context, string, spi.Message) error    { return nil }
func (*failingCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return nil }
func (*failingCodec) Expect(context.Context, string, spi.AcceptsMessage, spi.HandleMessage, spi.HandleError) {
}
func (*failingCodec) SendRequest(_ context.Context, _ string, _ spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, handleError spi.HandleError) error {
	return handleError(errors.New("no answer"))
}
