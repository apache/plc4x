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

package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// fakeConnection is a cached connection that counts how often it was closed. Its liveness is
// set by the test; unimplemented methods panic through the nil embedded interface.
type fakeConnection struct {
	tracedPlcConnection
	alive  atomic.Bool
	closes atomic.Int32
	// closing, when set, holds Close until the test closes it.
	closing chan struct{}
}

func (f *fakeConnection) IsConnected() bool    { return f.alive.Load() }
func (f *fakeConnection) IsTraceEnabled() bool { return false }
func (f *fakeConnection) String() string       { return "fakeConnection" }
func (f *fakeConnection) Invalidate()          { f.alive.Store(false) }
func (f *fakeConnection) Close() error {
	if f.closing != nil {
		<-f.closing
	}
	f.closes.Add(1)
	f.alive.Store(false)
	return nil
}
func (f *fakeConnection) Ping(context.Context) error {
	if !f.alive.Load() {
		return errors.New("not connected")
	}
	return nil
}

// fakeDriverManager hands out fakeConnections and remembers them. connect, when set, runs
// before a connection is handed out; its error fails the connect.
type fakeDriverManager struct {
	plc4go.PlcDriverManager
	connect func(ctx context.Context) error

	mu          sync.Mutex
	connections []*fakeConnection
}

func (m *fakeDriverManager) GetConnection(ctx context.Context, _ string) (plc4go.PlcConnection, error) {
	if m.connect != nil {
		if err := m.connect(ctx); err != nil {
			return nil, err
		}
	}
	connection := &fakeConnection{}
	connection.alive.Store(true)
	m.mu.Lock()
	m.connections = append(m.connections, connection)
	m.mu.Unlock()
	return connection, nil
}

func (m *fakeDriverManager) opened() []*fakeConnection {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*fakeConnection(nil), m.connections...)
}

func newFakeCache(t *testing.T, manager *fakeDriverManager, cacheOptions ...WithConnectionCacheOption) PlcConnectionCache {
	return NewPlcConnectionCache(manager, append([]WithConnectionCacheOption{WithCustomLogger(testutils.ProduceTestingLogger(t))}, cacheOptions...)...)
}

// Close leased the idle connection before closing it, but a container that was already marked
// closed refused to lease a connection that was dead or past its idle time, so Close skipped it
// and left it open.
func Test_plcConnectionCache_Close_closesIdleConnections(t *testing.T) {
	tests := []struct {
		name         string
		maxIdleTime  time.Duration
		beforeClose  func(connection *fakeConnection)
		cacheOptions []WithConnectionCacheOption
	}{
		{name: "alive"},
		{name: "dead", beforeClose: func(connection *fakeConnection) { connection.alive.Store(false) }},
		{name: "idle expired", maxIdleTime: time.Millisecond, beforeClose: func(*fakeConnection) { time.Sleep(20 * time.Millisecond) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := &fakeDriverManager{}
			cache := newFakeCache(t, manager, WithMaxIdleTime(tt.maxIdleTime))
			lease, err := cache.GetConnection(t.Context(), "fake://a")
			require.NoError(t, err)
			require.NoError(t, lease.Close())
			opened := manager.opened()
			require.Len(t, opened, 1)
			if tt.beforeClose != nil {
				tt.beforeClose(opened[0])
			}

			require.NoError(t, cache.Close())

			assert.Equal(t, int32(1), opened[0].closes.Load(), "the cached connection must be closed exactly once")
			assert.Len(t, manager.opened(), 1, "Close must not open a connection")
		})
	}
}

// A lease that came back after Close cut its connection failed its ping and was reconnected:
// the new connection stayed open after the cache was closed. GetConnection after Close opened
// new connections as well.
func Test_plcConnectionCache_noConnectionAfterClose(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(50*time.Millisecond))
	lease, err := cache.GetConnection(t.Context(), "fake://a")
	require.NoError(t, err)

	require.NoError(t, cache.Close()) // the lease is still out: closed after the maximum wait
	opened := manager.opened()
	require.Len(t, opened, 1)
	assert.Equal(t, int32(1), opened[0].closes.Load())

	assert.NoError(t, lease.Close())
	_, err = cache.GetConnection(t.Context(), "fake://a")
	assert.ErrorIs(t, err, errCacheClosed)
	_, err = cache.GetConnection(t.Context(), "fake://b")
	assert.ErrorIs(t, err, errCacheClosed)

	assert.Len(t, manager.opened(), 1, "no connection may be opened after Close")
	assert.Equal(t, int32(1), opened[0].closes.Load(), "the connection must be closed once")
}

// A lease given back in time to a closing cache gets its connection closed, not handed to the
// next waiter or kept idle.
func Test_plcConnectionCache_Close_waitsForTheLease(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
	lease, err := cache.GetConnection(t.Context(), "fake://a")
	require.NoError(t, err)

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		assert.NoError(t, cache.Close())
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a lease was out")
	case <-time.After(100 * time.Millisecond):
	}
	assert.Zero(t, manager.opened()[0].closes.Load(), "the connection was closed under the lease holder")

	require.NoError(t, lease.Close())
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the lease came back")
	}
	assert.Equal(t, int32(1), manager.opened()[0].closes.Load())
	assert.Len(t, manager.opened(), 1)
}

// Close woke up as soon as the lease came back, while the lease holder was still closing the
// connection, and so returned with the connection still open.
func Test_plcConnectionCache_Close_waitsUntilTheReturnedConnectionIsClosed(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
	lease, err := cache.GetConnection(t.Context(), "fake://a")
	require.NoError(t, err)
	connection := manager.opened()[0]
	connection.closing = make(chan struct{})

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		assert.NoError(t, cache.Close())
	}()
	time.Sleep(50 * time.Millisecond) // let Close start waiting for the lease
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		assert.NoError(t, lease.Close())
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while the connection was still being closed")
	case <-time.After(100 * time.Millisecond):
	}
	close(connection.closing)
	<-returned
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the connection was closed")
	}
	assert.Equal(t, int32(1), connection.closes.Load())
}

// A second Close returned at once while the first one was still waiting for a lease to come
// back, so its caller went on with the connection still open.
func Test_plcConnectionCache_Close_concurrentCloseWaitsForTheFirst(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
	lease, err := cache.GetConnection(t.Context(), "fake://a")
	require.NoError(t, err)

	first := make(chan struct{})
	go func() {
		defer close(first)
		assert.NoError(t, cache.Close())
	}()
	time.Sleep(50 * time.Millisecond) // let the first Close start waiting for the lease
	second := make(chan struct{})
	go func() {
		defer close(second)
		assert.NoError(t, cache.Close())
	}()
	select {
	case <-second:
		t.Fatal("the second Close returned while the connection was still open")
	case <-time.After(100 * time.Millisecond):
	}

	require.NoError(t, lease.Close())
	for _, done := range []chan struct{}{first, second} {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not return after the lease came back")
		}
	}
	assert.Equal(t, int32(1), manager.opened()[0].closes.Load())
}

// A connect that was still under way when Close gave up waiting for it finished later, and its
// connection then stayed open in the closed cache.
func Test_plcConnectionCache_Close_closesTheConnectionOfAConnectUnderWay(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	manager := &fakeDriverManager{connect: func(context.Context) error {
		close(entered)
		<-release // a driver that does not watch the context
		return nil
	}}
	cache := newFakeCache(t, manager, WithMaxWaitTime(50*time.Millisecond))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := cache.GetConnection(ctx, "fake://a")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	<-entered

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		assert.NoError(t, cache.Close())
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a connect was under way")
	case <-time.After(200 * time.Millisecond): // past the maximum wait time
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the connect ended")
	}
	opened := manager.opened()
	require.Len(t, opened, 1)
	assert.Equal(t, int32(1), opened[0].closes.Load(), "the late connection must be closed")
}

// Close waited the maximum wait time for a connect under way and then left it running, on the
// context of the caller that started it.
func Test_plcConnectionCache_Close_cancelsAConnectUnderWay(t *testing.T) {
	entered := make(chan struct{})
	manager := &fakeDriverManager{connect: func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}}
	cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
	leaseErr := make(chan error, 1)
	go func() {
		_, err := cache.GetConnection(context.Background(), "fake://a")
		leaseErr <- err
	}()
	<-entered

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		assert.NoError(t, cache.Close())
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not cancel the connect under way")
	}
	select {
	case err := <-leaseErr:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting GetConnection got no answer")
	}
	assert.Empty(t, manager.opened())
}

// A failed connect answered a waiting request whose caller had given up only by chance: the
// select between the send and the caller's done context picked either, and an unanswered
// request kept the goroutine draining it waiting forever.
func Test_connectionContainer_failedConnectAnswersGivenUpWaiters(t *testing.T) {
	manager := &fakeDriverManager{connect: func(context.Context) error { return errors.New("nope") }}
	for range 50 {
		c := newConnectionContainer(testutils.ProduceTestingLogger(t), manager, "fake://a")
		ctx, cancel := context.WithCancel(t.Context())
		_, errChan := c.lease(ctx) // StateInitialized: queued
		cancel()
		c.connect(t.Context())
		select {
		case err := <-errChan:
			assert.Error(t, err)
		default:
			t.Fatal("a waiting request got no answer from the failed connect")
		}
	}
}

// A lease request abandoned on timeout stayed in the queue, with a goroutine waiting for its
// answer until the connection was given back.
func Test_plcConnectionCache_abandonedRequestLeavesTheQueue(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
	t.Cleanup(func() { assert.NoError(t, cache.Close()) })
	lease, err := cache.GetConnection(t.Context(), "fake://a")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err = cache.GetConnection(ctx, "fake://a")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	container := cache.(*plcConnectionCache).connections["fake://a"]
	container.lock.RLock()
	assert.Empty(t, container.queue, "the abandoned request must leave the queue")
	container.lock.RUnlock()

	require.NoError(t, lease.Close())
	container.lock.RLock()
	assert.Equal(t, StateIdle, container.state)
	container.lock.RUnlock()
}

// Every connection the cache opened is closed once Close returned, also while clients lease,
// invalidate and give back connections concurrently.
func Test_plcConnectionCache_Close_closesEverythingUnderLoad(t *testing.T) {
	manager := &fakeDriverManager{}
	cache := newFakeCache(t, manager, WithMaxWaitTime(50*time.Millisecond))
	stop := make(chan struct{})
	var clients sync.WaitGroup
	for i := range 8 {
		clients.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				lease, err := cache.GetConnection(ctx, []string{"fake://a", "fake://b"}[i%2])
				cancel()
				if errors.Is(err, errCacheClosed) {
					return
				}
				if err != nil {
					continue
				}
				if i%3 == 0 {
					lease.(*plcConnectionLease).Invalidate()
				}
				_ = lease.Close()
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, cache.Close())
	close(stop)
	clients.Wait()

	opened := manager.opened()
	require.NotEmpty(t, opened)
	for i, connection := range opened {
		assert.Positive(t, connection.closes.Load(), "connection %d is still open", i)
	}
}

// Close gave up waiting for a lease at the maximum wait time while the lease holder had already
// taken the connection back and was still closing it, and so returned with the connection open.
func Test_plcConnectionCache_Close_waitsForAReturnInFlightAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := &fakeDriverManager{}
		cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
		lease, err := cache.GetConnection(t.Context(), "fake://a")
		require.NoError(t, err)
		connection := manager.opened()[0]
		connection.closing = make(chan struct{})

		closed := make(chan struct{})
		go func() {
			defer close(closed)
			assert.NoError(t, cache.Close())
		}()
		synctest.Wait() // Close waits for the lease
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			assert.NoError(t, lease.Close())
		}()
		synctest.Wait() // the lease holder is closing the connection
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned while the returned connection was still being closed")
		default:
		}

		close(connection.closing)
		<-returned
		<-closed
		assert.Equal(t, int32(1), connection.closes.Load())
	})
}

// The reconnect for a lease given back invalid ran on the lease holder's goroutine, outside the
// container's tracking: Close returned at the maximum wait time while it was still under way.
func Test_plcConnectionCache_Close_waitsForTheReconnectOfAnInvalidReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := &fakeDriverManager{}
		cache := newFakeCache(t, manager, WithMaxWaitTime(time.Minute))
		lease, err := cache.GetConnection(t.Context(), "fake://a")
		require.NoError(t, err)
		stale := manager.opened()[0]
		stale.closing = make(chan struct{})
		manager.connect = func(ctx context.Context) error { return ctx.Err() }

		lease.(*plcConnectionLease).Invalidate()
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			_ = lease.Close()
		}()
		synctest.Wait() // the lease holder closes the stale connection before reconnecting
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			assert.NoError(t, cache.Close())
		}()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned while the reconnect of an invalid lease was under way")
		default:
		}

		close(stale.closing)
		<-returned
		<-closed
		assert.Equal(t, int32(1), stale.closes.Load())
		assert.Len(t, manager.opened(), 1, "Close cancels the reconnect: no connection may be opened")
	})
}
