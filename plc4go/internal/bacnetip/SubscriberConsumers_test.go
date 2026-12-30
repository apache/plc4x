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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
)

// newCOVFixture returns a subscriber with one handle (process id 99, analog input 1) and a
// COV notification for it.
func newCOVFixture(t *testing.T) (*Subscriber, apiModel.PlcSubscriptionHandle, readWriteModel.BACnetUnconfirmedServiceRequestUnconfirmedCOVNotification) {
	t.Helper()
	s := newTestSubscriber(t)
	s.log = zerolog.Nop()
	objType := readWriteModel.BACnetObjectType_ANALOG_INPUT
	handle := NewSubscriptionHandle(s, "temp", &plcTag{ObjectId: objectId{ObjectIdType: &objType, ObjectIdInstance: 1}}, apiModel.SubscriptionChangeOfState, 0)
	handle.subscriberProcessId = 99
	s.storeHandle(handle)
	return s, handle.DefaultPlcSubscriptionHandle, buildCOVNotification(99, 1234, objType, 1, 24.1)
}

// The consumers were read when a COV notification came in and written by Register and
// Unregister without a lock: an application (un)registering a consumer while a notification
// was delivered ended the process with "concurrent map iteration and map write". Run with
// -race, which reports the unsynchronised access even when the timing does not hit it.
func TestSubscriber_registerWhileNotificationsAreDelivered(t *testing.T) {
	s, handle, notification := newCOVFixture(t)
	var delivered atomic.Int64
	consumer := func(apiModel.PlcSubscriptionEvent) { delivered.Add(1) }
	baseline := s.Register(consumer, []apiModel.PlcSubscriptionHandle{handle})
	defer s.Unregister(baseline)

	// Several goroutines on each side, so the unsynchronised access also ends the run without
	// -race nearly every time.
	const goroutines, rounds = 4, 5000
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			<-start
			for range rounds {
				s.Unregister(s.Register(consumer, []apiModel.PlcSubscriptionHandle{handle}))
			}
		})
		wg.Go(func() {
			<-start
			for range rounds {
				s.HandleUnconfirmedCOVNotification(notification)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.GreaterOrEqual(t, delivered.Load(), int64(goroutines*rounds), "the baseline consumer gets every notification")
}

// A consumer may unregister itself (or register another one) while it is being called: the
// consumers are not called with the lock held.
func TestSubscriber_consumerUnregistersItselfDuringDelivery(t *testing.T) {
	s, handle, notification := newCOVFixture(t)
	var registration apiModel.PlcConsumerRegistration
	var calls atomic.Int64
	registration = s.Register(func(apiModel.PlcSubscriptionEvent) {
		calls.Add(1)
		s.Unregister(registration)
		s.Unregister(s.Register(func(apiModel.PlcSubscriptionEvent) {}, []apiModel.PlcSubscriptionHandle{handle}))
	}, []apiModel.PlcSubscriptionHandle{handle})

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.HandleUnconfirmedCOVNotification(notification)
		s.HandleUnconfirmedCOVNotification(notification)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("delivering the notification deadlocked")
	}
	assert.Equal(t, int64(1), calls.Load(), "an unregistered consumer gets no further notification")
}

// The connection handed an incoming COV notification to its subscribers while reading their
// list without the lock that Subscribe takes to add one: a subscription made while a
// notification came in was a data race on that list. Run with -race.
func TestConnection_subscribeWhileNotificationsAreRouted(t *testing.T) {
	s, handle, notification := newCOVFixture(t)
	conn := s.connection
	conn.log = zerolog.Nop()
	var delivered atomic.Int64
	s.Register(func(apiModel.PlcSubscriptionEvent) { delivered.Add(1) }, []apiModel.PlcSubscriptionHandle{handle})
	conn.addSubscriber(s)
	message := wrapAPDU(readWriteModel.NewAPDUUnconfirmedRequest(notification), false, nil)

	// Few rounds: every added subscriber makes each later delivery longer.
	const goroutines, rounds = 2, 200
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			<-start
			for range rounds {
				conn.addSubscriber(NewSubscriber(conn))
			}
		})
		wg.Go(func() {
			<-start
			for range rounds {
				conn.routeIncomingMessage(message)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.Equal(t, int64(goroutines*rounds), delivered.Load(), "every notification reaches the subscriber")
}

// A COV notification reached every consumer registered with the subscriber, whatever handle it
// had registered for, so a consumer of one tag got the values of the other tags of the same
// subscription request as well. It now reaches only the consumers of its handle; a handle is
// matched whether the consumer registered through the handle (handle.Register, what a
// pre-registered consumer does) or with the handle the subscription response returned.
func TestSubscriber_notificationReachesOnlyTheConsumersOfItsHandle(t *testing.T) {
	s := newTestSubscriber(t)
	s.log = zerolog.Nop()
	objType := readWriteModel.BACnetObjectType_ANALOG_INPUT
	newHandle := func(name string, processId, instance uint32) *SubscriptionHandle {
		handle := NewSubscriptionHandle(s, name, &plcTag{ObjectId: objectId{ObjectIdType: &objType, ObjectIdInstance: instance}}, apiModel.SubscriptionChangeOfState, 0)
		handle.subscriberProcessId = processId
		s.storeHandle(handle)
		return handle
	}
	first, second := newHandle("first", 1, 10), newHandle("second", 2, 20)

	gotFirst, gotSecond, gotBoth := &captureConsumer{}, &captureConsumer{}, &captureConsumer{}
	first.Register(gotFirst.consume)
	s.Register(gotSecond.consume, []apiModel.PlcSubscriptionHandle{second.DefaultPlcSubscriptionHandle})
	s.Register(gotBoth.consume, []apiModel.PlcSubscriptionHandle{first, second.DefaultPlcSubscriptionHandle})

	s.HandleUnconfirmedCOVNotification(buildCOVNotification(1, 1234, objType, 10, 1.5))
	require.Len(t, gotFirst.events, 1)
	assert.InDelta(t, 1.5, gotFirst.events[0].GetValue("first").GetFloat32(), 1e-3)
	assert.Empty(t, gotSecond.events, "the first tag's notification must not reach the second tag's consumer")
	assert.Len(t, gotBoth.events, 1)

	s.HandleUnconfirmedCOVNotification(buildCOVNotification(2, 1234, objType, 20, 2.5))
	assert.Len(t, gotFirst.events, 1, "the second tag's notification must not reach the first tag's consumer")
	require.Len(t, gotSecond.events, 1)
	assert.InDelta(t, 2.5, gotSecond.events[0].GetValue("second").GetFloat32(), 1e-3)
	assert.Len(t, gotBoth.events, 2)
}
