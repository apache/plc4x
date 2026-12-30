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
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// The executor's queue is full and its only worker runs an operation of this manager. The next transaction
// makes processWorklog wait in executor.Submit for room in the queue, and it waits there holding workLogMutex
// and runningRequestMutex. The running operation then ends its transaction, which needs runningRequestMutex:
// the worker blocks, the queue never drains, Submit never returns. Every transaction of the manager hangs, and
// Close too (closeLocked takes workLogMutex before it cancels the context Submit waits on).
// The shared executor has the same shape at a larger scale (NumCPU workers, a queue of 100, all managers of
// the process on it).
func TestRequestTransactionManager_aFullExecutorQueueDoesNotBlockEndingARunningTransaction(t *testing.T) {
	t.Skip("fails until the fix lands: processWorklog holds the manager's locks while it waits for room in the executor's queue")
	executor := pool.NewFixedSizeExecutor(1, 1, options.WithCustomLogger(produceTestingLogger(t)))
	executor.Start()
	// Stopping waits for the worker; when the worker hangs, the test must still end.
	t.Cleanup(func() { go executor.Stop() })
	manager := NewRequestTransactionManager(3, WithCustomExecutor(executor), options.WithCustomLogger(produceTestingLogger(t)))

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	ended := make(chan string, 3)

	first := manager.StartTransaction("first")
	first.Submit("first", func(_ context.Context, transaction RequestTransaction) {
		close(firstStarted)
		<-releaseFirst
		_ = transaction.EndRequest()
		ended <- "first"
	})
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the first operation did not start")
	}

	// Fills the queue of the busy executor.
	second := manager.StartTransaction("second")
	second.Submit("second", func(_ context.Context, transaction RequestTransaction) {
		_ = transaction.EndRequest()
		ended <- "second"
	})

	// Waits for room in the queue.
	thirdSubmitted := make(chan struct{})
	go func() {
		defer close(thirdSubmitted)
		third := manager.StartTransaction("third")
		third.Submit("third", func(_ context.Context, transaction RequestTransaction) {
			_ = transaction.EndRequest()
			ended <- "third"
		})
	}()
	time.Sleep(200 * time.Millisecond)

	close(releaseFirst)
	deadline := time.After(3 * time.Second)
	for range 3 {
		select {
		case <-ended:
		case <-deadline:
			t.Fatal("the transactions did not end: the worker waits for runningRequestMutex, which processWorklog holds while it waits for the worker")
		}
	}
	select {
	case <-thirdSubmitted:
	case <-time.After(time.Second):
		t.Fatal("submitting the third transaction did not return")
	}
	closed := make(chan struct{})
	go func() {
		_ = manager.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		require.Fail(t, "Close did not return")
	}
}
