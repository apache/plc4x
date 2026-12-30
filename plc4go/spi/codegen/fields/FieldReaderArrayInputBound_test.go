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

package fields

import (
	"context"
	io2 "io"
	"math"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/codegen/io"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// A count or a length read from the wire that cannot fit in what is left of the input fails before the
// first element is read, with the end of input its element reads would have run into.

func posInBits(t *testing.T, readBuffer utils.ReadBuffer) uint64 {
	t.Helper()
	return readBuffer.(interface{ GetPosInBits() uint64 }).GetPosInBits()
}

func assertRefusedBeforeReading(t *testing.T, readBuffer utils.ReadBuffer, err error) {
	t.Helper()
	require.Error(t, err)
	assert.ErrorIs(t, err, io2.EOF, "an input too short for the array must read like any other end of input")
	assert.Contains(t, err.Error(), "announces")
	assert.Zero(t, posInBits(t, readBuffer), "elements were read although the array could not fit")
}

func TestReadFieldCount_SimpleElementsBeyondTheInput(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	_, err := NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldCount(t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), 17)
	assertRefusedBeforeReading(t, readBuffer, err)
}

func TestReadFieldCount_LargestCountBeyondTheInput(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	_, err := NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldCount(t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), math.MaxInt64)
	assertRefusedBeforeReading(t, readBuffer, err)
}

func TestReadFieldCount_OneBitElementsThatFit(t *testing.T) {
	// The bound is a bit per element, whatever the declared width: eight booleans fit in a byte.
	readBuffer := utils.NewReadBufferByteBased([]byte{0xA5})
	result, err := NewFieldReaderArray[bool](zerolog.Nop()).ReadFieldCount(t.Context(), "items", io.ReadBoolean(readBuffer), 8)
	require.NoError(t, err)
	assert.Len(t, result, 8)
}

func TestReadFieldCount_StringElementsBeyondTheInput(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{'a', 'b'})
	_, err := NewFieldReaderArray[string](zerolog.Nop()).ReadFieldCount(t.Context(), "items", io.ReadString(readBuffer, 8), 17)
	assertRefusedBeforeReading(t, readBuffer, err)
}

func TestReadFieldCount_EnumElementsBeyondTheInput(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01})
	enumReader := io.ReadEnum(func(value uint8) (string, bool) { return "VALUE", true }, io.ReadUnsignedByte(readBuffer, 8))
	_, err := NewFieldReaderArray[string](zerolog.Nop()).ReadFieldCount(t.Context(), "items", enumReader, 9)
	assertRefusedBeforeReading(t, readBuffer, err)
}

func TestReadFieldCount_ComplexElementsAreNotBoundedByTheInput(t *testing.T) {
	// A complex element may read nothing (all its fields optional and absent), so the count alone ends
	// the array.
	reader, dataReader := newArrayReader(consumesNothing)
	result, err := reader.ReadFieldCount(t.Context(), "items", dataReader, 3)
	require.NoError(t, err)
	assert.Len(t, result, 3)
}

func TestReadFieldLength_BeyondTheInput(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	_, err := NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldLength(t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), 3)
	assertRefusedBeforeReading(t, readBuffer, err)
}

func TestReadFieldLength_ThatFits(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	result, err := NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldLength(t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), 2)
	require.NoError(t, err)
	assert.Equal(t, []uint8{1, 2}, result)
}

func TestReadFieldLength_UpToTheEndFromAnUnalignedPosition(t *testing.T) {
	// The length counts whole bytes from the byte the read position is in, as the loop does.
	readBuffer := utils.NewReadBufferByteBased([]byte{0x12, 0x34})
	_, err := readBuffer.ReadUint8("nibble", 4)
	require.NoError(t, err)
	result, err := NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldLength(t.Context(), "items", io.ReadUnsignedByte(readBuffer, 4), 2)
	require.NoError(t, err)
	assert.Equal(t, []uint8{2, 3, 4}, result)
}

func TestReadFieldCount_BeyondTheInputReadsAsAnAbsentOptionalField(t *testing.T) {
	// As before the bound, an array that runs past the end of an optional field's data leaves the field
	// absent rather than failing the message.
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	arrayReader := io.ReadComplex(func(ctx context.Context, rb utils.ReadBuffer) ([]uint8, error) {
		return NewFieldReaderArray[uint8](zerolog.Nop()).ReadFieldCount(ctx, "items", io.ReadUnsignedByte(rb, 8), 1000)
	}, readBuffer)
	value, err := NewFieldReaderOptional[[]uint8](zerolog.Nop()).ReadOptionalField(t.Context(), "optional", arrayReader, true)
	require.NoError(t, err)
	assert.Nil(t, value)
}

func TestReadFieldCount_MinusOneIsANullArray(t *testing.T) {
	// The generated code passes a signed count converted to uint64.
	count := int32(-1)
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
	result, err := ReadCountArrayField[uint8](t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), uint64(count))
	require.NoError(t, err)
	assert.Nil(t, result)
	assert.Zero(t, posInBits(t, readBuffer), "a null array reads nothing")
}

func TestReadFieldCount_OtherNegativeCountsFail(t *testing.T) {
	for _, count := range []int64{-2, math.MinInt32, math.MinInt64} {
		readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02})
		_, err := ReadCountArrayField[uint8](t.Context(), "items", io.ReadUnsignedByte(readBuffer, 8), uint64(count))
		assert.Error(t, err, "count %d", count)
		assert.Zero(t, posInBits(t, readBuffer))
	}
}
