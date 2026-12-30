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

package eip

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// silentCodec is a device that never answers: SendRequest records the context it was handed and
// reports an error only once that context ends, as the default codec's expectation does.
type silentCodec struct {
	deadlines chan time.Time
}

func (c *silentCodec) Connect(context.Context) error { return nil }
func (c *silentCodec) Disconnect() error             { return nil }
func (c *silentCodec) IsRunning() bool               { return true }
func (c *silentCodec) Send(context.Context, string, spi.Message) error {
	return nil
}
func (c *silentCodec) Expect(context.Context, string, spi.AcceptsMessage, spi.HandleMessage, spi.HandleError) {
}
func (c *silentCodec) SendRequest(ctx context.Context, _ string, _ spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, handleError spi.HandleError) error {
	deadline, _ := ctx.Deadline()
	c.deadlines <- deadline
	go func() {
		<-ctx.Done()
		_ = handleError(ctx.Err())
	}()
	return nil
}
func (c *silentCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return nil }

// slowCodec is a device that answers every request after a delay, one at a time.
type slowCodec struct {
	silentCodec
	delay time.Duration
}

func (c *slowCodec) SendRequest(ctx context.Context, _ string, message spi.Message, _ spi.AcceptsMessage, handleMessage spi.HandleMessage, handleError spi.HandleError) error {
	go func() {
		select {
		case <-time.After(c.delay):
			_ = handleMessage(message)
		case <-ctx.Done():
			_ = handleError(ctx.Err())
		}
	}()
	return nil
}

// The driver's transaction manager is shared by its connections and runs one request at a time. A
// request's timeout starts when it is dispatched, as plc4j's starts when it is sent, so a request
// queued behind a slow one is not failed for the time it waited.
func TestTheRequestTimeoutStartsWhenTheRequestIsDispatched(t *testing.T) {
	codec := &slowCodec{delay: 150 * time.Millisecond}
	tm := transactions.NewRequestTransactionManager(1)
	t.Cleanup(func() { _ = tm.Close() })

	accept := func(spi.Message) bool { return true }
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := sendTransactedRequestAndWait(context.Background(), zerolog.Nop(), codec, tm,
				250*time.Millisecond, "read", nil, accept)
			results <- err
		}()
	}
	assert.NoError(t, <-results)
	assert.NoError(t, <-results, "the second request waited about 150 ms in the queue and 150 ms for its answer")
}

// A codec that reports the expired request and then fails to send it must not block the worker.
type expiringCodec struct{ silentCodec }

func (c *expiringCodec) SendRequest(ctx context.Context, _ string, _ spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, handleError spi.HandleError) error {
	_ = handleError(context.DeadlineExceeded)
	return context.DeadlineExceeded
}

func TestAnExpiredAndUnsentRequestDoesNotWedgeTheWorker(t *testing.T) {
	tm := transactions.NewRequestTransactionManager(1)
	t.Cleanup(func() { _ = tm.Close() })
	accept := func(spi.Message) bool { return true }
	_, err := sendTransactedRequestAndWait(context.Background(), zerolog.Nop(), &expiringCodec{}, tm,
		time.Second, "read", nil, accept)
	require.Error(t, err)
	// The single worker is free for the next request.
	codec := &slowCodec{delay: time.Millisecond}
	_, err = sendTransactedRequestAndWait(context.Background(), zerolog.Nop(), codec, tm,
		time.Second, "read", nil, accept)
	assert.NoError(t, err)
}

// A read or write gives up after request-timeout-ms, as in plc4j; before, it waited for the codec's
// receive timeout of 60 s whatever the option said.
func TestATransactedRequestIsBoundByTheRequestTimeout(t *testing.T) {
	codec := &silentCodec{deadlines: make(chan time.Time, 1)}
	tm := transactions.NewRequestTransactionManager(1)
	t.Cleanup(func() { _ = tm.Close() })

	started := time.Now()
	_, err := sendTransactedRequestAndWait(context.Background(), zerolog.Nop(), codec, tm,
		50*time.Millisecond, "read", nil, func(spi.Message) bool { return true })
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 5*time.Second)

	deadline := <-codec.deadlines
	require.False(t, deadline.IsZero(), "the codec must be handed the request timeout as a deadline")
	assert.WithinDuration(t, started.Add(50*time.Millisecond), deadline, time.Second)
}

func TestWithRequestTimeout(t *testing.T) {
	t.Run("sets the timeout", func(t *testing.T) {
		ctx, cancel := withRequestTimeout(context.Background(), time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.WithinDuration(t, time.Now().Add(time.Minute), deadline, 5*time.Second)
	})
	t.Run("keeps the caller's deadline", func(t *testing.T) {
		callerCtx, callerCancel := context.WithTimeout(context.Background(), time.Hour)
		defer callerCancel()
		callerDeadline, _ := callerCtx.Deadline()
		ctx, cancel := withRequestTimeout(callerCtx, time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.Equal(t, callerDeadline, deadline)
	})
	t.Run("no timeout", func(t *testing.T) {
		ctx, cancel := withRequestTimeout(context.Background(), 0)
		defer cancel()
		_, ok := ctx.Deadline()
		assert.False(t, ok)
	})
}

// A request of the connect handshake waits at most request-timeout-ms, as in plc4j, also when the
// handshake as a whole has a longer deadline (five request timeouts).
func TestAHandshakeRequestIsBoundByTheRequestTimeout(t *testing.T) {
	codec := &silentCodec{deadlines: make(chan time.Time, 1)}
	handshakeCtx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()

	started := time.Now()
	_, err := sendRequestAndWait(handshakeCtx, zerolog.Nop(), codec, 50*time.Millisecond, "list_services", nil,
		func(spi.Message) bool { return true })
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	deadline := <-codec.deadlines
	assert.WithinDuration(t, started.Add(50*time.Millisecond), deadline, time.Second)
}

// Closing the driver fails the requests still queued in its transaction manager. A read queued
// there must end then, also when its caller gave it no deadline.
func TestSendTransactedRequestAndWait_aQueuedRequestEndsWhenTheTransactionManagerCloses(t *testing.T) {
	t.Skip("fails until the fix lands: sendTransactedRequestAndWait only waits for the runnable, which a closed manager never runs")
	tm := transactions.NewRequestTransactionManager(1)
	codec := &silentCodec{deadlines: make(chan time.Time, 2)}
	log := zerolog.Nop()

	// The first request takes the manager's only slot and is never answered.
	firstDone := make(chan error, 1)
	go func() {
		_, err := sendTransactedRequestAndWait(context.Background(), log, codec, tm, time.Minute, "first", nil, nil)
		firstDone <- err
	}()
	<-codec.deadlines
	// The second waits for the slot.
	secondDone := make(chan error, 1)
	go func() {
		_, err := sendTransactedRequestAndWait(context.Background(), log, codec, tm, time.Minute, "second", nil, nil)
		secondDone <- err
	}()
	time.Sleep(100 * time.Millisecond)

	require.NoError(t, tm.Close())

	for name, done := range map[string]chan error{"first": firstDone, "second": secondDone} {
		select {
		case err := <-done:
			assert.Error(t, err, name)
		case <-time.After(3 * time.Second):
			assert.Failf(t, "the request did not end", "the %s request did not end after the transaction manager closed", name)
		}
	}
}
