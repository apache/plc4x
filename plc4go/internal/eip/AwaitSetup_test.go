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
	"encoding/binary"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// connectionBehind builds a Connection on the real eip message codec, talking to device over the
// test transport, whose Connect leaves the setup running in the background (driver testsuite).
// Capability probing is left out: the setup ends with the registered session.
func connectionBehind(t *testing.T, device *scriptedDevice, requestTimeout time.Duration) *Connection {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance := transportInstance.(*test.TransportInstance)
	testTransportInstance.SetWriteInterceptor(device.intercept)
	codec := NewMessageCodec(testTransportInstance, binary.LittleEndian, _options...)
	tm := transactions.NewRequestTransactionManager(1, _options...)
	t.Cleanup(func() {
		_ = tm.Close()
		_ = codec.Disconnect()
	})
	configuration := Configuration{requestTimeout: requestTimeout, forceUnconnectedOperation: true}
	driverContext, err := NewDriverContext(configuration)
	require.NoError(t, err)
	driverContext.awaitSetupComplete = false
	return NewConnection(codec, configuration, driverContext, NewTagHandler(), tm, map[string][]string{}, _options...)
}

// Connect returns while the setup still runs, and AwaitSetupComplete waits for it: the session the
// setup registered is there once it returns. The driver testsuite waits for it before it sends the
// requests of a testcase; a read sent before the setup had handled the ForwardOpen answer went out
// without the connection id.
func TestConnection_awaitSetupCompleteWaitsForTheSetupConnectLeftRunning(t *testing.T) {
	release := make(chan struct{})
	device := &scriptedDevice{answer: func(_ int, request readWriteModel.EipPacket) []readWriteModel.EipPacket {
		// Holds the setup until the test lets the device answer.
		<-release
		switch request.(type) {
		case readWriteModel.ListServicesRequest:
			return []readWriteModel.EipPacket{readWriteModel.NewListServicesResponse(0, 0, []byte(DefaultSenderContext), 0, nil)}
		case readWriteModel.EipConnectionRequest:
			return []readWriteModel.EipPacket{readWriteModel.NewEipConnectionResponse(scriptedSessionHandle, 0, []byte(DefaultSenderContext), 0)}
		}
		return nil
	}}
	connection := connectionBehind(t, device, 10*time.Second)

	require.NoError(t, connection.Connect(t.Context()))
	awaited := make(chan error, 1)
	go func() {
		awaited <- connection.AwaitSetupComplete(t.Context())
	}()
	select {
	case err := <-awaited:
		t.Fatalf("AwaitSetupComplete returned (%v) before the device answered", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	require.NoError(t, <-awaited)
	assert.Equal(t, scriptedSessionHandle, connection.sessionState.sessionHandle)
}

// A setup that fails in the background is reported by AwaitSetupComplete.
func TestConnection_awaitSetupCompleteReturnsTheErrorOfTheSetup(t *testing.T) {
	silent := &scriptedDevice{answer: func(int, readWriteModel.EipPacket) []readWriteModel.EipPacket { return nil }}
	connection := connectionBehind(t, silent, 50*time.Millisecond)

	require.NoError(t, connection.Connect(t.Context()))

	err := connection.AwaitSetupComplete(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "error listing services")
}
