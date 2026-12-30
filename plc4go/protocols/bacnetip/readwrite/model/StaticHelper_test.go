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
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// readCap bounds the reads of a parse: a parse that would loop forever ends with errReadCap instead
// of hanging the test or filling the memory.
const readCap = 100_000

var errReadCap = errors.New("test read cap reached")

// cappedReadBuffer is a byte based read buffer that fails every read after readCap reads.
type cappedReadBuffer struct {
	utils.ReadBufferByteBased
	reads  int
	capHit bool
}

func newCappedReadBuffer(data []byte) *cappedReadBuffer {
	return &cappedReadBuffer{ReadBufferByteBased: utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.BigEndian))}
}

func (c *cappedReadBuffer) count() error {
	c.reads++
	if c.reads > readCap {
		c.capHit = true
		return errReadCap
	}
	return nil
}

// GetPosInBits forwards the bit position, which the array readers use to see progress.
func (c *cappedReadBuffer) GetPosInBits() uint64 {
	return c.ReadBufferByteBased.(interface{ GetPosInBits() uint64 }).GetPosInBits()
}

func (c *cappedReadBuffer) ReadBit(logicalName string, readerArgs ...utils.WithReaderArgs) (bool, error) {
	if err := c.count(); err != nil {
		return false, err
	}
	return c.ReadBufferByteBased.ReadBit(logicalName, readerArgs...)
}

func (c *cappedReadBuffer) ReadUint8(logicalName string, bitLength uint8, readerArgs ...utils.WithReaderArgs) (uint8, error) {
	if err := c.count(); err != nil {
		return 0, err
	}
	return c.ReadBufferByteBased.ReadUint8(logicalName, bitLength, readerArgs...)
}

func (c *cappedReadBuffer) ReadUint32(logicalName string, bitLength uint8, readerArgs ...utils.WithReaderArgs) (uint32, error) {
	if err := c.count(); err != nil {
		return 0, err
	}
	return c.ReadBufferByteBased.ReadUint32(logicalName, bitLength, readerArgs...)
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	data, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	require.NoError(t, err)
	return data
}

// readPropertyAck builds a BACnet/IP datagram with a ReadProperty ComplexACK of device 1 carrying the
// given property identifier (encoded context tag 1) and value bytes inside the opening and closing tag 3.
func readPropertyAck(t *testing.T, propertyIdentifier string, value string) []byte {
	t.Helper()
	body := mustDecodeHex(t, "0100"+"30010c"+"0c02000001"+propertyIdentifier+"3e"+value+"3f")
	frame := append(mustDecodeHex(t, "810a0000"), body...)
	binary.BigEndian.PutUint16(frame[2:], uint16(len(frame)))
	return frame
}

func TestParseReadPropertyAck_PropertyList(t *testing.T) {
	// A well-formed property list still parses.
	frame := readPropertyAck(t, "1a0173", "9100"+"914d")
	_, err := BVLCParseWithBuffer[BVLC](t.Context(), newCappedReadBuffer(frame))
	require.NoError(t, err)
}

func TestParseReadPropertyAck_PropertyListWithOversizedEnumeratedLength(t *testing.T) {
	// 14 two-byte property identifiers, then one that declares 34 bytes but carries the vendor
	// proprietary value 9999 in two bytes: the property identifier must not move the read position
	// back to the first element, which would read the same elements forever.
	frame := readPropertyAck(t, "1a0173", strings.Repeat("9100", 14)+"9522270f")
	readBuffer := newCappedReadBuffer(frame)
	_, err := BVLCParseWithBuffer[BVLC](t.Context(), readBuffer)
	require.Error(t, err)
	assert.False(t, readBuffer.capHit, "the parse looped until the test cap stopped it")
}

func TestParseReadPropertyAck_VirtualMacAddressTableWithUnexpectedTag(t *testing.T) {
	// A table entry has only optional fields: a context tag 2 in its place is neither of them, so the
	// entry reads nothing; the table must not add such entries forever.
	frame := readPropertyAck(t, "1a01ad", "2900")
	readBuffer := newCappedReadBuffer(frame)
	_, err := BVLCParseWithBuffer[BVLC](t.Context(), readBuffer)
	require.Error(t, err)
	assert.False(t, readBuffer.capHit, "the parse looped until the test cap stopped it")
	assert.Contains(t, err.Error(), "did not advance")
}

func TestReadEnumGeneric_LengthBeyondFourBytes(t *testing.T) {
	for _, actualLength := range []uint32{5, 32, 34, 1<<29 + 1} {
		readBuffer := utils.NewReadBufferByteBased(make([]byte, 8))
		_, err := ReadEnumGeneric(t.Context(), readBuffer, actualLength, BACnetPropertyIdentifier(0))
		assert.Error(t, err, "actualLength %d", actualLength)
		_, err = ReadEnumGenericFailing(t.Context(), readBuffer, actualLength, BACnetSegmentation(0))
		assert.Error(t, err, "actualLength %d", actualLength)
	}
}

func TestReadEnumGeneric_ReadsUpToFourBytes(t *testing.T) {
	readBuffer := utils.NewReadBufferByteBased(mustDecodeHex(t, "0000270f"))
	value, err := ReadEnumGeneric(t.Context(), readBuffer, 4, BACnetPropertyIdentifier(0))
	require.NoError(t, err)
	assert.Equal(t, BACnetPropertyIdentifier_VENDOR_PROPRIETARY_VALUE, value)
	assert.Equal(t, uint32(4), readBuffer.GetPos())
}

func TestReadProprietaryEnumGeneric(t *testing.T) {
	t.Run("rereads the value just read", func(t *testing.T) {
		readBuffer := utils.NewReadBufferByteBased(mustDecodeHex(t, "9a270f"))
		readBuffer.Reset(3)
		value, err := ReadProprietaryEnumGeneric(t.Context(), readBuffer, 2, true)
		require.NoError(t, err)
		assert.Equal(t, uint32(9999), value)
		assert.Equal(t, uint32(3), readBuffer.GetPos())
	})
	t.Run("length beyond four bytes", func(t *testing.T) {
		readBuffer := utils.NewReadBufferByteBased(make([]byte, 40))
		readBuffer.Reset(36)
		_, err := ReadProprietaryEnumGeneric(t.Context(), readBuffer, 34, true)
		assert.Error(t, err)
		assert.Equal(t, uint32(36), readBuffer.GetPos())
	})
	t.Run("length before the start of the data", func(t *testing.T) {
		readBuffer := utils.NewReadBufferByteBased(make([]byte, 4))
		readBuffer.Reset(1)
		_, err := ReadProprietaryEnumGeneric(t.Context(), readBuffer, 2, true)
		assert.Error(t, err)
		assert.Equal(t, uint32(1), readBuffer.GetPos())
	})
	t.Run("not proprietary", func(t *testing.T) {
		readBuffer := utils.NewReadBufferByteBased(make([]byte, 4))
		value, err := ReadProprietaryEnumGeneric(t.Context(), readBuffer, 34, false)
		require.NoError(t, err)
		assert.Equal(t, uint32(0), value)
	})
}
