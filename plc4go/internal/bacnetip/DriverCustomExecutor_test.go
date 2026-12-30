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
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// recordingExecutor counts the operations and runs each on a goroutine of its own.
type recordingExecutor struct {
	submitted atomic.Int32
}

func (e *recordingExecutor) Submit(ctx context.Context, _ int32, runnable pool.Runnable) pool.CompletionFuture {
	e.submitted.Add(1)
	go runnable(ctx)
	return doneFuture{}
}
func (e *recordingExecutor) Start()          {}
func (e *recordingExecutor) Stop()           {}
func (e *recordingExecutor) Close() error    { return nil }
func (e *recordingExecutor) IsRunning() bool { return true }

type doneFuture struct{}

func (doneFuture) AwaitCompletion(context.Context) error { return nil }
func (doneFuture) Cancel(bool, error)                    {}

func TestNewDriver_passesACustomExecutorToItsTransactionManager(t *testing.T) {
	executor := &recordingExecutor{}
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()), transactions.WithCustomExecutor(executor)).(*Driver)
	t.Cleanup(func() {
		assert.NoError(t, driver.Close())
	})

	ended := make(chan error, 1)
	transaction := driver.tm.StartTransaction("test")
	transaction.Submit("test", func(_ context.Context, transaction transactions.RequestTransaction) {
		ended <- transaction.EndRequest()
	})
	require.Equal(t, int32(1), executor.submitted.Load(), "the operation did not go to the executor handed to the driver")
	select {
	case err := <-ended:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the operation never ran")
	}
}
