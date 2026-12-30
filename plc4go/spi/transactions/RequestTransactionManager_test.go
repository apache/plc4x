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
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/pool"
)

// The package's init starts the shared executor and nothing else. It also started a goroutine that caught SIGINT and
// SIGTERM to stop the executor: that turned off their default action, so a program using plc4go no longer ended on
// Ctrl-C or on its service manager's SIGTERM, and the goroutine started the os/signal loop at some point after init,
// which goroutine leak checks in driver tests then counted as a leak.
func Test_init_startsNoSignalHandler(t *testing.T) {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	assert.NotContains(t, string(buf), "created by github.com/apache/plc4x/plc4go/spi/transactions.init")
}

func TestNewRequestTransactionManager(t *testing.T) {
	type args struct {
		numberOfConcurrentRequests       int
		requestTransactionManagerOptions []options.WithOption
	}
	tests := []struct {
		name       string
		args       args
		setup      func(t *testing.T, args *args)
		wantAssert func(*testing.T, RequestTransactionManager) bool
	}{
		{
			name: "just create one",
			wantAssert: func(t *testing.T, rtm RequestTransactionManager) bool {
				require.IsType(t, &requestTransactionManager{}, rtm)
				rtmi := rtm.(*requestTransactionManager)
				assert.NotNil(t, rtm)
				assert.NotNil(t, rtmi.executor)
				assert.Same(t, rtmi.executor, sharedExecutorInstance)
				assert.NotNil(t, rtmi.workLog)
				assert.NotNil(t, rtmi.ctx)
				assert.NotNil(t, rtmi.cancelCtx)
				return true
			},
		},
		{
			name: "just create one with option",
			args: args{
				numberOfConcurrentRequests: 2,
				requestTransactionManagerOptions: []options.WithOption{
					WithCustomExecutor(sharedExecutorInstance),
				},
			},
			wantAssert: func(t *testing.T, rtm RequestTransactionManager) bool {
				require.IsType(t, &requestTransactionManager{}, rtm)
				rtmi := rtm.(*requestTransactionManager)
				assert.NotNil(t, rtm)
				assert.NotNil(t, rtmi.executor)
				assert.Same(t, rtmi.executor, sharedExecutorInstance)
				assert.NotNil(t, rtmi.workLog)
				assert.NotNil(t, rtmi.ctx)
				assert.NotNil(t, rtmi.cancelCtx)
				assert.Equal(t, 2, rtmi.numberOfConcurrentRequests)
				return true
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.args)
			}
			got := NewRequestTransactionManager(tt.args.numberOfConcurrentRequests, tt.args.requestTransactionManagerOptions...)
			if !assert.True(t, tt.wantAssert(t, got)) {
				t.Errorf("NewRequestTransactionManager() = %v", got)
			}
		})
	}
}

func TestWithCustomExecutor(t *testing.T) {
	type args struct {
		executor pool.Executor
	}
	tests := []struct {
		name string
		args args
		want options.WithOption
	}{
		{
			name: "with a option",
			args: args{
				executor: sharedExecutorInstance,
			},
			want: WithCustomExecutor(sharedExecutorInstance),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			customExecutor := WithCustomExecutor(tt.args.executor)
			assert.NotNil(t, customExecutor)
		})
	}
}

func Test_requestTransactionManager_SetNumberOfConcurrentRequests(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	type args struct {
		numberOfConcurrentRequests int
	}
	tests := []struct {
		name   string
		fields fields
		args   args
	}{
		{
			name: "set a number",
		},
		{
			name: "set a number on running requests",
			fields: fields{
				runningRequests: []*requestTransaction{
					{}, // empty one is sufficient
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
			}
			r.SetNumberOfConcurrentRequests(tt.args.numberOfConcurrentRequests)
		})
	}
}

func Test_requestTransactionManager_StartTransaction(t *testing.T) {
	type fields struct {
		runningRequests                     []*requestTransaction
		numberOfConcurrentRequests          int
		currentTransactionId                int32
		workLog                             list.List
		executor                            pool.Executor
		traceTransactionManagerTransactions bool
	}
	tests := []struct {
		name        string
		fields      fields
		setup       func(t *testing.T, fields *fields)
		manipulator func(t *testing.T, manager *requestTransactionManager)
		wantAssert  func(t *testing.T, requestTransaction RequestTransaction) bool
	}{
		{
			name: "start one",
			setup: func(t *testing.T, fields *fields) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
			wantAssert: func(t *testing.T, requestTransaction RequestTransaction) bool {
				assert.False(t, requestTransaction.IsCompleted())
				return true
			},
		},
		{
			name: "start one in shutdown",
			setup: func(t *testing.T, fields *fields) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
			manipulator: func(t *testing.T, manager *requestTransactionManager) {
				manager.shutdown.Store(true)
			},
			wantAssert: func(t *testing.T, requestTransaction RequestTransaction) bool {
				assert.True(t, requestTransaction.IsCompleted())
				assert.Error(t, requestTransaction.AwaitCompletion(t.Context()))
				return true
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields)
			}
			r := &requestTransactionManager{
				runningRequests:                     tt.fields.runningRequests,
				numberOfConcurrentRequests:          tt.fields.numberOfConcurrentRequests,
				currentTransactionId:                tt.fields.currentTransactionId,
				workLog:                             tt.fields.workLog,
				executor:                            tt.fields.executor,
				traceTransactionManagerTransactions: tt.fields.traceTransactionManagerTransactions,
				log:                                 produceTestingLogger(t),
			}
			if tt.manipulator != nil {
				tt.manipulator(t, r)
			}
			if got := r.StartTransaction("defaultTransation"); !assert.True(t, tt.wantAssert(t, got)) {
				t.Errorf("StartTransaction() = %v", got)
			}
		})
	}
}

func Test_requestTransactionManager_endRequest(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	type args struct {
		transaction *requestTransaction
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		setup   func(t *testing.T, fields *fields, args *args)
		wantErr bool
	}{
		{
			name: "end request with unknown transaction",
			args: args{
				transaction: &requestTransaction{},
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
			wantErr: true,
		},
		{
			name: "end request",
			args: args{
				transaction: &requestTransaction{},
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
			fields: fields{
				runningRequests: []*requestTransaction{
					{},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
			}
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
			}
			if err := r.endRequest(tt.args.transaction); (err != nil) != tt.wantErr {
				t.Errorf("endRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_requestTransactionManager_failRequest(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	type args struct {
		transaction *requestTransaction
		err         error
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		setup   func(t *testing.T, fields *fields, args *args)
		wantErr bool
	}{
		{
			name: "fail a request",
			args: args{
				transaction: &requestTransaction{},
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))

				completionFutureMock := NewMockCompletionFuture(t)
				expect := completionFutureMock.EXPECT()
				expect.Cancel(true, nil).Return()
				var completionFuture pool.CompletionFuture = completionFutureMock
				args.transaction.completionFuture.Store(&completionFuture)
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
			}
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
				log:                        produceTestingLogger(t),
			}
			if err := r.failRequest(tt.args.transaction, tt.args.err); (err != nil) != tt.wantErr {
				t.Errorf("failRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_requestTransactionManager_getNumberOfActiveRequests(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	tests := []struct {
		name   string
		fields fields
		want   int
	}{
		{
			name: "get em",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
			}
			if got := r.getNumberOfActiveRequests(); got != tt.want {
				t.Errorf("getNumberOfActiveRequests() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_requestTransactionManager_processWorklog(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	tests := []struct {
		name   string
		fields fields
		setup  func(t *testing.T, fields *fields)
	}{
		{
			name: "process nothing",
		},
		{
			name: "process one",
			fields: fields{
				numberOfConcurrentRequests: 100,
				workLog: func() list.List {
					l := list.New()
					l.PushBack(&requestTransaction{})
					return *l
				}(),
				executor: sharedExecutorInstance,
			},
			setup: func(t *testing.T, fields *fields) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
		},
		{
			name: "process two",
			fields: fields{
				numberOfConcurrentRequests: 100,
				workLog: func() list.List {
					l := list.New()
					var completionFuture pool.CompletionFuture = NewMockCompletionFuture(t)
					r1 := &requestTransaction{
						transactionId: 1,
					}
					r1.completionFuture.Store(&completionFuture)
					l.PushBack(r1)
					r2 := &requestTransaction{
						transactionId: 2,
					}
					r2.completionFuture.Store(&completionFuture)
					l.PushBack(r2)
					return *l
				}(),
				executor: sharedExecutorInstance,
			},
			setup: func(t *testing.T, fields *fields) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields)
			}
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
			}
			r.processWorklog()
		})
	}
}

func Test_requestTransactionManager_submitTransaction(t *testing.T) {
	type fields struct {
		runningRequests            []*requestTransaction
		numberOfConcurrentRequests int
		currentTransactionId       int32
		workLog                    list.List
		executor                   pool.Executor
	}
	type args struct {
		handle *requestTransaction
	}
	tests := []struct {
		name   string
		fields fields
		args   args
		setup  func(t *testing.T, fields *fields, args *args)
	}{
		{
			name: "submit it",
			args: args{
				handle: &requestTransaction{
					operation: func(context.Context) {
						// doesn't matter
					},
				},
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				fields.executor = pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
			}
			r := &requestTransactionManager{
				runningRequests:            tt.fields.runningRequests,
				numberOfConcurrentRequests: tt.fields.numberOfConcurrentRequests,
				currentTransactionId:       tt.fields.currentTransactionId,
				workLog:                    tt.fields.workLog,
				executor:                   tt.fields.executor,
			}
			r.submitTransaction(tt.args.handle)
		})
	}
}

func Test_requestTransactionManager_submitTransaction_startsInSubmissionOrder(t *testing.T) {
	executor := pool.NewFixedSizeExecutor(10, 10, options.WithCustomLogger(produceTestingLogger(t)))
	executor.Start()
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)), WithCustomExecutor(executor))
	t.Cleanup(func() {
		assert.NoError(t, rtm.Close())
	})

	// The first transaction occupies the only slot until released, so the two others are bound to queue up.
	release := make(chan struct{})
	var startOrderMutex sync.Mutex
	var startOrder []string
	var allDone sync.WaitGroup
	allDone.Add(3)
	for _, transactionInfo := range []string{"first", "second", "third"} {
		transaction := rtm.StartTransaction(transactionInfo)
		transaction.Submit(transactionInfo, func(_ context.Context, transaction RequestTransaction) {
			defer allDone.Done()
			startOrderMutex.Lock()
			startOrder = append(startOrder, transactionInfo)
			startOrderMutex.Unlock()
			<-release
			assert.NoError(t, transaction.EndRequest())
		})
	}
	close(release)
	allDone.Wait()

	startOrderMutex.Lock()
	defer startOrderMutex.Unlock()
	assert.Equal(t, []string{"first", "second", "third"}, startOrder, "transactions should start in submission order")
}

func Test_requestTransactionManager_Close(t *testing.T) {
	type fields struct {
		runningRequests                     []*requestTransaction
		numberOfConcurrentRequests          int
		currentTransactionId                int32
		workLog                             list.List
		executor                            pool.Executor
		ctx                                 context.Context
		cancelCtx                           context.CancelFunc
		traceTransactionManagerTransactions bool
	}
	tests := []struct {
		name    string
		fields  fields
		setup   func(t *testing.T, fields *fields)
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "close it",
			setup: func(t *testing.T, fields *fields) {
				fields.ctx, fields.cancelCtx = context.WithCancel(t.Context())
				// No Close expectation: the executor belongs to whoever handed it over, so
				// closing the manager has to leave it running. The mock fails the test if it
				// is closed anyway.
				fields.executor = NewMockExecutor(t)
			},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields)
			}
			r := &requestTransactionManager{
				runningRequests:                     tt.fields.runningRequests,
				numberOfConcurrentRequests:          tt.fields.numberOfConcurrentRequests,
				currentTransactionId:                tt.fields.currentTransactionId,
				workLog:                             tt.fields.workLog,
				executor:                            tt.fields.executor,
				traceTransactionManagerTransactions: tt.fields.traceTransactionManagerTransactions,
				ctx:                                 tt.fields.ctx,
				cancelCtx:                           tt.fields.cancelCtx,
				log:                                 produceTestingLogger(t),
			}
			tt.wantErr(t, r.Close(), fmt.Sprintf("Close()"))
		})
	}
}

func Test_requestTransactionManager_CloseGraceful(t *testing.T) {
	type fields struct {
		runningRequests                     []*requestTransaction
		numberOfConcurrentRequests          int
		currentTransactionId                int32
		workLog                             list.List
		executor                            pool.Executor
		ctx                                 context.Context
		cancelCtx                           context.CancelFunc
		traceTransactionManagerTransactions bool
	}
	type args struct {
		timeout time.Duration
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		setup   func(t *testing.T, fields *fields)
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "close it",
			setup: func(t *testing.T, fields *fields) {
				fields.ctx, fields.cancelCtx = context.WithCancel(t.Context())
				// No Close expectation: the executor belongs to whoever handed it over, so
				// closing the manager has to leave it running. The mock fails the test if it
				// is closed anyway.
				fields.executor = NewMockExecutor(t)
			},
			wantErr: assert.NoError,
		},
		{
			name: "close it with timeout",
			args: args{
				timeout: 20 * time.Millisecond,
			},
			setup: func(t *testing.T, fields *fields) {
				fields.ctx, fields.cancelCtx = context.WithCancel(t.Context())
				// No Close expectation: the executor belongs to whoever handed it over, so
				// closing the manager has to leave it running. The mock fails the test if it
				// is closed anyway.
				fields.executor = NewMockExecutor(t)
			},
			wantErr: assert.NoError,
		},
		{
			name: "close it with timeout fires",
			fields: fields{
				runningRequests: []*requestTransaction{
					{},
				},
			},
			args: args{
				timeout: 20 * time.Millisecond,
			},
			setup: func(t *testing.T, fields *fields) {
				fields.ctx, fields.cancelCtx = context.WithCancel(t.Context())
				// No Close expectation: the executor belongs to whoever handed it over, so
				// closing the manager has to leave it running. The mock fails the test if it
				// is closed anyway.
				fields.executor = NewMockExecutor(t)
			},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields)
			}
			r := &requestTransactionManager{
				runningRequests:                     tt.fields.runningRequests,
				numberOfConcurrentRequests:          tt.fields.numberOfConcurrentRequests,
				currentTransactionId:                tt.fields.currentTransactionId,
				workLog:                             tt.fields.workLog,
				executor:                            tt.fields.executor,
				traceTransactionManagerTransactions: tt.fields.traceTransactionManagerTransactions,
				ctx:                                 tt.fields.ctx,
				cancelCtx:                           tt.fields.cancelCtx,
				log:                                 produceTestingLogger(t),
			}
			tt.wantErr(t, r.CloseGraceful(tt.args.timeout), fmt.Sprintf("CloseGraceful(%v)", tt.args.timeout))
		})
	}
}

func Test_requestTransactionManager_String(t *testing.T) {
	type fields struct {
		runningRequests                     []*requestTransaction
		numberOfConcurrentRequests          int
		currentTransactionId                int32
		workLog                             list.List
		executor                            pool.Executor
		traceTransactionManagerTransactions bool
	}
	tests := []struct {
		name   string
		fields fields
		want   string
	}{
		{
			name: "string it",
			fields: fields{
				runningRequests: []*requestTransaction{
					{
						transactionId: 2,
					},
				},
				numberOfConcurrentRequests: 3,
				currentTransactionId:       4,
				workLog: func() list.List {
					v := list.List{}
					v.PushBack(nil)
					return v
				}(),
				executor:                            pool.NewFixedSizeExecutor(1, 1, options.WithExecutorOptionName(t.Name())),
				traceTransactionManagerTransactions: true,
			},
			want: `
╔═requestTransactionManager═════════════════════════════════════════════════════════════════════════════════════════╗
║╔═runningRequests/value/requestTransaction╗╔═numberOfConcurrentRequests╗╔═currentTransactionId╗                    ║
║║      ╔═transactionId╗╔═completed╗       ║║   0x0000000000000003 3    ║║    0x00000004 4     ║                    ║
║║      ║ 0x00000002 2 ║║ b0 false ║       ║╚═══════════════════════════╝╚═════════════════════╝                    ║
║║      ╚══════════════╝╚══════════╝       ║                                                                        ║
║╚═════════════════════════════════════════╝                                                                        ║
║╔═executor/executor════════════════════════════════════════════════════════════════════════════════════╗╔═shutdown╗║
║║╔═name════════════════════════════════╗╔═running╗╔═shutdown╗                                          ║║b0 false ║║
║║║Test_requestTransactionManager_String║║b0 false║║b0 false ║                                          ║╚═════════╝║
║║╚═════════════════════════════════════╝╚════════╝╚═════════╝                                          ║           ║
║║╔═worker/value/worker════════════════════════════════════════════════════════════════════════════════╗║           ║
║║║╔═id═══════════════════════════════════════════╗╔═lastReceived════════════════╗╔═running╗╔═shutdown╗║║           ║
║║║║Test_requestTransactionManager_String-worker-0║║0001-01-01 00:00:00 +0000 UTC║║b0 false║║b0 false ║║║           ║
║║║╚══════════════════════════════════════════════╝╚═════════════════════════════╝╚════════╝╚═════════╝║║           ║
║║║╔═interrupted╗╔═interrupter╗                                                                        ║║           ║
║║║║  b0 false  ║║0 element(s)║                                                                        ║║           ║
║║║╚════════════╝╚════════════╝                                                                        ║║           ║
║║╚════════════════════════════════════════════════════════════════════════════════════════════════════╝║           ║
║║╔═workerNumber╗╔═workItems══╗╔═traceWorkers╗╔═ctx═════════════════════════╗                           ║           ║
║║║0x00000000 0 ║║0 element(s)║║  b0 false   ║║context.Background.WithCancel║                           ║           ║
║║╚═════════════╝╚════════════╝╚═════════════╝╚═════════════════════════════╝                           ║           ║
║╚══════════════════════════════════════════════════════════════════════════════════════════════════════╝           ║
║╔═traceTransactionManagerTransactions╗                                                                             ║
║║              b1 true               ║                                                                             ║
║╚════════════════════════════════════╝                                                                             ║
╚═══════════════════════════════════════════════════════════════════════════════════════════════════════════════════╝`[1:],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &requestTransactionManager{
				runningRequests:                     tt.fields.runningRequests,
				numberOfConcurrentRequests:          tt.fields.numberOfConcurrentRequests,
				currentTransactionId:                tt.fields.currentTransactionId,
				workLog:                             tt.fields.workLog,
				executor:                            tt.fields.executor,
				traceTransactionManagerTransactions: tt.fields.traceTransactionManagerTransactions,
				log:                                 produceTestingLogger(t),
			}
			assert.Equalf(t, tt.want, r.String(), "String()")
		})
	}
}

func Test_requestTransactionManager_Close_leavesACallerSuppliedExecutorAlone(t *testing.T) {
	executor := pool.NewFixedSizeExecutor(1, 10, options.WithCustomLogger(produceTestingLogger(t)))
	executor.Start()
	t.Cleanup(executor.Stop)

	// Two managers on one executor is the shape that makes this matter: a driver which bounds the
	// wire per connection - modbus does - builds a manager per connection, and every one of them
	// is handed the same executor. Closing the first connection must not take the executor down
	// with it, or every connection opened after it silently never sends anything again.
	first := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)), WithCustomExecutor(executor))
	second := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)), WithCustomExecutor(executor))

	require.NoError(t, first.Close())
	assert.True(t, executor.IsRunning(), "closing a manager must not stop an executor it was handed")

	ran := make(chan struct{})
	transaction := second.StartTransaction("after the first manager closed")
	transaction.Submit("after the first manager closed", func(_ context.Context, transaction RequestTransaction) {
		defer close(ran)
		assert.NoError(t, transaction.EndRequest())
	})
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Error("the second manager never got its transaction run")
	}
	assert.NoError(t, second.Close())
}

func Test_requestTransactionManager_endRequest_unknownTransactionLeavesTheManagerUsable(t *testing.T) {
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))

	// A transaction still on the wire when its manager closes - a connection closed or invalidated with a
	// request in flight - ends afterwards, when its reply, its timeout or the disconnect comes in. Close has
	// forgotten it by then, so ending it reports an unknown transaction; it must not leave the manager
	// locked, or the next Close, the connection's own included, never returns.
	running := make(chan RequestTransaction)
	transaction := rtm.StartTransaction("in flight while the manager closes")
	transaction.Submit("in flight while the manager closes", func(_ context.Context, transaction RequestTransaction) {
		running <- transaction
	})
	var inFlight RequestTransaction
	select {
	case inFlight = <-running:
	case <-time.After(5 * time.Second):
		t.Fatal("the transaction never ran")
	}
	require.NoError(t, rtm.Close())
	assert.Error(t, inFlight.EndRequest(), "the manager closed, so the transaction is unknown to it")

	closed := make(chan error, 1)
	go func() {
		closed <- rtm.Close()
	}()
	select {
	case err := <-closed:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("ending an unknown transaction left the manager locked")
	}
}

func Test_requestTransactionManager_Close_failsTheQueuedTransactions(t *testing.T) {
	rtm := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))

	// The first transaction holds the only slot - a request on the wire that is never answered - so the second
	// one queues behind it. Closing the manager starts neither of them again: the queued one must not wait
	// out its caller's context for a slot that never comes.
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
		t.Error("the queued transaction ran after the manager closed")
	})

	require.NoError(t, rtm.Close())

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := time.Now()
	err := queued.AwaitCompletion(ctx)
	assert.ErrorContains(t, err, "shutdown")
	assert.Less(t, time.Since(started), time.Second, "the queued transaction waited for its context instead of failing")
	assert.True(t, queued.IsCompleted())
}
