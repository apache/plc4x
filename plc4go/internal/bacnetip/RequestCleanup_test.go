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

package bacnetip

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// Every read runs with the context of the transaction manager's executor, which lives as long as the
// connection. The read ties the end of its request to that context with context.AfterFunc and drops the stop
// function (Reader.go, readOperation), so each read leaves a callback registered there for the life of the
// connection. The write operations (Writer.go, writeOperation and segmentedWriteOperation) do the same.
func TestRead_leavesNothingRegisteredOnTheTransactionContext(t *testing.T) {
	t.Skip("fails until the fix lands: every read and write in internal/bacnetip (Reader.go readOperation, Writer.go writeOperation and segmentedWriteOperation) leaves a context.AfterFunc callback registered on the transaction manager's context")
	transactionContext := newCountingContext()
	executor := &contextReplacingExecutor{Executor: pool.NewFixedSizeExecutor(1, 10), ctx: transactionContext}
	executor.Start()
	t.Cleanup(executor.Stop)
	tm := transactions.NewRequestTransactionManager(1, transactions.WithCustomExecutor(executor))
	t.Cleanup(func() { _ = tm.Close() })
	reader := NewReader(&InvokeIdGenerator{}, &answerWithErrorCodec{}, tm, NewDriverContext(createDefaultConfiguration()), nil)

	objType := readWriteModel.BACnetObjectType_ANALOG_INPUT
	propId := readWriteModel.BACnetPropertyIdentifier_PRESENT_VALUE
	tag := plcTag{
		ObjectId:   objectId{ObjectIdType: &objType, ObjectIdInstance: 1},
		Properties: []property{{PropertyIdentifier: &propId}},
	}
	const reads = 10
	for range reads {
		request := spiModel.NewDefaultPlcReadRequest(map[string]apiModel.PlcTag{"tag": tag}, []string{"tag"}, reader, nil)
		select {
		case result := <-reader.Read(t.Context(), request):
			require.Error(t, result.GetErr())
		case <-time.After(5 * time.Second):
			t.Fatal("the read did not end")
		}
	}

	require.GreaterOrEqual(t, transactionContext.registered.Load(), int32(reads), "every read ran with the transaction context")
	assert.Eventually(t, func() bool { return transactionContext.active() == 0 }, 2*time.Second, 10*time.Millisecond,
		"callbacks still registered on the transaction context after every read ended: %d", transactionContext.active())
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

// answerWithErrorCodec answers every request at once with an error, as a codec does for a request that
// cannot be sent.
type answerWithErrorCodec struct{}

func (*answerWithErrorCodec) Connect(context.Context) error                      { return nil }
func (*answerWithErrorCodec) Disconnect() error                                  { return nil }
func (*answerWithErrorCodec) IsRunning() bool                                    { return true }
func (*answerWithErrorCodec) Send(context.Context, string, spi.Message) error    { return nil }
func (*answerWithErrorCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return nil }
func (*answerWithErrorCodec) Expect(context.Context, string, spi.AcceptsMessage, spi.HandleMessage, spi.HandleError) {
}
func (*answerWithErrorCodec) SendRequest(_ context.Context, _ string, _ spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, handleError spi.HandleError) error {
	return handleError(errors.New("no answer"))
}
