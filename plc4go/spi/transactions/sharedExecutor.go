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
	"weak"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// ErrSharedExecutorShutdown fails the transactions that ShutdownSharedExecutor found waiting: queued in their
// manager for a slot, or handed to the shared executor and not started yet.
var ErrSharedExecutorShutdown = errors.New("the shared executor of the request transaction managers was shut down")

// ShutdownSharedExecutor stops the executor the request transaction managers share now, and waits for it to
// stop until ctx ends. The transactions still waiting for it fail with ErrSharedExecutorShutdown and their
// operations never run; the operations already running get their context cancelled. The managers stay usable:
// the next operation submitted starts a fresh executor. It is safe to call at any time, also concurrently,
// more than once, and before the executor ever ran. It returns ctx's error when ctx ends first; the stop goes
// on in the background then, and a later call waits for it again.
//
// Managers with an executor of their own (WithCustomExecutor) are left alone.
func ShutdownSharedExecutor(ctx context.Context) error {
	return sharedExecutors.shutdown(ctx)
}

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
// A manager becomes a user with its first submission and stops being one when it closes, or when it is garbage
// collected without having been closed: users are held weakly, so a forgotten manager does not keep the
// executor running for good. The executor of a
// generation stops when its last user is gone; it first runs what was already submitted to it, so a request
// that raced the close of its connection fails on the closed connection, as it would have with a running
// executor, instead of never being answered.
//
// Lock order: a manager's workLogMutex and runningRequestMutex, then mu, then a generation's mu. Nothing
// holding mu or a generation's mu calls into a manager or a transaction.
type sharedExecutorRegistry struct {
	newExecutor func() pool.Executor

	mu      sync.Mutex
	users   map[weak.Pointer[requestTransactionManager]]struct{}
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

// prepareSubmit registers the manager as a user of the shared executor (starting one if none runs) and adds a
// pending submission to its current generation. The caller holds the manager's workLogMutex and
// runningRequestMutex, and the manager is not closed. The returned submission must be handed to submit outside
// those locks.
func (s *sharedExecutorRegistry) prepareSubmit(manager *requestTransactionManager, transaction *requestTransaction) *sharedSubmission {
	s.mu.Lock()
	if s.users == nil {
		s.users = map[weak.Pointer[requestTransactionManager]]struct{}{}
	}
	user := weak.Make(manager)
	if _, ok := s.users[user]; !ok {
		s.users[user] = struct{}{}
		// A manager that is dropped without Close stops being a user when it is collected. The cleanup does
		// nothing after Close released the manager.
		runtime.AddCleanup(manager, s.releaseUser, user)
	}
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
	// Pending before it is submitted: a worker can run it before Submit returns, and ShutdownSharedExecutor
	// finds it once it took the manager's workLogMutex.
	generation.mu.Lock()
	generation.pending[submission] = struct{}{}
	generation.mu.Unlock()
	s.mu.Unlock()
	return submission
}

// submit hands the prepared submission to its generation's executor. Called outside the manager's locks so a
// full executor queue cannot deadlock a running transaction ending on the same manager.
func (s *sharedSubmission) submit(ctx context.Context) pool.CompletionFuture {
	if claim := s.claimed.Load(); claim != nil && claim != startedClaim {
		return &completedFuture{claim.err}
	}
	operation := s.transaction.operation
	completionFuture := s.generation.executor.Submit(ctx, s.transaction.transactionId, func(ctx context.Context) {
		if !s.claim(startedClaim) {
			// Cancelled before a worker got to it.
			return
		}
		operation(ctx)
	})
	return &sharedCompletionFuture{CompletionFuture: completionFuture, submission: s}
}

// release removes the manager from the users. The executor stops once the last one is gone. The caller holds
// none of the manager's locks; the manager is closed, so it does not submit again.
func (s *sharedExecutorRegistry) release(manager *requestTransactionManager) {
	s.releaseUser(weak.Make(manager))
}

func (s *sharedExecutorRegistry) releaseUser(user weak.Pointer[requestTransactionManager]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[user]; !ok {
		return
	}
	delete(s.users, user)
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

func (s *sharedExecutorRegistry) shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.current != nil {
		s.retireLocked()
	}
	users := make([]*requestTransactionManager, 0, len(s.users))
	for user := range s.users {
		if manager := user.Value(); manager != nil {
			users = append(users, manager)
		}
	}
	generations := make([]*sharedExecutorGeneration, 0, len(s.stopping))
	for generation := range s.stopping {
		generations = append(generations, generation)
	}
	s.mu.Unlock()

	// Failing the waiting transactions takes the users' locks, which a user can hold for long: one blocked in
	// handing an operation to a full executor queue, say. It runs on its own, so this call still returns when
	// ctx ends.
	failed := make(chan struct{})
	go func() {
		defer close(failed)
		failWaiting(users, generations)
	}()
	select {
	case <-failed:
	case <-ctx.Done():
		return errors.Wrap(ctx.Err(), "the shared executor did not stop in time")
	}
	for _, generation := range generations {
		select {
		case <-generation.stopped:
			continue
		default:
		}
		select {
		case <-generation.stopped:
		case <-ctx.Done():
			return errors.Wrap(ctx.Err(), "the shared executor did not stop in time")
		}
	}
	return nil
}

// failWaiting fails the transactions of the users queued for a slot and the ones pending in the retired
// generations.
func failWaiting(users []*requestTransactionManager, generations []*sharedExecutorGeneration) {
	// A user that is handing an operation to a retired executor holds its workLogMutex until the operation is
	// pending there, so once failQueued got that lock, every submission to a retired executor is pending or
	// started. A manager that is no user does not submit to a retired executor: it is closed, or it starts a
	// fresh one.
	for _, user := range users {
		user.failQueued(ErrSharedExecutorShutdown)
	}
	for _, generation := range generations {
		for _, submission := range generation.pendingSubmissions() {
			if !submission.claim(&submissionClaim{err: ErrSharedExecutorShutdown}) {
				// It started meanwhile.
				continue
			}
			// Frees the transaction's slot and settles its future; an error only says it was ended already.
			_ = submission.transaction.FailRequest(ErrSharedExecutorShutdown)
		}
	}
}

func (g *sharedExecutorGeneration) pendingSubmissions() []*sharedSubmission {
	g.mu.Lock()
	defer g.mu.Unlock()
	submissions := make([]*sharedSubmission, 0, len(g.pending))
	for submission := range g.pending {
		submissions = append(submissions, submission)
	}
	return submissions
}

// sharedSubmission is one operation handed to a generation's executor. Exactly one of its start and its
// cancellation claims it.
type sharedSubmission struct {
	generation  *sharedExecutorGeneration
	transaction *requestTransaction
	claimed     atomic.Pointer[submissionClaim]
}

// submissionClaim says who claimed a submission: startedClaim, or a cancellation with its error.
type submissionClaim struct {
	err error
}

var startedClaim = &submissionClaim{}

// claim reports whether the caller is the first to claim the submission, and takes it out of the pending ones.
// A cancellation's error is published with the claim itself: the worker that loses the claim completes the
// executor's future without an error, and a waiter woken by that must already see why the operation never ran.
func (s *sharedSubmission) claim(claim *submissionClaim) bool {
	if !s.claimed.CompareAndSwap(nil, claim) {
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
	claimErr := err
	if claimErr == nil {
		claimErr = pool.Canceled
	}
	f.submission.claim(&submissionClaim{err: claimErr})
	f.CompletionFuture.Cancel(interrupt, err)
}

// AwaitCompletion reports the error of the cancellation that kept the operation from running, also when the
// executor's future settled without one or failed with an executor shutdown error after the claim.
func (f *sharedCompletionFuture) AwaitCompletion(ctx context.Context) error {
	err := f.CompletionFuture.AwaitCompletion(ctx)
	if claim := f.submission.claimed.Load(); claim != nil && claim != startedClaim {
		return claim.err
	}
	return err
}
