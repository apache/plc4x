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
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/rs/zerolog"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/tracer"
)

type PlcConnectionCache interface {
	GetConnection(ctx context.Context, connectionString string) (plc4go.PlcConnection, error)
	Close() error
}

func NewPlcConnectionCache(driverManager plc4go.PlcDriverManager, withConnectionCacheOptions ...WithConnectionCacheOption) PlcConnectionCache {
	var log zerolog.Logger
	if !config.TraceConnectionCache {
		log = zerolog.Nop()
	}
	maxLeaseTime := 5 * time.Second
	cc := &plcConnectionCache{
		driverManager: driverManager,
		maxLeaseTime:  maxLeaseTime,
		maxWaitTime:   maxLeaseTime * 5,
		cacheLock:     &sync.RWMutex{},
		connections:   make(map[string]*connectionContainer),
		tracer:        nil,
		log:           log,
		// _options:   _options, // TODO: we might want to migrate the connection cache options to proper options
	}
	for _, option := range withConnectionCacheOptions {
		option(cc)
	}
	return cc
}

type WithConnectionCacheOption func(plcConnectionCache *plcConnectionCache)

func WithMaxLeaseTime(maxLeaseTime time.Duration) WithConnectionCacheOption {
	return func(plcConnectionCache *plcConnectionCache) {
		plcConnectionCache.maxLeaseTime = maxLeaseTime
	}
}

func WithMaxWaitTime(maxWaitTime time.Duration) WithConnectionCacheOption {
	return func(plcConnectionCache *plcConnectionCache) {
		plcConnectionCache.maxWaitTime = maxWaitTime
	}
}

// WithMaxIdleTime discards cached connections that sat idle for longer than
// the given duration and re-establishes them on the next lease (0 = keep
// forever, the default). Use this against remotes that silently reap idle
// connections (half-open TCP): such a death is undetectable until the first
// write fails, so connections past this age are replaced proactively. As a
// side effect, connection slots on connection-limited remotes are freed
// between bursts instead of being parked indefinitely.
//
// Connections that report active subscription handles (see the drivers'
// subscription support, e.g. BACnet COV) are exempt from the TTL: their
// subscription state lives on the connection and would be silently destroyed
// by a reap, cutting off passive updates until the client re-subscribes.
func WithMaxIdleTime(maxIdleTime time.Duration) WithConnectionCacheOption {
	return func(plcConnectionCache *plcConnectionCache) {
		plcConnectionCache.maxIdleTime = maxIdleTime
	}
}

func WithTracer() WithConnectionCacheOption {
	return func(plcConnectionCache *plcConnectionCache) {
		plcConnectionCache.EnableTracer()
	}
}

// Deprecated: use WithCustomLogger
func WithLogger(logger zerolog.Logger) WithConnectionCacheOption {
	return WithCustomLogger(logger)
}

func WithCustomLogger(logger zerolog.Logger) WithConnectionCacheOption {
	return func(plcConnectionCache *plcConnectionCache) {
		plcConnectionCache.log = logger
	}
}

///////////////////////////////////////
///////////////////////////////////////
//
// Internal section
//

type plcConnectionCache struct {
	driverManager plc4go.PlcDriverManager

	// Maximum duration a connection can be used per lease.
	// If the connection is used for a longer time, it is forcefully removed from the client.
	maxLeaseTime time.Duration
	maxWaitTime  time.Duration
	// Maximum duration a connection may sit idle before being replaced on the
	// next lease (0 = keep forever). See WithMaxIdleTime.
	maxIdleTime time.Duration

	cacheLock   *sync.RWMutex
	connections map[string]*connectionContainer
	// closed is set by Close: GetConnection opens no connection any more. Guarded by cacheLock.
	closed bool
	// closeDone is closed once the first Close finished, so a concurrent Close waits for it.
	// Guarded by cacheLock.
	closeDone chan struct{}
	tracer    tracer.Tracer

	wg sync.WaitGroup // use to track spawned go routines

	log      zerolog.Logger
	_options []options.WithOption // Used to pass them downstream
}

func (c *plcConnectionCache) onConnectionEvent(event connectionEvent) {
	connectionContainerInstance := event.getConnectionContainer()
	if errorEvent, ok := event.(*connectionErrorEvent); ok {
		if c.tracer != nil {
			c.tracer.AddTrace("destroy-connection", errorEvent.getError().Error())
		}
		c.log.Debug().
			Str("connectionString", options.RedactConnectionString(connectionContainerInstance.connectionString)).
			Err(errorEvent.getError()).
			Msg("Connection reported an error event")
	}
}

//
// Internal section
//
///////////////////////////////////////
///////////////////////////////////////

func (c *plcConnectionCache) EnableTracer() {
	c.tracer = tracer.NewTracer(
		"cache",
		append(c._options, options.WithCustomLogger(c.log))...,
	)
}

func (c *plcConnectionCache) GetTracer() tracer.Tracer {
	return c.tracer
}

// errCacheClosed is what GetConnection returns once the cache is closed.
var errCacheClosed = errors.New("connection cache is closed")

func (c *plcConnectionCache) GetConnection(ctx context.Context, connectionString string) (plc4go.PlcConnection, error) {
	c.cacheLock.Lock()
	if c.closed {
		// Close waits for the goroutines started below; it must not miss a late one.
		c.cacheLock.Unlock()
		return nil, errCacheClosed
	}

	// If a connection for this connection string didn't exist yet, create a new container
	// and make that container connect.
	if _, ok := c.connections[connectionString]; !ok {
		if c.tracer != nil {
			c.tracer.AddTrace("get-connection", "create new cached connection")
		}
		c.log.Debug().Str("connectionString", options.RedactConnectionString(connectionString)).Msg("Create new cached connection")
		// Create a new connection container.
		cc := newConnectionContainer(c.log, c.driverManager, connectionString)
		cc.maxIdleTime = c.maxIdleTime
		// Register for connection events (Like connection closed or error).
		cc.addListener(c)
		// Store the new connection container in the cache of connections.
		c.connections[connectionString] = cc
		// Initialize the connection itself.
		c.wg.Go(func() {
			cc.connect(ctx)
		})
	}

	// Get the ConnectionContainer for this connection string.
	connection := c.connections[connectionString]

	// Release the lock again.
	c.cacheLock.Unlock()

	// Try to get a lease on this connection.
	var txId string
	if c.tracer != nil {
		txId = c.tracer.AddTransactionalStartTrace("get-connection", "lease")
	}
	connChan, errChan := connection.lease(ctx)
	maximumWaitTimeout := time.NewTimer(c.maxWaitTime)
	defer maximumWaitTimeout.Stop()
	select {
	case conn := <-connChan: // Wait till we get a lease.
		c.log.Debug().
			Str("connectionString", options.RedactConnectionString(connectionString)).
			Stringer("conn", conn).
			Msg("Successfully got lease to connection")
		if c.tracer != nil {
			c.tracer.AddTransactionalTrace(txId, "get-connection", "success")
		}
		if tie, ok := conn.connection.(spi.TransportInstanceExposer); ok {
			c.log.Trace().Msg("Resetting transport instance")
			tie.GetTransportInstance().Reset()
		}
		return conn, nil

	case err := <-errChan:
		return nil, errors.Wrap(err, "error while trying to get lease on connection")

	case <-ctx.Done(): // abort on context cancel
		// A lease may still have been delivered to the (buffered) channel after we've
		// given up. Without returning it, the connection would stay leased-to-nobody
		// (StateInUse) forever.
		connection.abandon(connChan)
		return nil, ctx.Err()

	case <-maximumWaitTimeout.C: // Timeout after the maximum waiting time.
		// In this case we need to withdraw the request and return a lease it got immediately
		connection.abandon(connChan)
		if c.tracer != nil {
			c.tracer.AddTransactionalTrace(txId, "get-connection", "timeout")
		}
		c.log.Debug().Str("connectionString", options.RedactConnectionString(connectionString)).Msg("Timeout while waiting for connection.")
		return nil, errors.New("timeout while waiting for connection")
	}
}

// Close closes every cached connection and makes GetConnection fail from now on. A connection
// nobody holds a lease on is closed right away, whether it is alive, dead or past its idle time;
// one that is leased out is closed once its lease comes back, or after the maximum wait time even
// when it does not. A lease given back later is closed, never reconnected. Connects under way are
// cancelled, and Close returns once they ended and their connections are closed. A Close
// running at the same time or later waits for the first one to finish.
func (c *plcConnectionCache) Close() error {
	c.log.Debug().Msg("Closing connection cache started.")
	c.log.Trace().Msg("Acquire lock")
	c.cacheLock.Lock()
	c.log.Trace().Msg("lock acquired")
	if c.closed {
		closeDone := c.closeDone
		c.cacheLock.Unlock()
		c.log.Debug().Msg("Connection cache already closed, waiting for the close to finish.")
		<-closeDone
		return nil
	}
	c.closed = true
	c.closeDone = make(chan struct{})
	defer close(c.closeDone)
	containers := make([]*connectionContainer, 0, len(c.connections))
	for _, connectionContainer := range c.connections {
		containers = append(containers, connectionContainer)
	}
	c.cacheLock.Unlock()

	var wg sync.WaitGroup
	for _, connectionContainer := range containers {
		wg.Go(func() {
			defer func() {
				if err := recover(); err != nil {
					c.log.Error().
						Str("stack", string(debug.Stack())).
						Interface("err", err).
						Msg("panic-ed")
				}
			}()
			c.log.Trace().Interface("connectionContainer", connectionContainer).Msg("Closing connection")
			connectionContainer.close(c.maxWaitTime)
		})
	}
	wg.Wait()
	// The initial connects of the containers.
	c.wg.Wait()
	c.log.Debug().Msg("Closing connection cache finished.")
	return nil
}

func (c *plcConnectionCache) String() string {
	var redactedConnections map[string]*connectionContainer
	if c.cacheLock != nil {
		c.cacheLock.RLock()
	}
	if c.connections != nil {
		redactedConnections = make(map[string]*connectionContainer, len(c.connections))
		for k, v := range c.connections {
			redactedConnections[options.RedactConnectionString(k)] = v
		}
	}
	if c.cacheLock != nil {
		c.cacheLock.RUnlock()
	}
	return fmt.Sprintf("plcConnectionCache{driverManager: %s, maxLeaseTime: %s, maxWaitTime: %s, connections: %s, tracer: %s}", c.driverManager, c.maxLeaseTime, c.maxWaitTime, redactedConnections, c.tracer)
}
