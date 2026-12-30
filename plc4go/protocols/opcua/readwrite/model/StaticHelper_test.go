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

package model

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/utils"
)

func serializePascalString(t *testing.T, value PascalString) []byte {
	t.Helper()
	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	require.NoError(t, value.SerializeWithWriteBuffer(t.Context(), buffer))
	return buffer.GetBytes()
}

func parsePascalString(t *testing.T, data []byte) PascalString {
	t.Helper()
	readBuffer := utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
	parsed, err := PascalStringParseWithBuffer(t.Context(), readBuffer)
	require.NoError(t, err)
	return parsed
}

// A null string - no value at all - is what every request header carries as its audit entry id.
// It is written as the length -1 with no bytes after it, as plc4j writes it.
func TestPascalString_nullIsWrittenAsLengthMinusOne(t *testing.T) {
	null := NewPascalString(nil)

	assert.Equal(t, []byte{0xff, 0xff, 0xff, 0xff}, serializePascalString(t, null))
	assert.Equal(t, int32(0), null.GetStringLength())
	assert.Nil(t, parsePascalString(t, []byte{0xff, 0xff, 0xff, 0xff}).GetStringValue(), "and read back as null")
}

// An empty string is a value, distinct from null: length 0, as plc4j writes it, and read back as "".
func TestPascalString_emptyIsWrittenAsLengthZero(t *testing.T) {
	empty := ""

	written := serializePascalString(t, NewPascalString(&empty))

	assert.Equal(t, []byte{0, 0, 0, 0}, written)
	parsed := parsePascalString(t, written).GetStringValue()
	require.NotNil(t, parsed)
	assert.Equal(t, "", *parsed)
}

func TestPascalString_valueIsWrittenWithItsByteLength(t *testing.T) {
	value := "grüß"

	written := serializePascalString(t, NewPascalString(&value))

	assert.Equal(t, append([]byte{6, 0, 0, 0}, []byte(value)...), written)
	assert.Equal(t, value, *parsePascalString(t, written).GetStringValue())
}

// An ExtensionObject built in code, two levels below ExtensionObject, answers what ExtensionObject
// asks of it. Its constructor used to leave ExtensionObject without the instance, so the first
// such question dereferenced nil.
func TestNullExtensionObjectWithMask_builtInCodeAnswersItsBaseType(t *testing.T) {
	null := NewNullExtensionObjectWithMask(NewExpandedNodeId(false, false, NewNodeIdTwoByte(0), nil, nil),
		NewExtensionObjectEncodingMask(false, false, false))

	assert.Equal(t, int32(0), null.GetExtensionId())
	assert.Nil(t, null.GetBody())
}

// The request header the driver builds for every request leaves the audit entry id null.
func TestRequestHeader_withANullAuditEntryIdSerializes(t *testing.T) {
	header := NewRequestHeader(NewNodeId(NewNodeIdTwoByte(0)), 0, 1, 0, NewPascalString(nil), 0,
		NewNullExtensionObjectWithMask(NewExpandedNodeId(false, false, NewNodeIdTwoByte(0), nil, nil),
			NewExtensionObjectEncodingMask(false, false, false)))
	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))

	require.NoError(t, header.SerializeWithWriteBuffer(t.Context(), buffer))

	written := buffer.GetBytes()
	// authenticationToken (2), timestamp (8), requestHandle (4), returnDiagnostics (4), then the
	// audit entry id.
	require.GreaterOrEqual(t, len(written), 22)
	assert.Equal(t, []byte{0xff, 0xff, 0xff, 0xff}, written[18:22])
}
