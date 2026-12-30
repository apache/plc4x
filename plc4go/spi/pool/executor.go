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

package pool

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// only used to avoid name collision when no custom name is used.
var defaultExecutorNameUsage atomic.Uint64

//go:generate go tool plc4xGenerator -type=executor
type executor struct {
	name string

	running      bool
	shutdown     bool
	shuttingDown atomic.Bool `ignore:"true"`

	worker       []*worker
	workerNumber atomic.Uint32
	workItems    chan workItem
	traceWorkers bool

	ctx       context.Context
	ctxCancel context.CancelFunc `ignore:"true"`

	stateChange     sync.RWMutex
	workerWaitGroup sync.WaitGroup

	log zerolog.Logger
}

func newExecutor(queueDepth int, numberOfInitialWorkers int, customLogger zerolog.Logger, opts ...func(*executor)) *executor {
	e := &executor{
		name:      fmt.Sprintf("executor-%d", defaultExecutorNameUsage.Add(1)),
		workItems: make(chan workItem, queueDepth),
		log:       customLogger,
	}
	e.ctx, e.ctxCancel = context.WithCancel(context.Background())
	for _, opt := range opts {
		opt(e)
	}
	workers := make([]*worker, numberOfInitialWorkers)
	for i := range numberOfInitialWorkers {
		w := newWorker(customLogger, fmt.Sprintf("%s-worker-%d", e.name, i), e)
		workers[i] = w
	}
	e.worker = workers
	return e
}

func withExecutorName(name string) func(*executor) {
	return func(e *executor) {
		e.name = name
	}
}

func withTraceWorkers(traceWorkers bool) func(*executor) {
	return func(e *executor) {
		e.traceWorkers = traceWorkers
	}
}

func (e *executor) isTraceWorkers() bool {
	return e.traceWorkers
}

func (e *executor) getWorksItems() chan workItem {
	return e.workItems
}

func (e *executor) getWorkerWaitGroup() *sync.WaitGroup {
	return &e.workerWaitGroup
}

func (e *executor) getCtx() context.Context {
	return e.ctx
}

func (e *executor) Submit(ctx context.Context, workItemId int32, runnable Runnable) CompletionFuture {
	if runnable == nil {
		// Settle the future through Cancel, exactly like the shutdown path below: a future which only
		// carries an error without reaching a terminal state never releases AwaitCompletion, so the
		// caller would wait out its own context and see a timeout instead of this error.
		rejected := &future{}
		rejected.Cancel(false, errors.New("runnable must not be nil"))
		return rejected
	}
	e.log.Trace().Int32("workItemId", workItemId).Msg("Submitting runnable")
	completionFuture := &future{}
	if e.shuttingDown.Load() || (e.ctx != nil && e.ctx.Err() != nil) {
		completionFuture.Cancel(false, errors.New("executor in shutdown"))
		return completionFuture
	}
	var stopCh <-chan struct{}
	if e.ctx != nil {
		stopCh = e.ctx.Done()
	}
	select {
	case e.workItems <- workItem{
		workItemId:       workItemId,
		runnable:         runnable,
		completionFuture: completionFuture,
	}:
		if e.shuttingDown.Load() || (e.ctx != nil && e.ctx.Err() != nil) {
			completionFuture.Cancel(false, errors.New("executor in shutdown"))
		}
		e.log.Trace().Msg("Item added")
	case <-ctx.Done():
		completionFuture.Cancel(false, ctx.Err())
	case <-stopCh:
		completionFuture.Cancel(false, errors.New("executor in shutdown"))
	}

	e.log.Trace().Int32("workItemId", workItemId).Msg("runnable queued")
	return completionFuture
}

func (e *executor) Start() {
	e.stateChange.Lock()
	defer e.stateChange.Unlock()
	if e.running || e.shutdown {
		e.log.Warn().Msg("Already started")
		return
	}
	e.running = true
	e.shutdown = false
	e.shuttingDown.Store(false)
	e.log.Debug().Int("nWorkers", len(e.worker)).Msg("Starting nWorkers workers")
	for i := 0; i < len(e.worker); i++ {
		_worker := e.worker[i]
		_worker.initialize()
		_worker.start()
	}
	e.log.Trace().Msg("started")
}

func (e *executor) Stop() {
	defer utils.StopWarn(e.log, utils.WithStopWarnProcessId(e.name))()
	e.log.Trace().Msg("stopping now")
	e.stateChange.Lock()
	defer e.stateChange.Unlock()
	if !e.running || e.shutdown {
		e.log.Warn().Msg("already stopped")
		return
	}
	e.shutdown = true
	e.shuttingDown.Store(true)
	for i := 0; i < len(e.worker); i++ {
		e.log.Debug().Int("workerId", i).Msg("stopping worker")
		e.worker[i].stop(true)
	}
	e.running = false
	e.shutdown = false
	e.log.Debug().Int("nWorkers", len(e.worker)).Msg("waiting for nWorkers workers to stop")
	e.ctxCancel()
	e.workerWaitGroup.Wait()
	e.log.Trace().Msg("stopped")
}

func (e *executor) Close() error {
	e.Stop()
	return nil
}

func (e *executor) IsRunning() bool {
	e.stateChange.RLock()
	defer e.stateChange.RUnlock()
	return e.running && !e.shutdown
}
