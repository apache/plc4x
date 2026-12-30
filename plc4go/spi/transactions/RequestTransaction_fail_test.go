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

package transactions

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// startsBeforeSubmitReturnsExecutor runs each operation on its own goroutine and returns from Submit only once
// the operation is done, or after a while if the operation is still waiting then. A worker of a real executor
// can start an operation just as early: before Submit returned the operation's future to the manager.
type startsBeforeSubmitReturnsExecutor struct {
	ran      chan struct{}
	panicked atomic.Value
}

func (e *startsBeforeSubmitReturnsExecutor) Submit(ctx context.Context, _ int32, runnable pool.Runnable) pool.CompletionFuture {
	completionFuture := newSettableFuture()
	done := make(chan struct{})
	go func() {
		defer func() {
			e.ran <- struct{}{}
		}()
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				e.panicked.Store(fmt.Sprint(r))
			}
		}()
		runnable(ctx)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
	}
	return completionFuture
}

func (*startsBeforeSubmitReturnsExecutor) Start()          {}
func (*startsBeforeSubmitReturnsExecutor) Stop()           {}
func (*startsBeforeSubmitReturnsExecutor) Close() error    { return nil }
func (*startsBeforeSubmitReturnsExecutor) IsRunning() bool { return true }

// settableFuture is settled by Cancel, as the executor's future is.
type settableFuture struct {
	once    sync.Once
	settled chan struct{}
	err     error
}

func newSettableFuture() *settableFuture {
	return &settableFuture{settled: make(chan struct{})}
}

func (f *settableFuture) AwaitCompletion(ctx context.Context) error {
	select {
	case <-f.settled:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *settableFuture) Cancel(_ bool, err error) {
	f.once.Do(func() {
		f.err = err
		close(f.settled)
	})
}

// A transaction that queued behind another one is started when that one ends, by the manager on the goroutine
// that ended it. Its operation can fail it right away - a read on a connection that closed while it waited for
// its turn - before the manager stored the transaction's completion future. Failing it then has to settle that
// future and give the slot back, as it does later on.
func Test_requestTransaction_FailRequest_beforeTheManagerStoredTheFuture(t *testing.T) {
	executor := &startsBeforeSubmitReturnsExecutor{ran: make(chan struct{}, 2)}
	rtm := NewRequestTransactionManager(1, WithCustomExecutor(executor), options.WithCustomLogger(produceTestingLogger(t)))
	defer func() {
		assert.NoError(t, rtm.Close())
	}()
	failure := errors.New("the connection is closed")

	inFlight := rtm.StartTransaction("in flight")
	inFlight.Submit("in flight", func(context.Context, RequestTransaction) {})
	select {
	case <-executor.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the first transaction never ran")
	}
	queued := rtm.StartTransaction("fails at once")
	queued.Submit("fails at once", func(_ context.Context, transaction RequestTransaction) {
		assert.NoError(t, transaction.FailRequest(failure))
	})

	require.NoError(t, inFlight.EndRequest())
	select {
	case <-executor.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the queued transaction never ran")
	}
	require.Nil(t, executor.panicked.Load(), "failing the transaction panicked")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorIs(t, queued.AwaitCompletion(ctx), failure)
	assert.True(t, queued.IsCompleted())
	assert.Zero(t, rtm.(*requestTransactionManager).getNumberOfActiveRequests(), "the slot is free again")
}

// A transaction waiting in the work log has no completion future yet. Failing it takes it out of the work log,
// so its operation never runs, and settles it with the error.
func Test_requestTransaction_FailRequest_whileQueued(t *testing.T) {
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	defer func() {
		assert.NoError(t, rtm.Close())
	}()
	inFlight := rtm.StartTransaction("in flight")
	inFlightRunning := make(chan struct{})
	inFlight.Submit("in flight", func(context.Context, RequestTransaction) {
		close(inFlightRunning)
	})
	select {
	case <-inFlightRunning:
	case <-time.After(5 * time.Second):
		t.Fatal("the first transaction never ran")
	}
	queued := rtm.StartTransaction("queued")
	queued.Submit("queued", func(context.Context, RequestTransaction) {
		t.Error("the failed transaction ran")
	})
	failure := errors.New("given up")

	require.NoError(t, queued.FailRequest(failure))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorIs(t, queued.AwaitCompletion(ctx), failure)
	assert.True(t, queued.IsCompleted())
	require.NoError(t, inFlight.EndRequest())
	// The slot is free and the work log empty: a new transaction runs, the failed one does not.
	next := rtm.StartTransaction("next")
	nextRan := make(chan struct{})
	next.Submit("next", func(_ context.Context, transaction RequestTransaction) {
		close(nextRan)
		assert.NoError(t, transaction.EndRequest())
	})
	select {
	case <-nextRan:
	case <-time.After(5 * time.Second):
		t.Fatal("the next transaction never ran")
	}
}

// A transaction that was never submitted is settled with the error too, instead of failing on the future it
// does not have.
func Test_requestTransaction_FailRequest_beforeSubmit(t *testing.T) {
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	defer func() {
		assert.NoError(t, rtm.Close())
	}()
	transaction := rtm.StartTransaction("never submitted")
	failure := errors.New("given up")

	require.NoError(t, transaction.FailRequest(failure))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorIs(t, transaction.AwaitCompletion(ctx), failure)
	assert.True(t, transaction.IsCompleted())
}
