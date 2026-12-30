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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// Package-level variables are initialised after every imported package and this package's own variables, before
// any test runs: what they see is what importing the package leaves behind.
var (
	poolWorkersAtImport           = countGoroutines("spi/pool.(*worker).work")
	sharedExecutorRunningAtImport = sharedExecutors.current != nil
)

func countGoroutines(function string) int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	return strings.Count(string(buf), function)
}

// useTestSharedExecutors replaces the shared executors for the test with ones of the given number of workers.
func useTestSharedExecutors(t *testing.T, workers int) *sharedExecutorRegistry {
	t.Helper()
	registry := &sharedExecutorRegistry{
		newExecutor: func() pool.Executor {
			return pool.NewFixedSizeExecutor(workers, 100, options.WithCustomLogger(produceTestingLogger(t)))
		},
	}
	previous := sharedExecutors
	sharedExecutors = registry
	t.Cleanup(func() {
		sharedExecutors = previous
	})
	return registry
}

// currentGeneration returns the running generation, nil when none runs.
func (s *sharedExecutorRegistry) currentGeneration() *sharedExecutorGeneration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

func (s *sharedExecutorRegistry) numberOfUsers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.users)
}

func awaitStopped(t *testing.T, generation *sharedExecutorGeneration) {
	t.Helper()
	select {
	case <-generation.stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the shared executor did not stop")
	}
	assert.False(t, generation.executor.IsRunning())
}

// runTransaction submits a transaction that ends itself and waits for it to end.
func runTransaction(t *testing.T, rtm RequestTransactionManager) {
	t.Helper()
	require.NoError(t, tryTransaction(rtm))
}

func tryTransaction(rtm RequestTransactionManager) error {
	ended := make(chan error, 1)
	transaction := rtm.StartTransaction("test")
	transaction.Submit("test", func(_ context.Context, transaction RequestTransaction) {
		ended <- transaction.EndRequest()
	})
	select {
	case err := <-ended:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("the transaction never ran")
	}
}

func Test_sharedExecutor_nothingRunsAtImport(t *testing.T) {
	assert.Zero(t, poolWorkersAtImport, "importing the package started pool workers")
	assert.False(t, sharedExecutorRunningAtImport, "importing the package started the shared executor")
}

func Test_sharedExecutor_startsWithTheFirstSubmission(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	assert.Nil(t, registry.currentGeneration(), "creating a manager started the shared executor")

	runTransaction(t, rtm)
	generation := registry.currentGeneration()
	require.NotNil(t, generation)
	assert.True(t, generation.executor.IsRunning())

	require.NoError(t, rtm.Close())
	awaitStopped(t, generation)
}

func Test_sharedExecutor_stopsWithItsLastManagerAndStartsAgain(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	first := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	second := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	runTransaction(t, first)
	runTransaction(t, second)
	generation := registry.currentGeneration()
	require.NotNil(t, generation)

	require.NoError(t, first.Close())
	require.NoError(t, first.Close(), "a second close must not count as the close of another user")
	assert.Same(t, generation, registry.currentGeneration(), "the executor stopped while a manager still used it")
	assert.True(t, generation.executor.IsRunning())
	runTransaction(t, second)

	require.NoError(t, second.Close())
	assert.Nil(t, registry.currentGeneration())
	assert.Zero(t, registry.numberOfUsers())
	awaitStopped(t, generation)

	// The next use starts a fresh executor.
	third := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	runTransaction(t, third)
	fresh := registry.currentGeneration()
	require.NotNil(t, fresh)
	assert.NotSame(t, generation, fresh)
	require.NoError(t, third.Close())
	awaitStopped(t, fresh)
}

func Test_sharedExecutor_closedManagerDoesNotStartItAgain(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	transaction := rtm.StartTransaction("started before the close, submitted after it")
	require.NoError(t, rtm.Close())

	transaction.Submit("submitted after the close", func(context.Context, RequestTransaction) {
		t.Error("the operation ran on a closed manager")
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorContains(t, transaction.AwaitCompletion(ctx), "shutdown")
	assert.Nil(t, registry.currentGeneration(), "a closed manager started the shared executor")
	assert.Zero(t, registry.numberOfUsers())
}

func Test_sharedExecutor_lastCloseRunsWhatWasAlreadySubmitted(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	blocking := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	waiting := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))

	// The executor's only worker is busy, so the second operation waits in the executor's queue while both
	// managers close - a request racing the close of its connection.
	blocked := make(chan struct{})
	release := make(chan struct{})
	blocking.StartTransaction("blocking").Submit("blocking", func(_ context.Context, transaction RequestTransaction) {
		close(blocked)
		<-release
		_ = transaction.EndRequest()
	})
	<-blocked
	ran := make(chan struct{})
	waiting.StartTransaction("queued in the executor").Submit("queued in the executor", func(_ context.Context, transaction RequestTransaction) {
		close(ran)
		_ = transaction.EndRequest()
	})
	generation := registry.currentGeneration()
	require.NotNil(t, generation)

	require.NoError(t, blocking.Close())
	require.NoError(t, waiting.Close())
	assert.Nil(t, registry.currentGeneration())
	select {
	case <-generation.stopped:
		t.Fatal("the executor stopped with an operation still queued in it")
	default:
	}

	close(release)
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("the queued operation never ran")
	}
	awaitStopped(t, generation)
}

func Test_sharedExecutor_concurrentManagers(t *testing.T) {
	registry := useTestSharedExecutors(t, 2)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
			for range 4 {
				assert.NoError(t, tryTransaction(rtm))
			}
			assert.NoError(t, rtm.Close())
		})
	}
	wg.Wait()
	assert.Nil(t, registry.currentGeneration())
	assert.Zero(t, registry.numberOfUsers())
	registry.mu.Lock()
	stopping := make([]*sharedExecutorGeneration, 0, len(registry.stopping))
	for generation := range registry.stopping {
		stopping = append(stopping, generation)
	}
	registry.mu.Unlock()
	for _, generation := range stopping {
		awaitStopped(t, generation)
	}
}

func Test_ShutdownSharedExecutor_beforeAnyUse(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	require.NoError(t, ShutdownSharedExecutor(t.Context()))
	require.NoError(t, ShutdownSharedExecutor(t.Context()))
	assert.Nil(t, registry.currentGeneration())
}

func Test_ShutdownSharedExecutor_withOpenManagers(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	first := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	second := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))

	// running: on the executor's only worker until its context is cancelled, holding the first manager's slot
	running := make(chan struct{})
	runningEnded := make(chan error, 1)
	first.StartTransaction("running").Submit("running", func(ctx context.Context, transaction RequestTransaction) {
		close(running)
		<-ctx.Done()
		runningEnded <- ctx.Err()
	})
	<-running
	// queued: waits in the first manager for its slot
	queued := first.StartTransaction("queued")
	queued.Submit("queued", func(context.Context, RequestTransaction) {
		t.Error("the queued operation ran after the shutdown")
	})
	// pending: handed to the executor, waits there for the worker
	pending := second.StartTransaction("pending")
	pending.Submit("pending", func(context.Context, RequestTransaction) {
		t.Error("the pending operation ran after the shutdown")
	})
	generation := registry.currentGeneration()
	require.NotNil(t, generation)

	require.NoError(t, ShutdownSharedExecutor(t.Context()))
	assert.False(t, generation.executor.IsRunning())
	assert.Nil(t, registry.currentGeneration())
	select {
	case err := <-runningEnded:
		assert.ErrorIs(t, err, context.Canceled)
	default:
		t.Error("the running operation's context was not cancelled")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorIs(t, queued.AwaitCompletion(ctx), ErrSharedExecutorShutdown)
	assert.True(t, queued.IsCompleted())
	assert.ErrorIs(t, pending.AwaitCompletion(ctx), ErrSharedExecutorShutdown)
	assert.True(t, pending.IsCompleted())
	assert.Equal(t, 0, second.(*requestTransactionManager).getNumberOfActiveRequests(), "the pending transaction kept its slot")

	// Both managers stay usable and start a fresh executor.
	runTransaction(t, second)
	fresh := registry.currentGeneration()
	require.NotNil(t, fresh)
	assert.NotSame(t, generation, fresh)

	require.NoError(t, first.Close())
	require.NoError(t, second.Close())
	awaitStopped(t, fresh)
	require.NoError(t, ShutdownSharedExecutor(t.Context()), "a second shutdown must find nothing to do")
}

func Test_ShutdownSharedExecutor_returnsWhenItsContextEnds(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	running := make(chan struct{})
	release := make(chan struct{})
	rtm.StartTransaction("ignores its context").Submit("ignores its context", func(_ context.Context, transaction RequestTransaction) {
		close(running)
		<-release
		_ = transaction.EndRequest()
	})
	<-running
	generation := registry.currentGeneration()
	require.NotNil(t, generation)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, ShutdownSharedExecutor(canceled), context.Canceled)

	close(release)
	require.NoError(t, ShutdownSharedExecutor(t.Context()), "a later call waits for the stop of the earlier one")
	awaitStopped(t, generation)
	require.NoError(t, rtm.Close())
}

func Test_ShutdownSharedExecutor_concurrentWithManagers(t *testing.T) {
	registry := useTestSharedExecutors(t, 2)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
			for range 8 {
				ended := make(chan struct{})
				transaction := rtm.StartTransaction("concurrent")
				transaction.Submit("concurrent", func(_ context.Context, transaction RequestTransaction) {
					_ = transaction.EndRequest()
					close(ended)
				})
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				// Either it ran, or the shutdown failed it; it never waits out its context.
				err := transaction.AwaitCompletion(ctx)
				if err != nil {
					assert.ErrorIs(t, err, ErrSharedExecutorShutdown)
				} else {
					select {
					case <-ended:
					case <-ctx.Done():
						t.Error("the transaction neither ran nor failed")
					}
				}
				cancel()
			}
			assert.NoError(t, rtm.Close())
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 8 {
				assert.NoError(t, ShutdownSharedExecutor(t.Context()))
			}
		})
	}
	wg.Wait()
	require.NoError(t, ShutdownSharedExecutor(t.Context()))
	assert.Nil(t, registry.currentGeneration())
	assert.Zero(t, registry.numberOfUsers())
	registry.mu.Lock()
	assert.Empty(t, registry.stopping)
	registry.mu.Unlock()
}

func Test_sharedCompletionFuture_reportsTheCancellationThatKeptTheOperationFromRunning(t *testing.T) {
	// The worker lost the claim to the cancellation and completed the executor's future without an error,
	// before the canceller got to cancel that future.
	generation := &sharedExecutorGeneration{pending: map[*sharedSubmission]struct{}{}}
	submission := &sharedSubmission{generation: generation}
	generation.pending[submission] = struct{}{}
	future := &sharedCompletionFuture{CompletionFuture: &completedFuture{}, submission: submission}
	require.True(t, submission.claim(&submissionClaim{err: ErrSharedExecutorShutdown}))
	assert.False(t, submission.claim(startedClaim))
	assert.ErrorIs(t, future.AwaitCompletion(t.Context()), ErrSharedExecutorShutdown)

	started := &sharedSubmission{generation: generation}
	generation.pending[started] = struct{}{}
	require.True(t, started.claim(startedClaim))
	assert.NoError(t, (&sharedCompletionFuture{CompletionFuture: &completedFuture{}, submission: started}).AwaitCompletion(t.Context()))
}

func Test_sharedExecutor_aCollectedManagerStopsBeingAUser(t *testing.T) {
	registry := useTestSharedExecutors(t, 1)
	func() {
		forgotten := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
		runTransaction(t, forgotten)
	}()
	generation := registry.currentGeneration()
	require.NotNil(t, generation)

	// The manager is dropped without Close; once it is collected, the executor stops.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(10 * time.Second)
	for {
		runtime.GC()
		select {
		case <-generation.stopped:
			assert.Zero(t, registry.numberOfUsers())
			return
		case <-ticker.C:
		case <-deadline:
			t.Fatal("the shared executor kept running for a manager nobody can reach")
		}
	}
}
