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

package utils

import (
	"encoding/binary"
	"math"
	"math/big"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/rs/zerolog/log"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

type ReadBufferByteBased interface {
	ReadBuffer
	GetBytes() []byte
	GetTotalBytes() uint64
	PeekByte(offset byte) byte
}

// DefaultMaxReadBufferDepth is the default bound for nested PullContext calls.
// Generated parsers are plain recursive-descent, so wire-controlled recursion
// (e.g. self-nesting mspec types) would otherwise exhaust the goroutine stack,
// which is fatal and cannot be recovered. The deepest message in the project's
// own test suites nests 36 levels, so this is far beyond anything a real device
// sends. It is the same number the other bindings use, so that one setting of
// MaxNestingDepthEnv means the same thing whichever of them is reading.
const DefaultMaxReadBufferDepth = 1024

// MaxNestingDepthEnv names the environment variable that moves the bound for the
// device whose messages genuinely nest deeper than anything we have seen. It
// carries the same meaning here as it does in plc4j: a positive depth, and
// anything else leaves the default in place. Switching the check off altogether
// stays a deliberate choice in code, via WithMaxDepthForReadBufferByteBased.
const MaxNestingDepthEnv = "PLC4X_MAX_NESTING_DEPTH"

// The bound in force for a buffer that was not given one of its own. Resolved
// once at load, since the environment cannot change under a running process.
var maxReadBufferDepth = resolveMaxReadBufferDepth(os.Getenv(MaxNestingDepthEnv))

func resolveMaxReadBufferDepth(configured string) int {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return DefaultMaxReadBufferDepth
	}
	depth, err := strconv.Atoi(configured)
	if err != nil {
		log.Warn().Str("value", configured).Msgf(
			"%s is not a number, keeping the maximum nesting depth of %d", MaxNestingDepthEnv, DefaultMaxReadBufferDepth)
		return DefaultMaxReadBufferDepth
	}
	if depth < 1 {
		log.Warn().Int("value", depth).Msgf(
			"%s must be positive, keeping the maximum nesting depth of %d", MaxNestingDepthEnv, DefaultMaxReadBufferDepth)
		return DefaultMaxReadBufferDepth
	}
	return depth
}

func NewReadBufferByteBased(data []byte, options ...ReadBufferByteBasedOptions) ReadBufferByteBased {
	b := &byteReadBuffer{
		data:      data,
		bits:      NewReadBitBuffer(data),
		pos:       uint64(0),
		byteOrder: binary.BigEndian,
	}
	for _, option := range options {
		option(b)
	}
	return b
}

type ReadBufferByteBasedOptions = func(b *byteReadBuffer)

func WithByteOrderForReadBufferByteBased(byteOrder binary.ByteOrder) ReadBufferByteBasedOptions {
	return func(b *byteReadBuffer) {
		b.byteOrder = byteOrder
	}
}

// WithMaxDepthForReadBufferByteBased overrides the maximum nesting depth of
// PullContext calls (default DefaultMaxReadBufferDepth, or whatever
// MaxNestingDepthEnv asks for, applied when left at the zero value). A negative
// value disables the check entirely — only do that for trusted input.
func WithMaxDepthForReadBufferByteBased(maxDepth int) ReadBufferByteBasedOptions {
	return func(b *byteReadBuffer) {
		b.maxDepth = maxDepth
	}
}

///////////////////////////////////////
///////////////////////////////////////
//
// Internal section
//

type byteReadBuffer struct {
	data      []byte
	bits      *ReadBitBuffer
	pos       uint64
	byteOrder binary.ByteOrder
	depth     int
	maxDepth  int
}

var _ ReadBuffer = (*byteReadBuffer)(nil)

//
// Internal section
//
///////////////////////////////////////
///////////////////////////////////////

func (rb *byteReadBuffer) SetByteOrder(byteOrder binary.ByteOrder) {
	rb.byteOrder = byteOrder
}

func (rb *byteReadBuffer) GetByteOrder() binary.ByteOrder {
	return rb.byteOrder
}

func (rb *byteReadBuffer) GetPos() uint32 {
	return uint32(rb.pos / 8)
}

// GetPosInBits returns the read position in bits. Unlike GetPos it also moves when less than a byte
// was read; the array readers use it to see that reading an element moved the position forward.
func (rb *byteReadBuffer) GetPosInBits() uint64 {
	return rb.pos
}

// GetRemainingBits returns how many bits are left to read. The array readers use it to refuse a count or a
// length read from the wire that cannot fit in the input before they read a single element.
func (rb *byteReadBuffer) GetRemainingBits() uint64 {
	return rb.bits.BitsRemaining()
}

func (rb *byteReadBuffer) Reset(pos uint32) {
	rb.pos = uint64(pos) * 8
	rb.bits.ResetTo(rb.pos)
}

func (rb *byteReadBuffer) GetBytes() []byte {
	return rb.data
}

func (rb *byteReadBuffer) GetTotalBytes() uint64 {
	return uint64(len(rb.data))
}

func (rb *byteReadBuffer) HasMore(bitLength uint8) bool {
	return (rb.pos + uint64(bitLength)) <= (uint64(len(rb.data)) * 8)
}

func (rb *byteReadBuffer) PeekByte(offset uint8) uint8 {
	// Peeking past the end must not be fatal. The termination predicates of manual arrays peek
	// ahead speculatively for a delimiter, so a message that ends before that delimiter arrives
	// would otherwise index out of range - and the peer decides where a message ends. Declining
	// with a zero lets the predicate not match and leaves the following read to report the
	// truncation, which is the failure the caller can actually handle.
	index := uint64(rb.GetPos()) + uint64(offset)
	if index >= uint64(len(rb.data)) {
		return 0
	}
	return rb.data[index]
}

func (rb *byteReadBuffer) PullContext(logicalName string, _ ...WithReaderArgs) error {
	// Depth guard against wire-controlled recursion: every generated parser
	// funnels through PullContext/CloseContext, so bounding the nesting here
	// turns otherwise fatal goroutine-stack exhaustion into a normal parse error.
	rb.depth++
	maxDepth := rb.maxDepth
	if maxDepth == 0 {
		maxDepth = maxReadBufferDepth
	}
	if maxDepth > 0 && rb.depth > maxDepth {
		return errors.Errorf("nesting depth %d at context %s exceeds the maximum of %d (use WithMaxDepthForReadBufferByteBased to raise it for trusted input)", rb.depth, logicalName, maxDepth)
	}
	return nil
}

func (rb *byteReadBuffer) ReadBit(_ string, _ ...WithReaderArgs) (bool, error) {
	rb.pos += 1
	return rb.bits.ReadBool()
}

func (rb *byteReadBuffer) ReadByte(_ string, _ ...WithReaderArgs) (byte, error) {
	rb.pos += 8
	return rb.bits.ReadByte()
}

func (rb *byteReadBuffer) ReadByteArray(_ string, numberOfBytes int, _ ...WithReaderArgs) ([]byte, error) {
	// numberOfBytes is typically a raw wire value: validate it against the
	// remaining buffer BEFORE allocating, so a forged negative or huge size
	// cannot panic makeslice or demand gigabytes up front.
	if numberOfBytes < 0 {
		return nil, errors.Errorf("cannot read a negative number of bytes (%d)", numberOfBytes)
	}
	if remainingBits := rb.bits.BitsRemaining(); uint64(numberOfBytes) > remainingBits/8 {
		return nil, errors.Errorf("requested %d bytes but only %d bits remain in the buffer", numberOfBytes, remainingBits)
	}
	byteArray := make([]byte, numberOfBytes)
	for i := range numberOfBytes {
		rb.pos += 8
		readByte, err := rb.bits.ReadByte()
		if err != nil {
			return nil, err
		}
		byteArray[i] = readByte
	}
	return byteArray, nil
}

// decodeBCDIfSelected applies BCD decoding to a freshly read raw bit value when
// (and only when) the reader args explicitly select the BCD encoding.
//
// The BCD path deliberately bypasses the binary.LittleEndian byte swapping
// branches below: BCD operates on the raw MSB-first nibble stream as it appears
// on the wire, and no BCD field in the tree is little endian.
//
// A bitLength of 0 is left alone so the existing "read nothing, return 0"
// behaviour is preserved verbatim.
//
// Every caller invokes this BEFORE advancing rb.pos, so a decode error names the
// first bit of the offending field, like every other read error in this file and
// like the write side in WriteBufferByteBased.
//
// maxValue is the widest value the target type can carry as an UNSIGNED
// quantity: plc4j's EncodingBCD.decodeByte/decodeShort bound at 255/65535 and
// then narrow with a (byte)/(short) cast, so a 12 bit signed-byte field holding
// 0x200 yields 200 -> int8(-56) here just as it yields (byte) 200 == -56 there.
func (rb *byteReadBuffer) decodeBCDIfSelected(res uint64, bitLength uint8, maxValue uint64, readerArgs []WithReaderArgs) (uint64, bool, error) {
	if bitLength == 0 || !readerArgsSelectBCD(readerArgs) {
		return res, false, nil
	}
	decoded, err := decodeBCDBounded(res, bitLength, maxValue)
	if err != nil {
		return 0, true, errors.Wrapf(err, "error decoding BCD value of %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	return decoded, true, nil
}

func (rb *byteReadBuffer) ReadUint8(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (uint8, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint8, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return uint8(decoded), decodeErr
	}
	return uint8(res), nil
}

func (rb *byteReadBuffer) ReadUint16(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (uint16, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint16, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return uint16(decoded), decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		return uint16(bits.ReverseBytes64(res) >> (64 - bitLength)), nil
	}
	return uint16(res), nil
}

func (rb *byteReadBuffer) ReadUint32(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (uint32, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint32, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return uint32(decoded), decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		return uint32(bits.ReverseBytes64(res) >> (64 - bitLength)), nil
	}
	return uint32(res), nil
}

func (rb *byteReadBuffer) ReadUint64(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (uint64, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint64, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return decoded, decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		return bits.ReverseBytes64(res) >> (64 - bitLength), nil
	}
	return res, nil
}

func (rb *byteReadBuffer) ReadInt8(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (int8, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint8, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return int8(decoded), decodeErr
	}
	return int8(signExtend(res, bitLength)), nil
}

func (rb *byteReadBuffer) ReadInt16(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (int16, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint16, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return int16(decoded), decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		res = bits.ReverseBytes64(res) >> (64 - bitLength)
	}
	return int16(signExtend(res, bitLength)), nil
}

func (rb *byteReadBuffer) ReadInt32(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (int32, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint32, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return int32(decoded), decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		res = bits.ReverseBytes64(res) >> (64 - bitLength)
	}
	return int32(signExtend(res, bitLength)), nil
}

func (rb *byteReadBuffer) ReadInt64(_ string, bitLength uint8, readerArgs ...WithReaderArgs) (int64, error) {
	res, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	decoded, handled, decodeErr := rb.decodeBCDIfSelected(res, bitLength, math.MaxUint64, readerArgs)
	rb.pos += uint64(bitLength)
	if handled {
		return int64(decoded), decodeErr
	}
	if rb.byteOrder == binary.LittleEndian {
		res = bits.ReverseBytes64(res) >> (64 - bitLength)
	}
	return int64(signExtend(res, bitLength)), nil
}

// signExtend reads the low bitLength bits of value as a two's complement number, so a signed field narrower than
// its Go type (int 24 in an int32, int 40 in an int64) keeps its sign. (Java: ReadBufferByteBased#signExtend)
func signExtend(value uint64, bitLength uint8) int64 {
	if bitLength == 0 || bitLength >= 64 {
		return int64(value)
	}
	shift := 64 - bitLength
	return int64(value<<shift) >> shift
}

func (rb *byteReadBuffer) ReadBigInt(_ string, bitLength uint64, _ ...WithReaderArgs) (*big.Int, error) {
	rawBytes := make([]byte, 0, (bitLength+7)/8)

	fullBytes := bitLength / 8
	remainingBits := uint8(bitLength % 8)

	for range fullBytes {
		b, err := rb.bits.ReadByte()
		if err != nil {
			return nil, errors.Wrapf(err, "error reading big int at pos [%d]bit ([%d]byte)", rb.pos, rb.pos/8)
		}
		rb.pos += 8
		rawBytes = append(rawBytes, b)
	}
	if remainingBits > 0 {
		b, err := rb.bits.ReadBits(remainingBits)
		if err != nil {
			return nil, errors.Wrapf(err, "error reading big int at pos [%d]bit ([%d]byte)", rb.pos, rb.pos/8)
		}
		rb.pos += uint64(remainingBits)
		rawBytes = append(rawBytes, byte(b))
	}

	res := new(big.Int).SetBytes(rawBytes)

	if rb.byteOrder == binary.LittleEndian {
		// rawBytes are in LE stream order; reverse to get BE for big.Int
		for i, j := 0, len(rawBytes)-1; i < j; i, j = i+1, j-1 {
			rawBytes[i], rawBytes[j] = rawBytes[j], rawBytes[i]
		}
		res.SetBytes(rawBytes)
	}

	return res, nil
}

func (rb *byteReadBuffer) ReadFloat32(logicalName string, bitLength uint8, readerArgs ...WithReaderArgs) (float32, error) {
	if isKnxFloat(BufferCommons{}.ExtractEncoding(UpcastReaderArgs(readerArgs...)...)) {
		if bitLength != 16 {
			return 0, errors.Errorf("a KNX float has 16 bits, not %d", bitLength)
		}
		raw, err := rb.ReadUint16(logicalName, 16)
		if err != nil {
			return 0, errors.Wrap(err, "error reading KNX float")
		}
		return decodeKnxFloat(raw), nil
	}
	if bitLength == 32 {
		_uintValue, err := rb.bits.ReadBits(bitLength)
		if err != nil {
			return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
		}
		rb.pos += uint64(bitLength)
		uintValue := uint32(_uintValue)
		if rb.byteOrder == binary.LittleEndian {
			array := make([]byte, 4)
			binary.LittleEndian.PutUint32(array, uintValue)
			uintValue = binary.BigEndian.Uint32(array)
		}
		return math.Float32frombits(uintValue), nil
	} else if bitLength < 32 {
		// TODO: Note ... this is the format as described in the KNX specification
		var err error
		sign, err := rb.ReadBit(logicalName)
		if err != nil {
			return 0.0, errors.Wrap(err, "error reading sign")
		}
		exp, err := rb.ReadInt32(logicalName, 5)
		if err != nil {
			return 0.0, errors.Wrap(err, "error reading exponent")
		}
		mantissa, err := rb.ReadUint32(logicalName, 10)
		if err != nil {
			return 0.0, errors.Wrap(err, "error reading mantissa")
		}
		// In the mantissa notation actually the first bit is omitted, we need to add it back
		f := (0.01 * float64(mantissa)) * math.Pow(float64(2), float64(exp))
		if sign {
			return -float32(f), nil
		}
		return float32(f), nil
	} else {
		return 0.0, errors.New("too many bits for float32")
	}
}

func (rb *byteReadBuffer) ReadFloat64(_ string, bitLength uint8, _ ...WithReaderArgs) (float64, error) {
	uintValue, err := rb.bits.ReadBits(bitLength)
	if err != nil {
		return 0, errors.Wrapf(err, "error reading %d bits at pos [%d]bit ([%d]byte)", bitLength, rb.pos, rb.pos/8)
	}
	rb.pos += uint64(bitLength)
	if rb.byteOrder == binary.LittleEndian {
		array := make([]byte, 8)
		binary.LittleEndian.PutUint64(array, uintValue)
		uintValue = binary.BigEndian.Uint64(array)
	}
	res := math.Float64frombits(uintValue)
	return res, nil
}

func (rb *byteReadBuffer) ReadBigFloat(logicalName string, bitLength uint8, _ ...WithReaderArgs) (*big.Float, error) {
	readFloat64, err := rb.ReadFloat64(logicalName, bitLength)
	if err != nil {
		return nil, errors.Wrap(err, "Error reading float64")
	}
	if math.IsNaN(readFloat64) {
		return nil, errors.New("cannot represent NaN as big.Float")
	}
	return big.NewFloat(readFloat64), nil
}

func (rb *byteReadBuffer) ReadString(logicalName string, bitLength uint32, readerArgs ...WithReaderArgs) (string, error) {
	stringBytes, err := rb.ReadByteArray(logicalName, int(bitLength/8))
	if err != nil {
		return "", errors.Wrap(err, "Error reading string bytes")
	}
	encoding := strings.ToUpper(strings.ReplaceAll(BufferCommons{}.ExtractEncoding(UpcastReaderArgs(readerArgs...)...), "-", ""))
	switch encoding {
	case "UTF16", "UTF16LE", "UTF16BE":
		byteOrder := binary.ByteOrder(binary.LittleEndian)
		if encoding == "UTF16BE" {
			byteOrder = binary.BigEndian
		}
		codeUnits := make([]uint16, 0, len(stringBytes)/2)
		for i := 0; i+1 < len(stringBytes); i += 2 {
			codeUnit := byteOrder.Uint16(stringBytes[i : i+2])
			// End the string at the 0-character.
			if codeUnit == 0x0000 {
				break
			}
			codeUnits = append(codeUnits, codeUnit)
		}
		return string(utf16.Decode(codeUnits)), nil
	default:
		// TODO: make the null-termination a reader arg
		// End the string at the 0-character.
		for i, value := range stringBytes {
			if value == 0x00 {
				return string(stringBytes[0:i]), nil
			}
		}
		return string(stringBytes), nil
	}
}

func (rb *byteReadBuffer) CloseContext(_ string, _ ...WithReaderArgs) error {
	if rb.depth > 0 {
		rb.depth--
	}
	return nil
}
