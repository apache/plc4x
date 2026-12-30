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
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// sharedExecutors runs the operations of every manager that was not handed an executor of its own.
//
// Nothing runs at import: the executor starts with the first operation a manager submits, and it stops once
// every manager that submitted to it is closed. The next operation after that starts a fresh one. A program
// that closes what it opened (connections, drivers, the driver manager) is left without a goroutine of it.
var sharedExecutors = &sharedExecutorRegistry{
	newExecutor: func() pool.Executor {
		return pool.NewFixedSizeExecutor(
			runtime.NumCPU(),
			100,
			options.WithExecutorOptionTracerWorkers(config.TraceTransactionManagerWorkers),
			config.WithCustomLogger(zerolog.Nop()),
		)
	},
}

// sharedExecutorRegistry tracks the managers using the shared executor and the executor itself.
//
// A manager becomes a user with its first submission and stops being one when it closes. The executor of a
// generation stops when its last user is gone; it first runs what was already submitted to it, so a request
// that raced the close of its connection fails on the closed connection, as it would have with a running
// executor, instead of never being answered.
//
// Lock order: a manager's workLogMutex and runningRequestMutex, then mu, then a generation's mu. Nothing
// holding mu or a generation's mu calls into a manager or a transaction.
type sharedExecutorRegistry struct {
	newExecutor func() pool.Executor

	mu      sync.Mutex
	users   map[*requestTransactionManager]struct{}
	current *sharedExecutorGeneration
	// stopping holds the retired generations whose executor did not stop yet.
	stopping map[*sharedExecutorGeneration]struct{}
}

// sharedExecutorGeneration is one run of the shared executor, from its start to its stop.
type sharedExecutorGeneration struct {
	executor pool.Executor

	mu      sync.Mutex
	pending map[*sharedSubmission]struct{} // submitted, neither started nor cancelled yet
	retired bool                           // no submission comes in any more
	drained chan struct{}                  // closed once retired and nothing is pending
	stopped chan struct{}                  // closed once the executor stopped
}

// submit hands the transaction's operation to the shared executor, starting one if none runs, and makes the
// manager one of its users. The caller holds the manager's workLogMutex and runningRequestMutex, and the
// manager is not closed.
func (s *sharedExecutorRegistry) submit(ctx context.Context, manager *requestTransactionManager, transaction *requestTransaction) pool.CompletionFuture {
	s.mu.Lock()
	if s.users == nil {
		s.users = map[*requestTransactionManager]struct{}{}
	}
	s.users[manager] = struct{}{}
	generation := s.current
	if generation == nil {
		executor := s.newExecutor()
		executor.Start()
		generation = &sharedExecutorGeneration{
			executor: executor,
			pending:  map[*sharedSubmission]struct{}{},
			drained:  make(chan struct{}),
			stopped:  make(chan struct{}),
		}
		s.current = generation
	}
	submission := &sharedSubmission{generation: generation, transaction: transaction}
	// Pending before it is submitted: a worker can run it before Submit returns.
	generation.mu.Lock()
	generation.pending[submission] = struct{}{}
	generation.mu.Unlock()
	s.mu.Unlock()

	operation := transaction.operation
	completionFuture := generation.executor.Submit(ctx, transaction.transactionId, func(ctx context.Context) {
		if !submission.claim() {
			// Cancelled before a worker got to it.
			return
		}
		operation(ctx)
	})
	return &sharedCompletionFuture{CompletionFuture: completionFuture, submission: submission}
}

// release removes the manager from the users. The executor stops once the last one is gone. The caller holds
// none of the manager's locks; the manager is closed, so it does not submit again.
func (s *sharedExecutorRegistry) release(manager *requestTransactionManager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[manager]; !ok {
		return
	}
	delete(s.users, manager)
	if len(s.users) == 0 && s.current != nil {
		s.retireLocked()
	}
}

// retireLocked takes the current generation out of service: nothing is submitted to it any more, and its
// executor stops, without blocking the caller, once what was submitted to it has started. The caller holds mu.
func (s *sharedExecutorRegistry) retireLocked() {
	generation := s.current
	s.current = nil
	if s.stopping == nil {
		s.stopping = map[*sharedExecutorGeneration]struct{}{}
	}
	s.stopping[generation] = struct{}{}
	generation.mu.Lock()
	generation.retired = true
	if len(generation.pending) == 0 {
		close(generation.drained)
	}
	generation.mu.Unlock()
	go func() {
		<-generation.drained
		generation.executor.Stop()
		s.mu.Lock()
		delete(s.stopping, generation)
		s.mu.Unlock()
		close(generation.stopped)
	}()
}

// sharedSubmission is one operation handed to a generation's executor. Exactly one of its start and its
// cancellation claims it.
type sharedSubmission struct {
	generation  *sharedExecutorGeneration
	transaction *requestTransaction
	claimed     atomic.Bool
}

// claim reports whether the caller is the first to claim the submission, and takes it out of the pending ones.
func (s *sharedSubmission) claim() bool {
	if !s.claimed.CompareAndSwap(false, true) {
		return false
	}
	generation := s.generation
	generation.mu.Lock()
	delete(generation.pending, s)
	if generation.retired && len(generation.pending) == 0 {
		close(generation.drained)
	}
	generation.mu.Unlock()
	return true
}

// sharedCompletionFuture claims its submission when it is cancelled, so the operation does not run any more
// and does not hold up the stop of its executor.
type sharedCompletionFuture struct {
	pool.CompletionFuture
	submission *sharedSubmission
}

func (f *sharedCompletionFuture) Cancel(interrupt bool, err error) {
	f.submission.claim()
	f.CompletionFuture.Cancel(interrupt, err)
}
