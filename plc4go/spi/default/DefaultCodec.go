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

package _default

import (
	"context"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"uuid"

	"github.com/apache/plc4x/plc4go/pkg/api/config"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// DefaultCodecRequirements adds required methods to MessageCodec that are needed when using DefaultCodec
type DefaultCodecRequirements interface {
	GetCodec() spi.MessageCodec
	Send(ctx context.Context, interactionInfo string, message spi.Message) error
	Receive(ctx context.Context) (spi.Message, error)
}

// DefaultCodec is a default codec implementation which has so sensitive defaults for message handling and a built-in worker
type DefaultCodec interface {
	utils.Serializable
	spi.MessageCodec
	spi.TransportInstanceExposer
	spi.TransportErrorHandlerSetter
}

// NewDefaultCodec is the factory for a DefaultCodec
func NewDefaultCodec(requirements DefaultCodecRequirements, transportInstance transports.TransportInstance, options ...options.WithOption) DefaultCodec {
	return buildDefaultCodec(requirements, transportInstance, options...)
}

type CustomMessageHandler func(ctx context.Context, codec DefaultCodecRequirements, message spi.Message) bool

func WithCustomMessageHandler(customMessageHandler CustomMessageHandler) options.WithOption {
	return withCustomMessageHandler{customMessageHandler: customMessageHandler}
}

///////////////////////////////////////
///////////////////////////////////////
//
// Internal section
//

type withCustomMessageHandler struct {
	options.Option
	customMessageHandler CustomMessageHandler
}

//go:generate go tool plc4xGenerator -type=defaultCodec
type defaultCodec struct {
	DefaultCodecRequirements `ignore:"true"`

	transportInstance transports.TransportInstance

	expectations                  []spi.Expectation `hasLocker:"expectationsChangeMutex"`
	defaultIncomingMessageChannel chan spi.Message
	customMessageHandling         CustomMessageHandler

	expectationsChangeMutex sync.RWMutex
	running                 atomic.Bool
	stateChange             sync.Mutex
	activeWorker            sync.WaitGroup
	notifyExpireWorker      chan struct{} `ignore:"true"`
	notifyReceiveWorker     chan struct{} `ignore:"true"`

	receiveTimeout                 time.Duration
	traceDefaultMessageCodecWorker bool

	ctx       context.Context    `ignore:"true"`
	ctxCancel context.CancelFunc `ignore:"true"`

	wg sync.WaitGroup // use to track spawned go routines

	log zerolog.Logger

	transportErrorHandler transports.TransportErrorHandler
}

func buildDefaultCodec(defaultCodecRequirements DefaultCodecRequirements, transportInstance transports.TransportInstance, _options ...options.WithOption) DefaultCodec {
	var customMessageHandler CustomMessageHandler

	for _, option := range _options {
		switch option := option.(type) {
		case withCustomMessageHandler:
			customMessageHandler = option.customMessageHandler
		}
	}

	receiveTimeout, timeoutDefined := options.ExtractReceiveTimeout(_options...)
	if !timeoutDefined {
		receiveTimeout = 60 * time.Second
	}
	traceDefaultMessageCodecWorker, _ := options.ExtractTraceDefaultMessageCodecWorker(_options...)
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	d := &defaultCodec{
		DefaultCodecRequirements:      defaultCodecRequirements,
		transportInstance:             transportInstance,
		defaultIncomingMessageChannel: make(chan spi.Message, 100),
		expectations:                  []spi.Expectation{},
		customMessageHandling:         customMessageHandler,
		// Buffered by one so a notification sent while the worker is between selects
		// (e.g. inside TimeoutExpectations) is deferred instead of lost.
		notifyExpireWorker:             make(chan struct{}, 1),
		notifyReceiveWorker:            make(chan struct{}, 1),
		receiveTimeout:                 receiveTimeout,
		traceDefaultMessageCodecWorker: traceDefaultMessageCodecWorker || config.TraceDefaultMessageCodecWorker,
		log:                            customLogger,
	}
	d.ctx, d.ctxCancel = context.WithCancel(context.Background())
	return d
}

//
// Internal section
//
///////////////////////////////////////
///////////////////////////////////////

func (m *defaultCodec) GetTransportInstance() transports.TransportInstance {
	return m.transportInstance
}

func (m *defaultCodec) SetTransportErrorHandler(handler transports.TransportErrorHandler) {
	m.transportErrorHandler = handler
}

func (m *defaultCodec) GetDefaultIncomingMessageChannel() chan spi.Message {
	return m.defaultIncomingMessageChannel
}

func (m *defaultCodec) Connect(ctx context.Context) error {
	m.stateChange.Lock()
	defer m.stateChange.Unlock()
	if m.running.Load() {
		return errors.New("already running")
	}
	m.log.Trace().Msg("connecting")
	if !m.transportInstance.IsConnected() {
		if err := m.transportInstance.Connect(ctx); err != nil {
			return err
		}
	} else {
		m.log.Debug().Msg("Transport instance already connected")
	}

	m.log.Debug().Msg("Message codec currently not running, starting worker now")
	// The context is one-shot: a previous Disconnect (or a fatal transport error)
	// cancelled it. Recreate it on reconnect, otherwise the freshly started workers
	// would exit immediately through their ctx.Done() paths.
	if m.ctx.Err() != nil {
		m.ctx, m.ctxCancel = context.WithCancel(context.Background())
	}
	// running must be true BEFORE the workers start: a worker that observes
	// running==false in its loop condition AND in its restart defer terminates
	// permanently, leaving a "connected" codec whose expectations never expire.
	// The goroutine-creation happens-before edge guarantees the workers see true.
	m.running.Store(true)
	m.startWorkers()
	m.log.Trace().Msg("connected")
	return nil
}

func (m *defaultCodec) Disconnect() error {
	// Lock-free fast path. A transport-error handler dispatched via
	// emitTransportError runs on m.wg and may call back into Disconnect (through
	// connection.Invalidate -> Close) while another Disconnect already holds
	// stateChange and is blocked in m.wg.Wait(). The error paths store
	// running=false before emitting, so this check lets the re-entrant call
	// return before it contends on stateChange, breaking that deadlock cycle.
	if !m.running.Load() {
		return errors.New("already disconnected")
	}
	m.stateChange.Lock()
	defer m.stateChange.Unlock()
	if !m.running.Load() {
		return errors.New("already disconnected")
	}
	m.log.Trace().Msg("Disconnecting")
	// The ctx cancellation wakes and stops both workers. The notify channels are
	// deliberately NOT closed: they stay usable across a reconnect, and a late
	// Expect/SendRequest on a disconnected codec must not panic with a send on a
	// closed channel.
	m.ctxCancel()
	m.running.Store(false)
	m.log.Trace().Msg("Waiting for worker to shutdown")
	m.activeWorker.Wait()
	m.log.Trace().Msg("worker shut down")
	var closeErr error
	if m.transportInstance != nil {
		m.log.Trace().Msg("closing transport instance")
		if err := m.transportInstance.Close(); err != nil {
			closeErr = errors.Wrap(err, "error closing transport instance")
		}
	}
	m.failAllExpectations(errors.New("disconnected"))
	m.wg.Wait()
	m.log.Trace().Msg("disconnected")
	return closeErr
}

func (m *defaultCodec) IsRunning() bool {
	return m.running.Load()
}

func (m *defaultCodec) Expect(ctx context.Context, interactionInfo string, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) {
	m.expect(ctx, interactionInfo, acceptsMessage, handleMessage, handleError)
}

// expect is the implementation of Expect which additionally hands back the
// registered expectation so internal callers can remove it again.
func (m *defaultCodec) expect(ctx context.Context, interactionInfo string, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) spi.Expectation {
	m.expectationsChangeMutex.Lock()
	defer m.expectationsChangeMutex.Unlock()
	ttl := m.receiveTimeout
	if deadline, ok := ctx.Deadline(); ok {
		ttl = time.Until(deadline)
	}
	expectation := newDefaultExpectation(ctx, interactionInfo, ttl, acceptsMessage, handleMessage, handleError)
	m.expectations = append(m.expectations, expectation)
	m.log.Debug().Str("interactionInfo", interactionInfo).Stringer("expectation", expectation).Msg("Added expectation")
	select {
	case m.notifyExpireWorker <- struct{}{}:
	default:
	}
	select {
	case m.notifyReceiveWorker <- struct{}{}:
	default:
	}
	return expectation
}

func (m *defaultCodec) removeExpectation(expectation spi.Expectation) {
	m.expectationsChangeMutex.Lock()
	defer m.expectationsChangeMutex.Unlock()
	m.expectations = slices.DeleteFunc(m.expectations, func(candidate spi.Expectation) bool {
		return candidate == expectation
	})
}

func (m *defaultCodec) SendRequest(ctx context.Context, interactionInfo string, message spi.Message, acceptsMessage spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) error {
	if err := ctx.Err(); err != nil {
		return errors.Wrap(err, "Not sending message as context is aborted")
	}
	expectation := m.expect(ctx, interactionInfo, acceptsMessage, handleMessage, handleError) // We register the expectation first to avoid getting a response between sending and adding the expect
	m.log.Trace().Str("interactionInfo", interactionInfo).Msg("Sending request")
	if err := m.Send(ctx, interactionInfo, message); err != nil {
		// The caller receives the send error directly; leaving the expectation
		// registered would fire the error handler a second time on timeout.
		m.removeExpectation(expectation)
		return err
	}
	return nil
}

func (m *defaultCodec) TimeoutExpectations(now time.Time) time.Duration {
	m.expectationsChangeMutex.Lock() // TODO: Note: would be nice if this is a read mutex which can be upgraded
	defer m.expectationsChangeMutex.Unlock()
	m.expectations = slices.DeleteFunc(m.expectations, func(expectation spi.Expectation) bool {
		// Check if this expectation has expired.
		if now.After(expectation.GetExpiration()) {
			// Remove this expectation from the list.
			m.log.Debug().Interface("expectation", expectation).Msg("timeout expectation")
			// Call the error handler.
			m.wg.Go(func() {
				timeoutErr := utils.NewTimeoutError(expectation.GetExpiration().Sub(expectation.GetCreationTime()))
				expectation.Cancel(timeoutErr)
				if err := expectation.GetHandleError()(timeoutErr); err != nil {
					m.log.Error().Err(err).Msg("Got an error handling error on expectation")
				}
			})
			return true
		}
		if err := expectation.GetContext().Err(); err != nil {
			m.log.Debug().Err(err).Interface("expectation", expectation).Msg("expectation canceled")
			// Remove this expectation from the list.
			m.wg.Go(func() {
				if err := expectation.GetHandleError()(err); err != nil {
					m.log.Error().Err(err).Msg("Got an error handling error on expectation")
				}
			})
			return true
		}
		return false
	})
	nextExpire := 30 * time.Second
	for _, expectation := range m.expectations {
		expiresIn := time.Until(expectation.GetExpiration())
		if expiresIn < nextExpire {
			nextExpire = expiresIn
		}
	}
	return nextExpire
}

func (m *defaultCodec) HandleMessages(message spi.Message) bool {
	m.expectationsChangeMutex.Lock() // TODO: Note: would be nice if this is a read mutex which can be upgraded
	defer m.expectationsChangeMutex.Unlock()
	messageHandled := false
	m.log.Trace().Int("nExpectations", len(m.expectations)).Msg("Current number of expectations")
	m.expectations = slices.DeleteFunc(m.expectations, func(expectation spi.Expectation) bool {
		expectationLog := m.log.With().Stringer("expectation", expectation).Logger()
		expectationLog.Trace().Msg("Checking expectation")
		// Check if the current message matches the expectations
		// If it does, let it handle the message.
		// The message is named by its type only: the receive worker logs it in full ("got message",
		// with traceDefaultMessageCodecWorker). Rendering it here would happen for every expectation
		// checked, and before the matching one gets the message, on the clock of the request
		// waiting for it: a large message (the ADS data-type table) took longer than the ADS
		// request timeout to render with the testing logger under the race detector.
		if accepts := expectation.GetAcceptsMessage()(message); accepts {
			expectationLog.Trace().Type("handleMessage", message).Msg("accepts message")
			// TODO: decouple from worker thread
			if err := expectation.GetHandleMessage()(message); err != nil {
				expectationLog.Debug().Err(err).Msg("errored handling the message")
				// Pass the error to the error handler.
				m.wg.Go(func() {
					if err := expectation.GetHandleError()(err); err != nil {
						m.log.Error().Err(err).Msg("Got an error handling error on expectation")
					}
				})
				messageHandled = true
				return true
			}
			m.log.Trace().Msg("message handled")
			messageHandled = true
			return true
		} else {
			expectationLog.Trace().Type("handleMessage", message).Msg("doesn't accept message")
			return false
		}
	})
	m.log.Trace().Bool("messageHandled", messageHandled).Msg("finished message handling")
	return messageHandled
}

func (m *defaultCodec) startWorkers() {
	m.log.Trace().Msg("starting workers")
	// The workers get the context of this run instead of reading m.ctx, which the next Connect replaces: a
	// worker of a run that a fatal transport error stopped may still be winding down when that Connect starts
	// the next run, and must neither carry on in it nor start a worker for it.
	ctx := m.ctx
	m.startExpire(ctx)
	m.startReceive(ctx)
}

func (m *defaultCodec) startExpire(ctx context.Context) {
	m.log.Trace().Msg("starting expire worker")
	m.activeWorker.Go(func() { m.ExpireWork(ctx) })
}

func (m *defaultCodec) startReceive(ctx context.Context) {
	m.log.Trace().Msg("starting receive worker")
	m.activeWorker.Go(func() { m.ReceiveWork(ctx) })
}

// isRunActive reports whether the run that ctx belongs to is still active: the codec is running and nobody
// stopped this run. Disconnect and a fatal transport error cancel the run's context before they store
// running=false, and Connect replaces a cancelled context before it sets running again, so no run shares its
// context with a stopped one: a worker of a stopped run sees its context cancelled even when a following Connect
// has already set running again.
func (m *defaultCodec) isRunActive(ctx context.Context) bool {
	return m.running.Load() && ctx.Err() == nil
}

// ExpireWork runs the expire worker of the run that ctx belongs to.
func (m *defaultCodec) ExpireWork(ctx context.Context) {
	workerLog := m.log.With().Logger()
	if !m.traceDefaultMessageCodecWorker {
		workerLog = zerolog.Nop()
	}
	workerLog = workerLog.With().Str("workerId", uuid.New().String()).Logger()
	workerLog.Trace().Msg("Starting expire work")
	defer workerLog.Trace().Msg("expire work ended")

	defer func() {
		if err := recover(); err != nil {
			m.log.Error().
				Str("stack", string(debug.Stack())).
				Interface("err", err).
				Msg("panic-ed")
		}
		// Replace this worker only while its run is active (after a recovered panic, say). A worker of a stopped
		// run must not start one: a Connect may have started the next run's workers already.
		if m.isRunActive(ctx) {
			workerLog.Warn().Msg("Keep running")
			m.startExpire(ctx)
		} else {
			workerLog.Info().Msg("expire worker terminated")
			// This worker may have taken a notification meant for the next run's expire worker on its way out
			// (its select found both that and its cancelled context ready). Hand one on, so a new expectation
			// still wakes that worker. At worst it wakes it once for nothing.
			select {
			case m.notifyExpireWorker <- struct{}{}:
			default:
			}
		}
	}()

	// Start an endless loop
mainLoop:
	for m.isRunActive(ctx) {
		workerLog.Trace().Msg("expire mainloop cycle")
		now := time.Now()

		// Guard against empty expectations
		m.expectationsChangeMutex.RLock()
		numberOfExpectations := len(m.expectations)
		m.expectationsChangeMutex.RUnlock()
		if numberOfExpectations <= 0 && m.customMessageHandling == nil {
			workerLog.Trace().Msg("no available expectations")
			timer := time.NewTimer(30 * time.Second)
			select {
			case <-m.notifyExpireWorker:
				workerLog.Trace().Msg("waking up because of notification")
			case <-ctx.Done():
				workerLog.Trace().Msg("context done, exiting expire work")
				return
			case <-timer.C:
				workerLog.Trace().Msg("waking up for next expire")
			}
			continue mainLoop
		}
		nextExpire := m.TimeoutExpectations(now)
		m.expectationsChangeMutex.RLock()
		numberOfExpectations = len(m.expectations)
		m.expectationsChangeMutex.RUnlock()
		workerLog.Debug().Dur("nextExpire", nextExpire).Int("numberOfExpectations", numberOfExpectations).Msg("waiting for next expire")
		timer := time.NewTimer(nextExpire)
		select {
		case <-m.notifyExpireWorker:
			workerLog.Trace().Msg("waking up because of notification")
		case <-ctx.Done():
			workerLog.Trace().Msg("context done, exiting expire work")
			return
		case <-timer.C:
			workerLog.Trace().Msg("waking up for next expire")
		}
	}
}

// ReceiveWork runs the receive worker of the run that ctx belongs to.
func (m *defaultCodec) ReceiveWork(ctx context.Context) {
	workerLog := m.log.With().Logger()
	if !m.traceDefaultMessageCodecWorker {
		workerLog = zerolog.Nop()
	}
	workerLog = workerLog.With().Str("workerId", uuid.New().String()).Logger()
	workerLog.Trace().Msg("Starting work")
	defer workerLog.Trace().Msg("work ended")

	defer func() {
		if err := recover(); err != nil {
			m.log.Error().
				Str("stack", string(debug.Stack())).
				Interface("err", err).
				Msg("panic-ed")
		}
		// Replace this worker only while its run is active (after a recovered panic, say). A worker of a stopped
		// run must not start one: a Connect right after a fatal transport error may have started the next run's
		// receive worker already, and two receive workers would read the transport side by side.
		if m.isRunActive(ctx) {
			workerLog.Warn().Msg("Keep running")
			m.startReceive(ctx)
		} else {
			workerLog.Info().Msg("receive worker terminated")
		}
	}()

	lastLoopTime := time.Now()
	// Start an endless loop
mainLoop:
	for m.isRunActive(ctx) {
		const cycleTime = 10 * time.Millisecond
		if processingTime := time.Since(lastLoopTime); processingTime < cycleTime {
			// Ensure that we leave at least 10ms between loops to not burn cycles,
			// waking early if a new expectation arrives or the run ends.
			sleepTime := cycleTime - processingTime
			workerLog.Trace().Dur("sleepTime", sleepTime).Msg("sleeping")
			timer := time.NewTimer(sleepTime)
			select {
			case <-m.notifyReceiveWorker:
				timer.Stop()
				workerLog.Trace().Msg("waking up because of notification")
			case <-ctx.Done():
				timer.Stop()
				workerLog.Trace().Msg("context done, exiting receive work")
				return
			case <-timer.C:
			}
		} else {
			workerLog.Debug().Dur("processingTime", processingTime).Dur("cycleTime", cycleTime).Msg("no need to sleep")
			select {
			case <-m.notifyReceiveWorker:
			default:
			}
		}
		workerLog.Trace().Msg("receive mainloop cycle")
		lastLoopTime = time.Now()

		if m.DefaultCodecRequirements == nil {
			workerLog.Trace().Msg("no codec requirements, skipping receive")
			continue mainLoop
		}

		workerLog.Trace().Msg("Receiving message")
		// Check for incoming messages.
		var message spi.Message
		var err error
		{
			syncer := make(chan struct{})
			m.wg.Go(func() {
				defer close(syncer)
				// A malformed frame can panic generated parsers (e.g. allocation
				// panics on wire-declared sizes); recover here so a poisoned frame
				// fails this receive cycle instead of killing the process.
				defer func() {
					if r := recover(); r != nil {
						m.log.Error().
							Str("stack", string(debug.Stack())).
							Interface("err", r).
							Msg("panic-ed while receiving")
						err = errors.Errorf("panic while receiving: %v", r)
					}
				}()
				if !m.running.Load() {
					err = errors.New("not running")
					return
				}
				message, err = m.Receive(ctx)
			})
			var timeoutTimer *time.Timer
			var timeoutCh <-chan time.Time
			if m.receiveTimeout > 0 {
				timeoutTimer = time.NewTimer(m.receiveTimeout)
				timeoutCh = timeoutTimer.C
			}
			for {
				select {
				case <-syncer:
					if timeoutTimer != nil {
						timeoutTimer.Stop()
					}
					if !m.isRunActive(ctx) {
						// Disconnect stopped this run while Receive ran: what Receive returned belongs to the stopped
						// run, the "not running" error above among it. Handing that error on would run the fatal path
						// (a transport classifies "not running" as fatal) and invalidate a connection that is being
						// closed normally. Disconnect closes the transport and fails the expectations itself.
						workerLog.Trace().Msg("run stopped during receive, exiting receive work")
						return
					}
				case <-ctx.Done():
					if timeoutTimer != nil {
						timeoutTimer.Stop()
					}
					workerLog.Trace().Msg("context done, exiting receive work")
					return
				case <-timeoutCh:
					// Never start a second Receive while this one still reads the transport:
					// keep waiting for it to return or for the run to stop.
					workerLog.Error().Dur("receiveTimeout", m.receiveTimeout).Msg("receive timeout")
					timeoutCh = nil
					continue
				}
				break
			}
		}
		if err != nil {
			workerLog.Error().Err(err).Msg("got an error reading from transport")
			if m.handleTransportError(workerLog, err) {
				continue mainLoop
			}
			workerLog.Debug().Msg("transport error requested worker shutdown")
			return
		}
		if message == nil {
			workerLog.Trace().Msg("Not enough data yet")
			continue mainLoop
		}
		workerLog.Trace().Interface("message", message).Msg("got message")

		if m.customMessageHandling != nil {
			workerLog.Trace().Msg("Executing custom handling")
			start := time.Now()
			handled := m.customMessageHandling(ctx, m.DefaultCodecRequirements, message)
			workerLog.Trace().TimeDiff("elapsedTime", time.Now(), start).Bool("handled", handled).Msg("custom handling took elapsedTime")
			if handled {
				workerLog.Trace().Msg("Custom handling handled the message")
				continue mainLoop
			}
			workerLog.Trace().Msg("Custom handling didn't handle the message")
		}

		workerLog.Trace().Msg("Handle message")
		// Go through all expectations
		messageHandled := m.HandleMessages(message)

		// If the message has not been handled and a default handler is provided, call this ...
		if !messageHandled {
			workerLog.Trace().Msg("Message was not handled")
			m.passToDefaultIncomingMessageChannel(workerLog, message)
		}
	}
}

func (m *defaultCodec) passToDefaultIncomingMessageChannel(workerLog zerolog.Logger, message spi.Message) {
	select {
	case m.defaultIncomingMessageChannel <- message:
	default:
		workerLog.Warn().Interface("message", message).Msg("Message discarded")
	}
}

func (m *defaultCodec) handleTransportError(workerLog zerolog.Logger, err error) bool {
	if err == nil {
		return true
	}
	// Defuse improperly constructed error chains (e.g. a typed-nil *net.OpError
	// wrapped via %w) once at the entry point: everything below - classification,
	// wrapping, expectation fan-out, logging - walks the chain repeatedly, and
	// unguarded walks dereference such values, which killed the receive worker
	// with a recovered nil-pointer panic in the field. A corrupt chain is
	// flattened and tagged with errors.ErrCorruptErrorChain so the anomaly
	// stays visible downstream instead of being silently swallowed.
	err = errors.SanitizeError(err)
	if transports.ErrorIs(err, context.Canceled) {
		workerLog.Debug().Msg("receive aborted due to context cancellation")
		return false
	}

	kind := transports.TransportErrorUnknown
	if transports.ErrorIs(err, context.DeadlineExceeded) {
		kind = transports.TransportErrorRetryable
	} else if m.transportInstance != nil {
		kind = m.transportInstance.ClassifyError(err)
	}
	if kind == transports.TransportErrorUnknown {
		workerLog.Warn().Err(err).Msg("transport error classified as unknown; treating as fatal")
		kind = transports.TransportErrorFatal
	}

	switch kind {
	case transports.TransportErrorTransient:
		workerLog.Debug().Err(err).Msg("transient transport error; keeping worker alive")
		m.emitTransportError(kind, transports.NewTransportError(kind, err))
		return true
	case transports.TransportErrorRetryable:
		workerLog.Warn().Err(err).Msg("retryable transport error; resetting transport instance")
		if m.transportInstance != nil {
			defer func() {
				if recoverErr := recover(); recoverErr != nil {
					workerLog.Error().Interface("panic", recoverErr).Msg("panic while resetting transport instance")
				}
			}()
			m.transportInstance.Reset()
		}
		m.emitTransportError(kind, transports.NewTransportError(kind, err))
		return true
	case transports.TransportErrorFatal:
		workerLog.Error().Err(err).Msg("fatal transport error; shutting down codec")
		wrappedErr := transports.NewTransportError(kind, err)
		if m.ctxCancel != nil {
			m.ctxCancel()
		}
		m.running.Store(false)
		if m.transportInstance != nil {
			if closeErr := m.transportInstance.Close(); closeErr != nil {
				workerLog.Warn().Err(closeErr).Msg("error closing transport after fatal condition")
			}
		}
		m.failAllExpectations(wrappedErr)
		m.emitTransportError(kind, wrappedErr)
		return false
	default:
		workerLog.Error().Err(err).Msg("unexpected transport error classification; treating as fatal")
		wrappedErr := transports.NewTransportError(transports.TransportErrorFatal, err)
		if m.ctxCancel != nil {
			m.ctxCancel()
		}
		m.running.Store(false)
		if m.transportInstance != nil {
			if closeErr := m.transportInstance.Close(); closeErr != nil {
				workerLog.Warn().Err(closeErr).Msg("error closing transport after unexpected classification")
			}
		}
		m.failAllExpectations(wrappedErr)
		m.emitTransportError(transports.TransportErrorFatal, wrappedErr)
		return false
	}
}

func (m *defaultCodec) emitTransportError(kind transports.TransportErrorKind, err error) {
	handler := m.transportErrorHandler
	if handler == nil {
		return
	}
	// The handler is external code (typically the owning connection) that may
	// react to a fatal error by invalidating and closing the connection, which
	// calls back into Disconnect(). Disconnect() blocks on activeWorker.Wait()
	// until the receive/expire workers have exited and contends on stateChange.
	// emitTransportError is invoked *from* the receive worker, so calling the
	// handler inline would make that worker wait for itself - or deadlock
	// against a concurrent Disconnect() that already holds stateChange and is
	// waiting for this worker to exit. Dispatch it on a goroutine so the worker
	// can return and exit. The re-entrant Disconnect() is safe here because its
	// lock-free fast path returns before contending on stateChange/m.wg once
	// shutdown has been signalled (running == false).
	m.wg.Go(func() {
		defer func() {
			if r := recover(); r != nil {
				m.log.Error().Interface("panic", r).Msg("recovered from panic in transport error handler")
			}
		}()
		handler(kind, err)
	})
}

func (m *defaultCodec) failAllExpectations(err error) {
	m.expectationsChangeMutex.Lock()
	expectations := slices.Clone(m.expectations)
	m.expectations = nil
	m.expectationsChangeMutex.Unlock()

	for _, expectation := range expectations {
		expectation.Cancel(err)
		if handleErr := expectation.GetHandleError(); handleErr != nil {
			m.wg.Go(func() {
				if handlerErr := handleErr(err); handlerErr != nil {
					m.log.Error().Err(handlerErr).Msg("error returned by expectation error handler")
				}
			})
		}
	}
}
