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

// Reads, writes and pings on one connection share a single transaction identifier counter so none
// of them collides with an earlier request of another kind, and a response carrying another
// request's identifier is rejected.
func TestConnection_readsWritesAndPingsShareOneTransactionIdentifierCounter(t *testing.T) {
	codec := newCaptureCodec(nil)
	connection := testConnection(DefaultConfiguration(), codec)

	// 1. Read
	readReq, err := connection.ReadRequestBuilder().AddTagAddress("v", "holding-register:1:UINT").Build()
	require.NoError(t, err)
	readResults := readReq.Execute(testutils.TestContext(t))
	readHandlers := <-codec.handlers
	readAdu := readHandlers.message.(readWriteModel.ModbusTcpADU)
	require.NoError(t, readHandlers.handleMessage(readWriteModel.NewModbusTcpADU(
		readAdu.GetTransactionIdentifier(), readAdu.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x01}))))
	require.NoError(t, (<-readResults).GetErr())

	// 2. Write
	writeReq, err := connection.WriteRequestBuilder().AddTagAddress("v", "holding-register:1:UINT", uint16(5)).Build()
	require.NoError(t, err)
	writeResults := writeReq.Execute(testutils.TestContext(t))
	writeHandlers := <-codec.handlers
	writeAdu := writeHandlers.message.(readWriteModel.ModbusTcpADU)
	assert.False(t, writeHandlers.acceptsMessage(readWriteModel.NewModbusTcpADU(
		readAdu.GetTransactionIdentifier(), writeAdu.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUWriteSingleRegisterResponse(0, 5))),
		"write must reject a response with the read's transaction identifier")
	require.NoError(t, writeHandlers.handleMessage(readWriteModel.NewModbusTcpADU(
		writeAdu.GetTransactionIdentifier(), writeAdu.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUWriteSingleRegisterResponse(0, 5))))
	require.NoError(t, (<-writeResults).GetErr())

	// 3. Ping
	pingDone := make(chan error, 1)
	go func() { pingDone <- connection.Ping(testutils.TestContext(t)) }()
	pingHandlers := <-codec.handlers
	pingAdu := pingHandlers.message.(readWriteModel.ModbusTcpADU)
	assert.False(t, pingHandlers.acceptsMessage(readWriteModel.NewModbusTcpADU(
		writeAdu.GetTransactionIdentifier(), pingAdu.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x00}))),
		"ping must reject a response with the write's transaction identifier")
	require.NoError(t, pingHandlers.handleMessage(readWriteModel.NewModbusTcpADU(
		pingAdu.GetTransactionIdentifier(), pingAdu.GetUnitIdentifier(),
		readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x00}))))
	require.NoError(t, <-pingDone)

	assert.Equal(t, uint16(1), readAdu.GetTransactionIdentifier())
	assert.Equal(t, uint16(2), writeAdu.GetTransactionIdentifier())
	assert.Equal(t, uint16(3), pingAdu.GetTransactionIdentifier())
}
