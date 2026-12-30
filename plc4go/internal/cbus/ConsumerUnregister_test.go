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

package cbus

import (
	"testing"
	"time"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A consumer that unregisters itself when it gets an event (a one-shot listener) is a normal use
// of the API. Handing it the event must not wait forever for the lock the hand-over holds.
func TestSubscriber_aConsumerMayUnregisterItselfWhileHandlingAnEvent(t *testing.T) {
	t.Skip("fails until the fix lands: handleMonitoredSAL calls the consumers under consumersMutex.RLock and Unregister takes consumersMutex.Lock")
	subscriber := NewSubscriber(func(*Subscriber) {}, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
	handle := NewSubscriptionHandle(nil, "sal", NewSALMonitorTag(nil, nil, 1), apiModel.SubscriptionEvent, 0)
	var registration apiModel.PlcConsumerRegistration
	registration = subscriber.Register(func(apiModel.PlcSubscriptionEvent) {
		registration.Unregister()
	}, []apiModel.PlcSubscriptionHandle{handle})
	sal := readWriteModel.NewMonitoredSALShortFormBasicMode(0, 0, nil, nil, nil, readWriteModel.ApplicationIdContainer_LIGHTING_38,
		readWriteModel.NewSALDataLighting(nil, readWriteModel.NewLightingDataOn(readWriteModel.LightingCommandTypeContainer_LightingCommandOn, 2)))

	handled := make(chan struct{})
	go func() {
		defer close(handled)
		subscriber.handleMonitoredSAL(sal)
	}()
	select {
	case <-handled:
	case <-time.After(2 * time.Second):
		t.Fatal("handing the event to a consumer that unregisters itself did not end")
	}
}
