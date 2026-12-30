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

package iec608705104

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A consumer closes the connection when it sees an event. Consumers run on the connection's incoming worker
// (Connection.go startIncomingWorker -> handleDataFrame -> Subscriber.go publish), and Close waits for that
// worker (Connection.go Close, c.wg.Wait()), so Close called from a consumer waits for itself and never returns.
func TestSubscriber_aConsumerMayCloseTheConnection(t *testing.T) {
	t.Skip("fails until the fix lands: Close in internal/iec608705104/Connection.go waits for the incoming worker, which is the goroutine a consumer runs on")
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	codec := newStubCodec()
	// No Close in a cleanup: when the defect is present, Close never returns.
	connection := NewConnection(DefaultConfiguration(), codec, map[string][]string{}, NewTagHandler(_options...), _options...)
	completeHandshake(t, connection, codec)

	handle, responseCode := subscribe(t, connection, eventDriven, "breaker", "10/13")
	require.Equal(t, apiModel.PlcResponseCode_OK, responseCode)
	called := make(chan struct{}, 1)
	closed := make(chan error, 1)
	handle.Register(func(apiModel.PlcSubscriptionEvent) {
		called <- struct{}{}
		closed <- connection.Close()
	})

	pushAsdu(t, codec, 0, singlePointAsdu(13, 0x01))

	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("the consumer was not called")
	}
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Close called from a consumer did not return")
	}
}
