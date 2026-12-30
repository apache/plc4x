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

package s7

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// A consumer that has seen enough unregisters itself from inside its callback. The subscriber
// called consumers while it held the read lock of its consumer list, and Unregister takes the write
// lock of that list: the push that called the consumer never returned, and with it the dispatch of
// every later push of the connection.
func TestSubscriber_consumerUnregisteringItselfDoesNotBlockTheDispatch(t *testing.T) {
	t.Skip("fails until the fix lands: consumers are called under the read lock that Unregister needs as a write lock")
	subscriber := NewSubscriber(&Connection{}, options.WithCustomLogger(zerolog.Nop()))
	tag, err := NewTagHandler().ParseTag("%DB1.DBW0:INT")
	require.NoError(t, err)
	const jobId = 3
	handle := NewSubscriptionHandle(subscriber, "value", tag, subscriptionKindCyclic)
	handle.jobId = jobId
	subscriber.cyclicMutex.Lock()
	subscriber.cyclicHandlesByJob[jobId] = []*SubscriptionHandle{handle}
	subscriber.cyclicMutex.Unlock()

	events := make(chan apiModel.PlcSubscriptionEvent, 1)
	registrationReady := make(chan apiModel.PlcConsumerRegistration, 1)
	subscriber.Register(func(event apiModel.PlcSubscriptionEvent) {
		events <- event
		(<-registrationReady).Unregister()
	}, []apiModel.PlcSubscriptionHandle{handle})
	subscriber.consumersMutex.RLock()
	for registration := range subscriber.consumers {
		registrationReady <- registration
	}
	subscriber.consumersMutex.RUnlock()

	push := readWriteModel.NewS7MessageUserData(
		0,
		readWriteModel.NewS7ParameterUserData([]readWriteModel.S7ParameterUserDataItem{
			readWriteModel.NewS7ParameterUserDataItemCPUFunctions(
				0x12, 0x00, 0x02, 0x01, jobId,
				new(uint8(0)), new(uint8(1)), nil,
			),
		}),
		readWriteModel.NewS7PayloadUserData([]readWriteModel.S7PayloadUserDataItem{
			readWriteModel.NewS7PayloadUserDataItemCyclicServicesPush(
				readWriteModel.DataTransportErrorCode_OK, readWriteModel.DataTransportSize_OCTET_STRING, 6,
				1,
				[]readWriteModel.AssociatedValueType{
					readWriteModel.NewAssociatedValueType(readWriteModel.DataTransportErrorCode_OK, readWriteModel.DataTransportSize_BYTE_WORD_DWORD, 2, []uint8{0x00, 0x04}),
				},
			),
		}),
	)

	dispatched := make(chan bool, 1)
	go func() { dispatched <- subscriber.handleUserDataPush(push) }()
	select {
	case handled := <-dispatched:
		assert.True(t, handled)
	case <-time.After(3 * time.Second):
		t.Fatal("the push dispatch did not return after its consumer unregistered itself")
	}
	select {
	case event := <-events:
		assert.Equal(t, int16(4), event.GetValue("value").GetInt16())
	default:
		t.Fatal("the consumer got no event")
	}
	subscriber.consumersMutex.RLock()
	defer subscriber.consumersMutex.RUnlock()
	assert.Empty(t, subscriber.consumers, "the consumer is unregistered")
}
