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

package modbus

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/modbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// The transaction identifier is what tells the response of one modbus TCP request from that of
// another, so two requests of a connection must not go out with the same one. Every read request
// built by the connection got a reader of its own whose counter started at zero, so every read went
// out with transaction identifier 1. A read that timed out and whose response the device sent late
// then answered the next read: the next read returned the value of the address the first one asked
// for, as a good value.
func TestConnection_readsGoOutWithTheirOwnTransactionIdentifier(t *testing.T) {
	t.Skip("fails until the fix lands: every read request of a connection goes out with transaction identifier 1")
	codec := newCaptureCodec(nil)
	connection := testConnection(DefaultConfiguration(), codec)

	read := func(address string) (<-chan apiModel.PlcReadRequestResult, readWriteModel.ModbusTcpADU, capturedHandlers) {
		t.Helper()
		request, err := connection.ReadRequestBuilder().AddTagAddress("value", address).Build()
		require.NoError(t, err)
		results := request.Execute(testutils.TestContext(t))
		select {
		case handlers := <-codec.handlers:
			adu, ok := handlers.message.(readWriteModel.ModbusTcpADU)
			require.True(t, ok, "expected a ModbusTcpADU, got %T", handlers.message)
			return results, adu, handlers
		case <-time.After(2 * time.Second):
			t.Fatal("the read never sent a request")
			return nil, nil, capturedHandlers{}
		}
	}

	// The first read gets no answer in time.
	firstResults, firstRequest, firstHandlers := read("holding-register:1:UINT")
	require.NoError(t, firstHandlers.handleError(utils.NewTimeoutError(time.Second)))
	select {
	case result := <-firstResults:
		require.Error(t, result.GetErr())
	case <-time.After(2 * time.Second):
		t.Fatal("the first read did not end")
	}

	// The second read asks for another address; the device's late answer to the first one arrives.
	secondResults, secondRequest, secondHandlers := read("holding-register:2:UINT")
	assert.NotEqual(t, firstRequest.GetTransactionIdentifier(), secondRequest.GetTransactionIdentifier(),
		"two requests of one connection went out with the same transaction identifier")
	lateResponse := readWriteModel.NewModbusTcpADU(firstRequest.GetTransactionIdentifier(), firstRequest.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x2A}))
	require.False(t, secondHandlers.acceptsMessage(lateResponse),
		"the second read takes the late response to the first one for its own")

	// Its own answer is the one it returns.
	require.NoError(t, secondHandlers.handleMessage(readWriteModel.NewModbusTcpADU(secondRequest.GetTransactionIdentifier(),
		secondRequest.GetUnitIdentifier(), readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x07}))))
	select {
	case result := <-secondResults:
		require.NoError(t, result.GetErr())
		assert.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"))
		assert.Equal(t, uint16(7), result.GetResponse().GetValue("value").GetUint16())
	case <-time.After(2 * time.Second):
		t.Fatal("the second read did not end")
	}
}
