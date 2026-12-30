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

package opcua

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/tracer"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

//go:generate go tool plc4xGenerator -type=Connection
type Connection struct {
	_default.DefaultConnection

	messageCodec *MessageCodec
	subscribers  []*Subscriber

	configuration Configuration `stringer:"true"`
	driverContext DriverContext `stringer:"true"`

	channel *SecureChannel

	connectEvent      chan struct{}
	connectTimeout    time.Duration // TODO: do we need to have that in general, where to get that from
	disconnectEvent   chan struct{}
	disconnectTimeout time.Duration // TODO: do we need to have that in general, where to get that from

	connectionId string
	tracer       tracer.Tracer

	wg sync.WaitGroup // use to track spawned go routines
	// requests guards closing: reads and writes start their goroutines on wg only while the
	// connection is not closing, so that Close waits for the ones started.
	requests sync.RWMutex `ignore:"true"`
	closing  bool         `ignore:"true"`

	log      zerolog.Logger       `ignore:"true"`
	_options []options.WithOption `ignore:"true"` // Used to pass them downstream
}

var (
	_ spi.TransportInstanceExposer = (*Connection)(nil)
)

func NewConnection(messageCodec *MessageCodec, configuration Configuration, driverContext DriverContext, tagHandler spi.PlcTagHandler, connectionOptions map[string][]string, _options ...options.WithOption) *Connection {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	connection := &Connection{
		messageCodec:      messageCodec,
		configuration:     configuration,
		driverContext:     driverContext,
		channel:           NewSecureChannel(customLogger, driverContext, configuration),
		connectEvent:      make(chan struct{}),
		connectTimeout:    5 * time.Second,
		disconnectEvent:   make(chan struct{}),
		disconnectTimeout: 5 * time.Second,
		log:               customLogger,
		_options:          _options,
	}
	if traceEnabledOption, ok := connectionOptions["traceEnabled"]; ok {
		if len(traceEnabledOption) == 1 {
			connection.tracer = tracer.NewTracer(connection.connectionId, _options...)
		}
	}
	connection.DefaultConnection = _default.NewDefaultConnection(
		connection,
		append(_options,
			_default.WithPlcTagHandler(tagHandler),
			_default.WithPlcValueHandler(NewValueHandler(_options...)),
		)...,
	)
	return connection
}

func (c *Connection) GetConnectionId() string {
	return c.connectionId
}

func (c *Connection) IsTraceEnabled() bool {
	return c.tracer != nil
}

func (c *Connection) GetTracer() tracer.Tracer {
	return c.tracer
}

func (c *Connection) GetConnection() plc4go.PlcConnection {
	return c
}

func (c *Connection) GetMessageCodec() spi.MessageCodec {
	return c.messageCodec
}

func (c *Connection) Connect(ctx context.Context) error {
	c.log.Trace().Msg("Connecting")
	c.requests.Lock()
	c.closing = false
	c.requests.Unlock()
	c.log.Trace().Msg("connecting codec")
	if err := c.messageCodec.Connect(ctx); err != nil {
		return errors.Wrap(err, "Error connecting codec")
	}

	// For testing purposes we can skip the waiting for a complete connection
	if !c.driverContext.awaitSetupComplete {
		c.wg.Go(func() {
			if err := c.setupConnection(ctx); err != nil {
				c.log.Error().Err(err).Msg("Error during setup")
			}
		})
		c.log.Warn().Msg("Connection used in an unsafe way. !!!DON'T USE IN PRODUCTION!!!")
		// Here we write directly and don't wait till the connection is "really" connected
		// Note: we can't use fireConnected here as it's guarded against m.driverContext.awaitSetupComplete
		c.SetConnected(true)
		return nil
	}

	if err := c.setupConnection(ctx); err != nil {
		return errors.Wrap(err, "Error setting up connection")
	}
	return nil
}

func (c *Connection) Close() error {
	ctx, cancelFunc := utils.WithNamedTimeout(context.Background(), "connection close timeout", c.disconnectTimeout)
	defer cancelFunc()
	c.requests.Lock()
	c.closing = true
	c.requests.Unlock()

	// Close the session and the channel on the server while the codec still runs, then close the
	// codec and the transport. The server answers CloseSecureChannel by closing the connection, so
	// nothing waits for that.
	if c.messageCodec.IsRunning() {
		c.channel.onDisconnect(ctx, c)
	} else {
		c.channel.stopKeepAlive()
	}
	err := c.DefaultConnection.Close()
	c.channel.wg.Wait()
	c.wg.Wait()
	c.log.Info().Msg("disconnected")
	return err
}

// startRequest runs a read or a write on c.wg, so that Close waits for it; it runs nothing and
// returns false once the connection closes.
func (c *Connection) startRequest(request func()) bool {
	c.requests.RLock()
	defer c.requests.RUnlock()
	if c.closing {
		return false
	}
	c.wg.Go(request)
	return true
}

func (c *Connection) GetMetadata() apiModel.PlcConnectionMetadata {
	return &_default.DefaultConnectionMetadata{
		ProvidesReading:     true,
		ProvidesWriting:     true,
		ProvidesSubscribing: true,
		ProvidesBrowsing:    false,
	}
}

func (c *Connection) ReadRequestBuilder() apiModel.PlcReadRequestBuilder {
	return spiModel.NewDefaultPlcReadRequestBuilder(
		c.GetPlcTagHandler(),
		NewReader(
			c,
			append(c._options, options.WithCustomLogger(c.log))...,
		),
	)
}

func (c *Connection) WriteRequestBuilder() apiModel.PlcWriteRequestBuilder {
	return spiModel.NewDefaultPlcWriteRequestBuilder(c.GetPlcTagHandler(), c.GetPlcValueHandler(), NewWriter(c))
}

func (c *Connection) SubscriptionRequestBuilder() apiModel.PlcSubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcSubscriptionRequestBuilder(
		c.GetPlcTagHandler(),
		c.GetPlcValueHandler(),
		NewSubscriber(
			c.addSubscriber,
			c,
			append(c._options, options.WithCustomLogger(c.log))...,
		),
	)
}

func (c *Connection) UnsubscriptionRequestBuilder() apiModel.PlcUnsubscriptionRequestBuilder {
	// TODO: where do we get the unsubscriber from
	return nil
}

func (c *Connection) addSubscriber(subscriber *Subscriber) {
	if slices.Contains(c.subscribers, subscriber) {
		c.log.Debug().Interface("subscriber", subscriber).Msg("Subscriber already added")
		return
	}
	c.subscribers = append(c.subscribers, subscriber)
}

func (c *Connection) setupConnection(ctx context.Context) error {
	c.log.Trace().Msg("setup connection")

	c.log.Debug().Msg("Opcua Driver running in ACTIVE mode.")
	// onConnect returns once the session is activated (fireConnected) or the setup failed
	// (fireConnectionError): there is nothing more to wait for. It used to be followed by a wait for
	// connectEvent, which fireConnected only offers to a receiver that is already waiting - it never
	// was, so every connect ran into the timeout.
	connectCtx, cancel := context.WithTimeout(ctx, c.connectTimeout)
	defer cancel()
	if err := c.channel.onConnect(connectCtx, c); err != nil {
		// Without awaitSetupComplete (driver tests) the connection is handed out before the setup
		// ends, and a test peer need not answer every step: a slow setup must not take the codec away.
		if connectCtx.Err() != nil && c.driverContext.awaitSetupComplete {
			// The setup is still running: stop it, and the renewal it may have started.
			c.channel.stopKeepAlive()
			if disconnectErr := c.messageCodec.Disconnect(); disconnectErr != nil {
				c.log.Debug().Err(disconnectErr).Msg("Error disconnecting message codec after the connect timed out")
			}
			return errors.Wrapf(err, "timeout after %s", c.connectTimeout)
		}
		return errors.Wrap(err, "Error during connection setup")
	}
	c.log.Info().Msg("connected")
	c.SetConnected(true)

	c.log.Trace().Msg("connection setup done")
	return nil
}

func (c *Connection) fireConnectionError(err error, ch chan<- error) {
	c.log.Trace().Err(err).Msg("fire connection error")
	if !c.driverContext.awaitSetupComplete {
		c.log.Error().Err(err).Msg("awaitSetupComplete set to false and we got a error during connect")
	}
	// The setup waits for this in both modes; only the first result is taken.
	select {
	case ch <- errors.Wrap(err, "Error during connection"):
	default:
	}
	if err := c.messageCodec.Disconnect(); err != nil {
		c.log.Debug().Err(err).Msg("Error disconnecting message codec on connection error")
	}
	c.SetConnected(false)
	select {
	case c.disconnectEvent <- struct{}{}:
	default:
	}
}

func (c *Connection) fireConnected(ch chan<- struct{}) {
	c.log.Trace().Msg("fire connected")
	if !c.driverContext.awaitSetupComplete {
		c.log.Info().Msg("Successfully connected")
	}
	// The setup waits for this in both modes; only the first result is taken.
	select {
	case ch <- struct{}{}:
	default:
	}
	c.SetConnected(true)
	select {
	case c.connectEvent <- struct{}{}:
	default:
	}
}
