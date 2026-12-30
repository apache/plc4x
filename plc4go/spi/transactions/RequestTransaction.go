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
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// RequestTransaction represents a transaction
type RequestTransaction interface {
	fmt.Stringer
	// FailRequest signals that this transaction has failed
	FailRequest(err error) error
	// EndRequest signals that this transaction is done
	EndRequest() error
	// Submit submits a RequestTransactionRunnable to the RequestTransactionManager
	Submit(operationInfo string, operation RequestTransactionRunnable)
	// AwaitCompletion wait for this RequestTransaction to finish. Returns an error if it finished unsuccessful
	AwaitCompletion(ctx context.Context) error
	// IsCompleted indicates that the that this RequestTransaction is completed
	IsCompleted() bool
}

///////////////////////////////////////
///////////////////////////////////////
//
// Internal section
//

//go:generate go tool plc4xGenerator -type=requestTransaction
type requestTransaction struct {
	parent          *requestTransactionManager `ignore:"true"`
	transactionId   int32
	transactionInfo string

	/** The initial operation to perform to kick off the request */
	operation        pool.Runnable `ignore:"true"` // TODO: maybe we can treat this as a function some day if we are able to check the definition in gen
	completionFuture atomic.Pointer[pool.CompletionFuture]

	started            atomic.Bool `ignore:"true"`
	futureMu           sync.Mutex  `ignore:"true"`
	failedBeforeSubmit bool        `ignore:"true"`
	failedErr          error       `ignore:"true"`

	stateChangeMutex sync.Mutex
	completed        bool

	log zerolog.Logger
}

func newRequestTransaction(localLog zerolog.Logger, parent *requestTransactionManager, transactionId int32, transactionInfo string) *requestTransaction {
	return &requestTransaction{
		parent:          parent,
		transactionId:   transactionId,
		transactionInfo: transactionInfo,
		log:             localLog.With().Int32("transactionId", transactionId).Str("transactionInfo", transactionInfo).Logger(),
	}
}

func (t *requestTransaction) setCompletionFuture(completionFuture pool.CompletionFuture) {
	t.completionFuture.Store(&completionFuture)
}

func (t *requestTransaction) getCompletionFuture() pool.CompletionFuture {
	completionFutureLoaded := t.completionFuture.Load()
	if completionFutureLoaded == nil {
		return nil
	}
	return *completionFutureLoaded
}

func (t *requestTransaction) setSubmittedFuture(completionFuture pool.CompletionFuture) {
	t.futureMu.Lock()
	if t.failedBeforeSubmit {
		err := t.failedErr
		t.futureMu.Unlock()
		completionFuture.Cancel(true, err)
		return
	}
	t.setCompletionFuture(completionFuture)
	t.futureMu.Unlock()
}

func (t *requestTransaction) failStarted(err error) {
	t.futureMu.Lock()
	completionFuture := t.getCompletionFuture()
	if completionFuture == nil {
		t.failedBeforeSubmit = true
		t.failedErr = err
		t.setCompletionFuture(&completedFuture{err})
		t.futureMu.Unlock()
		return
	}
	t.futureMu.Unlock()
	completionFuture.Cancel(true, err)
}

//
// Internal section
//
///////////////////////////////////////
///////////////////////////////////////

func (t *requestTransaction) FailRequest(err error) error {
	t.stateChangeMutex.Lock()
	defer t.stateChangeMutex.Unlock()
	if t.completed {
		return errors.Wrap(err, "calling fail on a already completed transaction")
	}
	t.log.Trace().Msg("Fail the request")
	t.completed = true
	return t.parent.failRequest(t, err)
}

func (t *requestTransaction) EndRequest() error {
	t.stateChangeMutex.Lock()
	defer t.stateChangeMutex.Unlock()
	if t.completed {
		return errors.New("calling end on a already completed transaction")
	}
	t.log.Trace().Msg("Ending the request")
	t.completed = true
	// Remove it from Running Requests
	return t.parent.endRequest(t)
}

func (t *requestTransaction) Submit(operationInfo string, operation RequestTransactionRunnable) {
	t.stateChangeMutex.Lock()
	defer t.stateChangeMutex.Unlock()
	if t.completed {
		t.log.Warn().Msg("calling submit on a already completed transaction")
		return
	}
	if t.operation != nil {
		t.log.Warn().Msg("Operation already set")
	}
	t.log.Trace().Msg("Submission")
	t.operation = func(ctx context.Context) {
		t.log.Trace().Str("operationInfo", operationInfo).Msg("Start operation")
		operation(ctx, t)
		t.log.Trace().Str("operationInfo", operationInfo).Msg("Completed operation")
	}
	t.parent.submitTransaction(t)
}

func (t *requestTransaction) AwaitCompletion(ctx context.Context) error {
	t.log.Trace().Msg("Awaiting completion")
	timeout, cancelFunc := utils.WithNamedTimeout(ctx, "transaction completion timeout", time.Minute*30) // This is intentionally set very high
	defer cancelFunc()
	for t.getCompletionFuture() == nil {
		if err := timeout.Err(); err != nil {
			log.Error().Msg("Timout after a long time. This means something is very of here")
			return errors.Wrap(err, "Error waiting for completion future to be set")
		}
		timer := time.NewTimer(time.Millisecond * 10)
		select {
		case <-timeout.Done():
			timer.Stop()
			log.Error().Msg("Timout after a long time. This means something is very of here")
			return errors.Wrap(timeout.Err(), "Error waiting for completion future to be set")
		case <-timer.C:
		}
	}
	if err := t.getCompletionFuture().AwaitCompletion(ctx); err != nil {
		t.log.Trace().Msg("Errored")
		return err
	}
	// The operation returns once its request is sent; the transaction ends later, with the reply or its timeout.
	// Poll for that end without spinning: a driver with a transaction manager per connection has one such wait
	// per connection with a request out.
	stillActive := true
	for first := true; stillActive; first = false {
		if !first {
			if err := ctx.Err(); err != nil {
				return err
			}
			timer := time.NewTimer(time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		stillActive = false
		t.parent.runningRequestMutex.RLock()
		for _, runningRequest := range t.parent.runningRequests {
			if runningRequest.transactionId == t.transactionId {
				stillActive = true
				break
			}
		}
		t.parent.runningRequestMutex.RUnlock()
	}
	t.log.Trace().Msg("Completed")
	return nil
}

func (t *requestTransaction) IsCompleted() bool {
	return t.completed
}
