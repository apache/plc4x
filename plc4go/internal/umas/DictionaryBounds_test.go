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

package umas

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/umas/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// structTypesFixture is a PLC whose datatype dictionary declares count struct types of three DINT
// members each, and one symbol.
func structTypesFixture(count int) plcFixture {
	fixture := plcFixture{
		typeDefinitions: map[uint16][]byte{},
		symbols:         []symbolRecord{{name: "g_r32", dataType: typeIdReal, block: 2, offset: 0x10}},
	}
	for i := range count {
		fixture.datatypes = append(fixture.datatypes, datatypeRecord{name: fmt.Sprintf("ST_%d", i), dataSize: 12, classIdentifier: 2})
		fixture.typeDefinitions[customTypeIdBase+uint16(i)] = udtDefinitionPayload(
			udtMember{name: "a", dataType: typeIdDint, offset: 0},
			udtMember{name: "b", dataType: typeIdDint, offset: 4},
			udtMember{name: "c", dataType: typeIdDint, offset: 8})
	}
	return fixture
}

// connectWithDictionaryLimits connects with the given dictionary limits and plays the PLC: it
// answers the datatype dictionary and then expects exactly resolved type definition requests before
// the symbol table request.
func connectWithDictionaryLimits(t *testing.T, limits dictionaryLimits, fixture plcFixture, resolved int) *Connection {
	t.Helper()
	connection, codec := newTestConnection(t, DefaultConfiguration())
	connection.dictionaryLimits = limits
	connectResult := connect(t, connection)
	runHandshakeWithoutDictionary(t, codec)

	request := codec.nextRequest(t)
	codec.answerWith(t, request, readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, datatypeDictionaryPayload(fixture.datatypes...)))
	for i := range resolved {
		request = codec.nextRequest(t)
		typeRequest, ok := request.item(t).(readWriteModel.UmasPDUReadUnlocatedVariableNamesRequest)
		require.True(t, ok, "expected a type definition request, got %T", request.item(t))
		typeId := customTypeIdBase + uint16(i)
		require.Equal(t, typeId, typeRequest.GetBlockNo())
		codec.answerWith(t, request, readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
			0, fixture.typeDefinitions[typeId]))
	}
	request = codec.nextRequest(t)
	symbolRequest, ok := request.item(t).(readWriteModel.UmasPDUReadUnlocatedVariableNamesRequest)
	require.True(t, ok, "expected the symbol table request, got %T", request.item(t))
	if symbolRequest.GetBlockNo() != symbolTableBlockNumber {
		// Answer it anyway, so the connect finishes and the failure is the one above.
		codec.answerWith(t, request, readWriteModel.NewUmasPDUErrorResponse(0, []byte{0x01}))
		require.Equal(t, symbolTableBlockNumber, symbolRequest.GetBlockNo(),
			"after %d type definitions the symbol table is next", resolved)
	}
	codec.answerWith(t, request, readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, symbolTablePayload(fixture.symbols...)))
	requireConnected(t, connectResult)
	return connection
}

func knownCustomTypes(connection *Connection, count int) int {
	known := 0
	for i := range count {
		if _, ok := connection.session.customType(customTypeIdBase + uint16(i)); ok {
			known++
		}
	}
	return known
}

// A dictionary download sends at most so many type definition requests; the types after them are
// left unresolved, and the symbols still load.
func TestDictionary_TypeDefinitionRequestsAreBounded(t *testing.T) {
	limits := defaultDictionaryLimits
	limits.typeDefinitions = 3
	connection := connectWithDictionaryLimits(t, limits, structTypesFixture(6), 3)
	assert.Equal(t, 3, knownCustomTypes(connection, 6))
	assert.True(t, connection.session.hasSymbols())
}

// The members of all type definitions together are bounded: the definition that would go past the
// bound is not kept, and no further one is requested.
func TestDictionary_TypeMembersAreBounded(t *testing.T) {
	limits := defaultDictionaryLimits
	limits.typeMembers = 5
	connection := connectWithDictionaryLimits(t, limits, structTypesFixture(6), 2)
	assert.Equal(t, 1, knownCustomTypes(connection, 6))
	assert.True(t, connection.session.hasSymbols())
}

// So are the bytes of all type definitions together.
func TestDictionary_TypeDefinitionBytesAreBounded(t *testing.T) {
	fixture := structTypesFixture(6)
	limits := defaultDictionaryLimits
	limits.typeDefinitionBytes = 2*len(fixture.typeDefinitions[customTypeIdBase]) + 1
	connection := connectWithDictionaryLimits(t, limits, fixture, 3)
	assert.Equal(t, 2, knownCustomTypes(connection, 6))
	assert.True(t, connection.session.hasSymbols())
}

// Within the bounds every type is resolved.
func TestDictionary_TypesWithinTheBoundsAreAllResolved(t *testing.T) {
	limits := dictionaryLimits{typeDefinitions: 6, typeDefinitionBytes: 1 << 20, typeMembers: 18}
	connection := connectWithDictionaryLimits(t, limits, structTypesFixture(6), 6)
	assert.Equal(t, 6, knownCustomTypes(connection, 6))
}

// A new download replaces the types of an earlier one instead of adding to them, so what the session
// holds stays within the bounds of one download.
func TestSession_NewDatatypeDictionaryForgetsTheOldTypes(t *testing.T) {
	s := newSession(DefaultUmasOptions().MaxFrameSize)
	s.setStructType(customTypeIdBase+7, "OLD", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(typeIdDint, 0, 0, 0, "a"),
	})
	s.setArrayType(customTypeIdBase+8, "OLD_ARRAY", typeIdDint, nil)
	s.setDataTypes(nil)
	_, known := s.customType(customTypeIdBase + 7)
	assert.False(t, known)
	_, known = s.customType(customTypeIdBase + 8)
	assert.False(t, known)
}

// A download whose context ends stops instead of going on through the remaining types.
func TestDictionary_DownloadStopsWhenItsContextEnds(t *testing.T) {
	connection, codec := newTestConnection(t, DefaultConfiguration())
	connectResult := connect(t, connection)
	runHandshakeWithoutDictionary(t, codec)
	// The download during connect is refused, so the one below is the only one.
	codec.answerWith(t, codec.nextRequest(t), readWriteModel.NewUmasPDUErrorResponse(0, []byte{0x01}))
	requireConnected(t, connectResult)

	fixture := structTypesFixture(6)
	ctx, cancel := context.WithCancel(testutils.TestContext(t))
	defer cancel()
	loadResult := make(chan error, 1)
	go func() { loadResult <- connection.loadDataDictionary(ctx) }()
	codec.answerWith(t, codec.nextRequest(t), readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, datatypeDictionaryPayload(fixture.datatypes...)))
	request := codec.nextRequest(t)
	cancel()
	codec.answerWith(t, request, readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, fixture.typeDefinitions[customTypeIdBase]))

	select {
	case err := <-loadResult:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Contains(t, err.Error(), "custom types")
	case <-time.After(5 * time.Second):
		t.Fatal("the download did not stop")
	}
	select {
	case request := <-codec.requests:
		t.Fatalf("the download went on with %T", request.item(t))
	default:
	}
}

// Two browses that find no dictionary download it once: the second waits for the first and then
// uses what it downloaded.
func TestDictionary_ConcurrentBrowsesDownloadOnce(t *testing.T) {
	connection, codec := newTestConnection(t, DefaultConfiguration())
	connectResult := connect(t, connection)
	runHandshakeWithoutDictionary(t, codec)
	codec.answerWith(t, codec.nextRequest(t), readWriteModel.NewUmasPDUErrorResponse(0, []byte{0x01}))
	requireConnected(t, connectResult)

	fixture := defaultFixture()
	first := make(chan error, 1)
	go func() { first <- connection.ensureDataDictionary(testutils.TestContext(t)) }()
	// The first one is downloading, so it holds the dictionary mutex.
	request := codec.nextRequest(t)
	second := make(chan error, 1)
	go func() { second <- connection.ensureDataDictionary(testutils.TestContext(t)) }()
	// Give the second one time to find no symbols and wait for the mutex.
	time.Sleep(100 * time.Millisecond)

	codec.answerWith(t, request, readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, datatypeDictionaryPayload(fixture.datatypes...)))
	for i, datatype := range fixture.datatypes {
		if datatype.classIdentifier == 0 {
			continue
		}
		typeId := customTypeIdBase + uint16(i)
		codec.answerWith(t, codec.nextRequest(t), readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
			0, fixture.typeDefinitions[typeId]))
	}
	codec.answerWith(t, codec.nextRequest(t), readWriteModel.NewUmasPDUReadUnlocatedVariableResponse(
		0, symbolTablePayload(fixture.symbols...)))

	for _, result := range []chan error{first, second} {
		select {
		case err := <-result:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("a browse never got its dictionary")
		}
	}
	select {
	case request := <-codec.requests:
		// Answer it, so nothing is left waiting, and fail.
		codec.answerWith(t, request, readWriteModel.NewUmasPDUErrorResponse(0, []byte{0x01}))
		t.Fatalf("the dictionary was downloaded again with %T", request.item(t))
	default:
	}
}
