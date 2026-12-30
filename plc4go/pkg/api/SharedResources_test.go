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

package plc4go

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

func poolWorkerGoroutines() int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	return strings.Count(string(buf), "spi/pool.(*worker).work")
}

func TestShutdownSharedResources(t *testing.T) {
	require.NoError(t, ShutdownSharedResources(t.Context()), "before any use")

	rtm := transactions.NewRequestTransactionManager(1, options.WithCustomLogger(zerolog.Nop()))
	run := func() error {
		ran := make(chan struct{})
		transaction := rtm.StartTransaction("test")
		transaction.Submit("test", func(_ context.Context, transaction transactions.RequestTransaction) {
			_ = transaction.EndRequest()
			close(ran)
		})
		select {
		case <-ran:
			return nil
		case <-time.After(10 * time.Second):
			return context.DeadlineExceeded
		}
	}
	require.NoError(t, run())
	assert.NotZero(t, poolWorkerGoroutines(), "the shared executor runs")

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			assert.NoError(t, ShutdownSharedResources(t.Context()))
		})
	}
	wg.Wait()
	assert.Zero(t, poolWorkerGoroutines(), "the shared executor still runs after the shutdown")

	// Not a dead library: the manager is still usable and starts the executor again.
	require.NoError(t, run())
	require.NoError(t, rtm.Close())
	require.NoError(t, ShutdownSharedResources(t.Context()), "waits for the stop the close started")
	assert.Zero(t, poolWorkerGoroutines())
}
