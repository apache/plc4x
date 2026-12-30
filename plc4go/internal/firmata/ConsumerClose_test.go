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

package firmata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/firmata/readwrite/model"
)

// A consumer closes the connection when it sees an event. Consumers run on the connection's incoming worker
// (Connection.go startIncomingWorker -> handleIncomingMessage -> Subscriber.go), and Close waits for that
// worker (Connection.go Close, c.wg.Wait()), so Close called from a consumer waits for itself and never returns.
func TestSubscriber_aConsumerMayCloseTheConnection(t *testing.T) {
	t.Skip("fails until the fix lands: Close in internal/firmata/Connection.go waits for the incoming worker, which is the goroutine a consumer runs on")
	connection, _ := newTestConnection(t)
	handle, responseCode := subscribe(t, connection, "button", "digital:9")
	require.Equal(t, apiModel.PlcResponseCode_OK, responseCode)
	called := make(chan struct{}, 1)
	closed := make(chan error, 1)
	handle.Register(func(apiModel.PlcSubscriptionEvent) {
		called <- struct{}{}
		closed <- connection.Close()
	})
	// What Connect does after the transport is up: the worker hands incoming messages to the subscribers.
	connection.startIncomingWorker()

	// Port 1 covers pins 8 to 15; pin 9 is bit 1 of the port.
	select {
	case connection.messageCodec.GetDefaultIncomingMessageChannel() <- readWriteModel.NewFirmataMessageDigitalIO(1, []int8{0x02, 0x00}):
	case <-time.After(5 * time.Second):
		t.Fatal("the incoming worker did not take the message")
	}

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
