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
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/codegen/io"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// elementCap bounds how often a test element parser runs: an array read that would loop forever ends
// with errElementCap instead of hanging the test or filling the memory.
const elementCap = 1000

var errElementCap = errors.New("test element cap reached")

type elementParser func(ctx context.Context, rb utils.ReadBuffer) (uint8, error)

// capped wraps an element parser so that it gives up after elementCap calls.
func capped(parse elementParser) elementParser {
	calls := 0
	return func(ctx context.Context, rb utils.ReadBuffer) (uint8, error) {
		calls++
		if calls > elementCap {
			return 0, errElementCap
		}
		return parse(ctx, rb)
	}
}

// consumesNothing parses an element without reading anything, like a type whose fields are all
// optional and absent.
func consumesNothing(context.Context, utils.ReadBuffer) (uint8, error) {
	return 0, nil
}

// rewinds reads a byte and moves the cursor back to the start of the buffer once it is past the
// first byte, so the next element starts before the current one did.
func rewinds(_ context.Context, rb utils.ReadBuffer) (uint8, error) {
	value, err := rb.ReadUint8("value", 8)
	if err != nil {
		return 0, err
	}
	if rb.GetPos() >= 2 {
		rb.Reset(0)
	}
	return value, nil
}

// readsNibble reads one 4-bit element: the byte position does not move for every element.
func readsNibble(_ context.Context, rb utils.ReadBuffer) (uint8, error) {
	return rb.ReadUint8("value", 4)
}

func newArrayReader(parse elementParser, data ...byte) (*FieldReaderArray[uint8], io.DataReader[uint8]) {
	readBuffer := utils.NewReadBufferByteBased(data)
	return NewFieldReaderArray[uint8](zerolog.Nop()), io.NewDataReaderComplexDefault[uint8](capped(parse), readBuffer)
}

func never() bool { return false }

func assertNoProgressError(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.NotErrorIs(t, err, errElementCap, "the array read looped until the test cap stopped it")
	assert.Contains(t, err.Error(), "items")
	assert.Contains(t, err.Error(), "did not advance")
}

func TestReadFieldTerminated_ElementWithoutProgress(t *testing.T) {
	reader, dataReader := newArrayReader(consumesNothing, 0x01, 0x02)
	_, err := reader.ReadFieldTerminated(t.Context(), "items", dataReader, never)
	assertNoProgressError(t, err)
}

func TestReadFieldTerminated_ElementMovingBackwards(t *testing.T) {
	reader, dataReader := newArrayReader(rewinds, 0x01, 0x02, 0x03, 0x04)
	_, err := reader.ReadFieldTerminated(t.Context(), "items", dataReader, never)
	assertNoProgressError(t, err)
}

func TestReadFieldTerminated_SubByteElements(t *testing.T) {
	reader, dataReader := newArrayReader(readsNibble, 0x12, 0x34)
	readBuffer := dataReader.GetReadBuffer()
	result, err := reader.ReadFieldTerminated(t.Context(), "items", dataReader, func() bool { return !readBuffer.HasMore(4) })
	require.NoError(t, err)
	assert.Equal(t, []uint8{1, 2, 3, 4}, result)
}

func TestReadFieldLength_ElementWithoutProgress(t *testing.T) {
	reader, dataReader := newArrayReader(consumesNothing, 0x01, 0x02)
	_, err := reader.ReadFieldLength(t.Context(), "items", dataReader, 2)
	assertNoProgressError(t, err)
}

func TestReadFieldLength_ElementMovingBackwards(t *testing.T) {
	reader, dataReader := newArrayReader(rewinds, 0x01, 0x02, 0x03, 0x04)
	_, err := reader.ReadFieldLength(t.Context(), "items", dataReader, 4)
	assertNoProgressError(t, err)
}

func TestReadFieldLength_SubByteElements(t *testing.T) {
	reader, dataReader := newArrayReader(readsNibble, 0x12, 0x34)
	result, err := reader.ReadFieldLength(t.Context(), "items", dataReader, 2)
	require.NoError(t, err)
	assert.Equal(t, []uint8{1, 2, 3, 4}, result)
}

func TestReadFieldCount_ElementMovingBackwards(t *testing.T) {
	reader, dataReader := newArrayReader(rewinds, 0x01, 0x02, 0x03, 0x04)
	_, err := reader.ReadFieldCount(t.Context(), "items", dataReader, 1_000_000)
	assertNoProgressError(t, err)
}

func TestReadFieldCount_EmptyElementsAreCounted(t *testing.T) {
	// An element of a counted array may legitimately be empty: the count, not the data, ends the array.
	reader, dataReader := newArrayReader(consumesNothing)
	result, err := reader.ReadFieldCount(t.Context(), "items", dataReader, 3)
	require.NoError(t, err)
	assert.Len(t, result, 3)
}

func TestReadManualArrayField_ElementMovingBackwards(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02, 0x03, 0x04})
	parse := capped(rewinds)
	_, err := NewFieldReaderManualArray[uint8](zerolog.Nop()).ReadManualArrayField(t.Context(), "items", readBuffer,
		func([]uint8) bool { return false },
		func(ctx context.Context) (uint8, error) { return parse(ctx, readBuffer) })
	assertNoProgressError(t, err)
}

func TestReadManualByteArrayField_ElementMovingBackwards(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01, 0x02, 0x03, 0x04})
	parse := capped(rewinds)
	_, err := NewFieldReaderManualArray[byte](zerolog.Nop()).ReadManualByteArrayField(t.Context(), "items", readBuffer,
		func([]byte) bool { return false },
		func(ctx context.Context) (byte, error) { return parse(ctx, readBuffer) })
	assertNoProgressError(t, err)
}

func TestReadManualArrayField_ElementWithoutProgress(t *testing.T) {
	// A parse supplier that swallows a read error and reports a value reads nothing; data is left,
	// so only the progress check ends the array.
	readBuffer := utils.NewReadBufferByteBased([]byte{0x01})
	parse := capped(consumesNothing)
	_, err := NewFieldReaderManualArray[uint8](zerolog.Nop()).ReadManualArrayField(t.Context(), "items", readBuffer,
		func([]uint8) bool { return false },
		func(ctx context.Context) (uint8, error) { return parse(ctx, readBuffer) })
	assertNoProgressError(t, err)
}
