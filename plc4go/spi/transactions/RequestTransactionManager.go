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
	"container/list"
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type RequestTransactionRunnable func(context.Context, RequestTransaction)

// RequestTransactionManager handles transactions
type RequestTransactionManager interface {
	io.Closer
	// CloseGraceful gives some time opposed to io.Closer
	CloseGraceful(timeout time.Duration) error
	// SetNumberOfConcurrentRequests sets the number of concurrent requests that will be sent out to a device
	SetNumberOfConcurrentRequests(numberOfConcurrentRequests int)
	// StartTransaction starts a RequestTransaction
	StartTransaction(transactionInfo string) RequestTransaction
}

// NewRequestTransactionManager creates a new RequestTransactionManager.
//
// Without WithCustomExecutor the manager runs its operations on an executor shared by all such managers. That
// executor starts with the first operation submitted to it and stops once every manager that used it is
// closed (or, when nobody closed it, garbage collected). ShutdownSharedExecutor stops it at once. The package starts nothing at import and catches no signal: a library must not, as signal.Notify
// turns off the signal's default action for the whole program.
func NewRequestTransactionManager(numberOfConcurrentRequests int, _options ...options.WithOption) RequestTransactionManager {
	extractTraceTransactionManagerTransactions, _ := options.ExtractTraceTransactionManagerTransactions(_options...)
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	rtm := &requestTransactionManager{
		numberOfConcurrentRequests: numberOfConcurrentRequests,
		currentTransactionId:       0,
		// note: the zero value is an empty list ready to use. Copying the result of list.New() would leave the
		// sentinel pointing to the discarded original, which breaks PushBack and makes Front return the sentinel.
		workLog: list.List{},

		sharedExecutors: sharedExecutors,

		traceTransactionManagerTransactions: extractTraceTransactionManagerTransactions || config.TraceTransactionManagerTransactions,

		log: customLogger,
	}
	rtm.ctx, rtm.cancelCtx = context.WithCancel(context.Background())
	for _, option := range _options {
		switch option := option.(type) {
		case *withCustomExecutor:
			rtm.executor = option.executor
		}
	}
	return rtm
}

// WithCustomExecutor sets a custom Executor for the RequestTransactionManager. The manager never starts or
// stops it: its owner does.
func WithCustomExecutor(executor pool.Executor) options.WithOption {
	return &withCustomExecutor{executor: executor}
}

///////////////////////////////////////
///////////////////////////////////////
//
// Internal section
//

type withCustomExecutor struct {
	options.Option
	executor pool.Executor
}

//go:generate go tool plc4xGenerator -type=requestTransactionManager
type requestTransactionManager struct {
	runningRequests     []*requestTransaction
	runningRequestMutex sync.RWMutex

	numberOfConcurrentRequests int // How many transactions are allowed to run at the same time?

	currentTransactionId int32 // Assigns each request a Unique Transaction Id, especially important for failure handling
	transactionMutex     sync.RWMutex

	workLog      list.List `ignore:"true"` // Important, this is a FIFO Queue for Fairness! // TODO: no support for list yet
	workLogMutex sync.RWMutex

	executor pool.Executor // the one from WithCustomExecutor; nil runs the operations on sharedExecutors

	// sharedExecutors is the registry the manager uses when it has no executor of its own, fixed when it is
	// created; nil uses the package's.
	sharedExecutors *sharedExecutorRegistry `ignore:"true"`

	shutdown atomic.Bool // Indicates it this rtm is in shutdown

	ctx       context.Context    `ignore:"true"`
	cancelCtx context.CancelFunc `ignore:"true"`

	traceTransactionManagerTransactions bool // flag set to true if it should trace transactions

	log zerolog.Logger
}

//
// Internal section
//
///////////////////////////////////////
///////////////////////////////////////

func (r *requestTransactionManager) SetNumberOfConcurrentRequests(numberOfConcurrentRequests int) {
	r.log.Info().Int("numberOfConcurrentRequests", numberOfConcurrentRequests).Msg("Setting new number of concurrent requests")
	// If we reduced the number of concurrent requests and more requests are in-flight
	// than should be, at least log a warning.
	r.runningRequestMutex.Lock()
	runningRequestLength := len(r.runningRequests)
	if numberOfConcurrentRequests < runningRequestLength {
		r.log.Warn().Msg("The number of concurrent requests was reduced and currently more requests are in flight.")
	}

	r.numberOfConcurrentRequests = numberOfConcurrentRequests
	r.runningRequestMutex.Unlock()

	// As we might have increased the number, try to send some more requests.
	r.processWorklog()
}

// submitTransaction is called by the transaction's Submit, which holds its stateChangeMutex.
func (r *requestTransactionManager) submitTransaction(transaction *requestTransaction) {
	// Add this Request with the transaction i the work log
	// Put Transaction into work log at the back as processWorklog drains from the front (FIFO)
	r.workLogMutex.Lock()
	if r.closedLocked() {
		// Started before the manager closed, submitted after: it never runs, like the ones Close found queued.
		// Close empties the work log under this lock, so a transaction submitted before is failed by Close.
		r.workLogMutex.Unlock()
		transaction.completed = true
		transaction.setCompletionFuture(&completedFuture{errors.New("request transaction manager in shutdown")})
		return
	}
	r.workLog.PushBack(transaction)
	r.workLogMutex.Unlock()
	// Try to Process the work log
	r.processWorklog()
}

func (r *requestTransactionManager) processWorklog() {
	type pendingSubmit struct {
		transaction *requestTransaction
		submission  *sharedSubmission
		ctx         context.Context
	}
	// Write lock: this takes transactions out of the work log, and two callers at once (two transactions ending)
	// must not start the same one twice. Never hold these locks across executor.Submit: a full executor queue
	// blocks Submit, while the running operation that would drain it needs runningRequestMutex to end.
	r.workLogMutex.Lock()
	r.runningRequestMutex.Lock()
	if r.closedLocked() {
		// Nothing is started any more, and a closed manager does not become a user of the shared executor again.
		r.runningRequestMutex.Unlock()
		r.workLogMutex.Unlock()
		return
	}
	r.log.Debug().
		Int("workLogLen", r.workLog.Len()).
		Int("numberOfConcurrentRequests", r.numberOfConcurrentRequests).
		Msg("Processing work log with size of workLogLen (numberOfConcurrentRequests concurrent requests allowed)")
	var toSubmit []pendingSubmit
	for len(r.runningRequests) < r.numberOfConcurrentRequests && r.workLog.Len() > 0 {
		front := r.workLog.Front()
		if front == nil {
			r.log.Error().Msg("workLog front is nil")
			break
		}
		next := front.Value.(*requestTransaction)
		r.log.Debug().
			Interface("next", next).
			Int("nRunningRequests", len(r.runningRequests)).
			Msg("Handling next. (Adding to running requests (length: nRunningRequests))")
		r.workLog.Remove(front)
		r.runningRequests = append(r.runningRequests, next)
		next.started.Store(true)
		item := pendingSubmit{
			transaction: next,
			ctx:         r.ctx,
		}
		if r.executor == nil {
			item.submission = r.sharedExecutorRegistry().prepareSubmit(r, next)
		}
		toSubmit = append(toSubmit, item)
	}
	r.runningRequestMutex.Unlock()
	r.workLogMutex.Unlock()

	for _, item := range toSubmit {
		var completionFuture pool.CompletionFuture
		if item.submission != nil {
			completionFuture = item.submission.submit(item.ctx)
		} else {
			completionFuture = r.executor.Submit(item.ctx, item.transaction.transactionId, item.transaction.operation)
		}
		item.transaction.setSubmittedFuture(completionFuture)
	}
}

func (r *requestTransactionManager) sharedExecutorRegistry() *sharedExecutorRegistry {
	if r.sharedExecutors != nil {
		return r.sharedExecutors
	}
	return sharedExecutors
}

// closedLocked reports whether closeLocked ran. The caller holds workLogMutex, which closeLocked holds while it
// cancels the context.
func (r *requestTransactionManager) closedLocked() bool {
	return r.ctx != nil && r.ctx.Err() != nil
}

func (r *requestTransactionManager) StartTransaction(transactionInfo string) RequestTransaction {
	r.transactionMutex.Lock()
	defer r.transactionMutex.Unlock()
	currentTransactionId := r.currentTransactionId
	r.currentTransactionId += 1
	transactionLogger := r.log
	if !r.traceTransactionManagerTransactions {
		transactionLogger = zerolog.Nop()
	}
	transaction := newRequestTransaction(transactionLogger, r, currentTransactionId, transactionInfo)
	if r.shutdown.Load() {
		transaction.completed = true
		transaction.setCompletionFuture(&completedFuture{errors.New("request transaction manager in shutdown")})
	}
	return transaction
}

func (r *requestTransactionManager) getNumberOfActiveRequests() int {
	r.runningRequestMutex.RLock()
	defer r.runningRequestMutex.RUnlock()
	return len(r.runningRequests)
}

func (r *requestTransactionManager) failRequest(transaction *requestTransaction, err error) error {
	// processWorklog removes a transaction from the work log, adds it to the running ones and marks it started
	// under these locks, then submits it outside them. Under these locks a transaction is either started (its
	// future already stored or on its way), or waits in the work log, or was never submitted.
	r.workLogMutex.Lock()
	r.runningRequestMutex.Lock()
	unstarted := !transaction.started.Load() && transaction.getCompletionFuture() == nil
	if unstarted {
		// Not started: it never starts now, holds no slot, and its future carries the error.
		for element := r.workLog.Front(); element != nil; element = element.Next() {
			if element.Value.(*requestTransaction) == transaction {
				r.workLog.Remove(element)
				break
			}
		}
		transaction.setCompletionFuture(&completedFuture{err})
	}
	r.runningRequestMutex.Unlock()
	r.workLogMutex.Unlock()
	if unstarted {
		return nil
	}
	transaction.failStarted(err)
	return r.endRequest(transaction)
}

func (r *requestTransactionManager) endRequest(transaction *requestTransaction) error {
	r.runningRequestMutex.Lock()
	transaction.log.Debug().Msg("Trying to find a existing transaction")
	found := false
	r.runningRequests = slices.DeleteFunc(r.runningRequests, func(runningRequest *requestTransaction) bool {
		if runningRequest.transactionId == transaction.transactionId {
			transaction.log.Debug().Msg("Found a existing transaction")
			found = true
			return true
		}
		return false
	})
	r.runningRequestMutex.Unlock()
	if !found {
		// Close forgets the transactions in flight, which still end afterwards.
		return errors.New("Unknown Transaction or Transaction already finished!")
	}
	transaction.log.Debug().Msg("Removing the existing transaction transaction")
	// Process the workLog, a slot should be free now
	transaction.log.Debug().Msg("Processing the workLog")
	r.processWorklog()
	return nil
}

func (r *requestTransactionManager) Close() error {
	defer utils.StopWarn(r.log)()
	return r.CloseGraceful(0)
}

func (r *requestTransactionManager) CloseGraceful(timeout time.Duration) error {
	r.log.Debug().Dur("timeout", timeout).Msg("closing with a timeout")
	r.shutdown.Store(true)
	if timeout > 0 {
		timer := time.NewTimer(timeout)
	gracefulLoop:
		for {
			r.runningRequestMutex.RLock()
			numberRunningRequest := len(r.runningRequests)
			r.runningRequestMutex.RUnlock()
			if numberRunningRequest == 0 {
				break gracefulLoop
			}
			select {
			case <-timer.C:
				r.log.Warn().Dur("timeout", timeout).Msg("timeout after")
				break gracefulLoop
			default:
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	queued := r.closeLocked()
	// Fail the transactions still queued: none of them starts any more, and their callers would otherwise
	// wait out their own context for a slot.
	failUnstarted(queued, errors.New("request transaction manager in shutdown"))
	if r.executor == nil {
		// The shared executor stops once its last user is closed.
		r.sharedExecutorRegistry().release(r)
	}
	r.log.Debug().Int("failedQueued", len(queued)).Msg("closed")
	return nil
}

// failQueued fails the transactions waiting in the work log for a slot. The manager stays usable.
func (r *requestTransactionManager) failQueued(err error) {
	r.workLogMutex.Lock()
	var queued []*requestTransaction
	for element := r.workLog.Front(); element != nil; element = r.workLog.Front() {
		queued = append(queued, r.workLog.Remove(element).(*requestTransaction))
	}
	r.workLogMutex.Unlock()
	failUnstarted(queued, err)
}

// failUnstarted fails transactions taken out of the work log. They are marked outside the manager's locks, as a
// transaction takes its own lock before the manager's (Submit, FailRequest, EndRequest).
func failUnstarted(transactions []*requestTransaction, err error) {
	for _, transaction := range transactions {
		transaction.stateChangeMutex.Lock()
		if !transaction.completed {
			transaction.completed = true
			transaction.setCompletionFuture(&completedFuture{err})
		}
		transaction.stateChangeMutex.Unlock()
	}
}

// closeLocked forgets the running transactions, empties the work log, returning the transactions that were
// still queued in it, and cancels the manager's context.
func (r *requestTransactionManager) closeLocked() []*requestTransaction {
	r.transactionMutex.Lock()
	defer r.transactionMutex.Unlock()
	r.workLogMutex.Lock()
	defer r.workLogMutex.Unlock()
	r.runningRequestMutex.Lock()
	defer r.runningRequestMutex.Unlock()
	r.runningRequests = nil
	var queued []*requestTransaction
	for element := r.workLog.Front(); element != nil; element = r.workLog.Front() {
		queued = append(queued, r.workLog.Remove(element).(*requestTransaction))
	}
	// The executor is never this manager's to close. One handed over with WithCustomExecutor
	// belongs to whoever created it, and the shared one stops with its last user (CloseGraceful).
	// Closing it from here stopped it for everybody else on it, which is every other connection
	// of a driver that gives each connection its own manager the way modbus does - and a stopped
	// executor never runs the work queued into it, so those connections simply never send
	// anything again.
	r.cancelCtx()
	return queued
}
