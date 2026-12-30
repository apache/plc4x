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

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/codegen"
	"github.com/apache/plc4x/plc4go/spi/codegen/io"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// maxInitialArrayCapacity caps the capacity allocated up front for a
// wire-declared element count (mirrors MAX_INITIAL_CAPACITY in the Java
// FieldReaderArray): the count is attacker-controlled, so a forged huge value
// must not be able to demand gigabytes before a single element was read.
const maxInitialArrayCapacity = 1024

// nullArrayCount is the count a count of -1 arrives as: the generated code converts the count, a
// signed field or expression, to uint64, which turns -1 of any width into the largest uint64. Any
// other negative count stays beyond the largest allowed count.
const nullArrayCount = math.MaxUint64

type FieldReaderArray[T any] struct {
	codegen.FieldCommons[T]

	log zerolog.Logger
}

func NewFieldReaderArray[T any](log zerolog.Logger) *FieldReaderArray[T] {
	return &FieldReaderArray[T]{
		log: log,
	}
}

func (f *FieldReaderArray[T]) ReadFieldCount(ctx context.Context, logicalName string, dataReader io.DataReader[T], count uint64, readerArgs ...utils.WithReaderArgs) (_ []T, err error) {
	f.log.Debug().Str("logicalName", logicalName).Uint64("count", count).Msg("reading field")
	if count == nullArrayCount {
		// A count of -1 announces a null array (OPC UA sends one for an array that is not set);
		// plc4j reads it as null too.
		return nil, nil
	}
	if count > math.MaxInt64 {
		return nil, errors.Errorf("Array count of %d exceeds the maximum allowed count of %d", count, math.MaxInt64)
	}
	// Ensure we have the render as list argument present
	readerArgs = append(readerArgs, utils.WithRenderAsList(true))
	// Elements that each take input cannot outnumber the bits that are left: such a count fails here,
	// before the slice is set up, with the end of input its reads would run into.
	if minimumElementBits := minimumReadLengthInBits(dataReader); minimumElementBits > 0 {
		if remainingBits, known := remainingBitsOf(dataReader.GetReadBuffer()); known && count > remainingBits/minimumElementBits {
			return nil, errors.Wrapf(io2.EOF, "array %s announces %d elements of at least %d bit(s) each, but only %d bits are left",
				logicalName, count, minimumElementBits, remainingBits)
		}
	}
	if err := dataReader.PullContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error pulling context for %s", logicalName)
	}
	defer closeContextOnError(dataReader, logicalName, &err, readerArgs...)
	itemCount := int(max(0, count))
	// Cap the initial allocation and grow by append: an element that consumes at
	// least one bit makes an oversized forged count fail with a read error long
	// before the slice can grow anywhere near the claimed size. An element type
	// that can be empty is bounded by the count alone.
	var result []T
	if itemCount > 0 {
		result = make([]T, 0, min(itemCount, maxInitialArrayCapacity))
	}
	progress := newProgressCheck(dataReader)
	for curItem := range itemCount {
		// Make some variables available that would be otherwise challenging to forward.
		ctx := codegen.NewContextCurItem(ctx, curItem)
		ctx = codegen.NewContextLastItem(ctx, curItem == itemCount-1)
		ctx = utils.CreateArrayContext(ctx, itemCount, curItem)
		progress.mark()
		read, err := dataReader.Read(ctx, "", readerArgs...)
		if err != nil {
			return nil, errors.Wrapf(err, "error reading item %d", curItem)
		}
		// The count ends this array, so an element may be empty; one that moved the cursor back would
		// let a forged count re-read the same bytes over and over.
		if progress.movedBack() {
			return nil, noProgressError(logicalName, curItem)
		}
		result = append(result, read)
	}
	if err := dataReader.CloseContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error closing context for %s", logicalName)
	}
	f.log.Debug().Str("logicalName", logicalName).Msg("done reading field")
	return result, nil
}

func (f *FieldReaderArray[T]) ReadFieldLength(ctx context.Context, logicalName string, dataReader io.DataReader[T], length int, readerArgs ...utils.WithReaderArgs) (_ []T, err error) {
	f.log.Debug().Str("logicalName", logicalName).Int("length", length).Msg("reading field")
	// The elements end where the length says, so a length past the end of the input cannot be met: it
	// fails here, before the first element, with the end of input its reads would run into.
	if totalBytes, known := totalBytesOf(dataReader.GetReadBuffer()); known && length > 0 &&
		uint64(dataReader.GetPos())+uint64(length) > totalBytes {
		return nil, errors.Wrapf(io2.EOF, "array %s announces %d bytes from byte %d, but the input has %d",
			logicalName, length, dataReader.GetPos(), totalBytes)
	}
	// Ensure we have the render as list argument present
	readerArgs = append(readerArgs, utils.WithRenderAsList(true))
	if err := dataReader.PullContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error pulling context for %s", logicalName)
	}
	defer closeContextOnError(dataReader, logicalName, &err, readerArgs...)
	startPos := int(dataReader.GetPos())
	var result = make([]T, 0)
	numberOfElements := 0
	stopPosition := int(startPos) + length
	f.log.Debug().Int("startPos", startPos).Int("stopPosition", stopPosition).Msg("start reading at pos startPos while < stopPosition")
	progress := newProgressCheck(dataReader)
	for int(dataReader.GetPos()) < stopPosition {
		numberOfElements++
		progress.mark()
		read, err := dataReader.Read(ctx, "", readerArgs...)
		if err != nil {
			return nil, errors.Wrapf(err, "error reading item %d", dataReader.GetPos())
		}
		// Only the position ends this array: an element that did not move it forward would be read
		// again and again.
		if !progress.advanced() {
			return nil, noProgressError(logicalName, len(result))
		}
		result = append(result, read)
	}
	if err := dataReader.CloseContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error closing context for %s", logicalName)
	}
	f.log.Debug().Str("logicalName", logicalName).Msg("done reading field")
	return result, nil
}

func (f *FieldReaderArray[T]) ReadFieldTerminated(ctx context.Context, logicalName string, dataReader io.DataReader[T], termination func() bool, readerArgs ...utils.WithReaderArgs) (_ []T, err error) {
	f.log.Debug().Str("logicalName", logicalName).Msg("reading field")
	// Ensure we have the render as list argument present
	readerArgs = append(readerArgs, utils.WithRenderAsList(true))
	if err := dataReader.PullContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error pulling context for %s", logicalName)
	}
	defer closeContextOnError(dataReader, logicalName, &err, readerArgs...)
	var result = make([]T, 0)
	progress := newProgressCheck(dataReader)
	for !termination() {
		progress.mark()
		read, err := dataReader.Read(ctx, "", readerArgs...)
		if err != nil {
			return nil, errors.Wrapf(err, "error reading item")
		}
		// The termination looks at the data from the current position on: an element that did not
		// move it forward would leave the termination unanswered forever.
		if !progress.advanced() {
			return nil, noProgressError(logicalName, len(result))
		}
		result = append(result, read)
	}
	if err := dataReader.CloseContext(logicalName, readerArgs...); err != nil {
		return nil, errors.Wrapf(err, "error closing context for %s", logicalName)
	}
	f.log.Debug().Str("logicalName", logicalName).Msg("done reading field")
	return result, nil
}

// minimumReadLengthInBits is the fewest bits one read of the data reader takes from the input, or 0 when
// the reader cannot promise any (a complex type may consist of absent optional fields only).
func minimumReadLengthInBits[T any](dataReader io.DataReader[T]) uint64 {
	if bounded, ok := dataReader.(interface{ MinimumReadLengthInBits() uint }); ok {
		return uint64(bounded.MinimumReadLengthInBits())
	}
	return 0
}

// remainingBitsOf returns how many bits are left in a read buffer over the bytes of a message. Other read
// buffers (the XML one replays a model) do not know, and report false.
func remainingBitsOf(readBuffer utils.ReadBuffer) (uint64, bool) {
	if sized, ok := readBuffer.(interface{ GetRemainingBits() uint64 }); ok {
		return sized.GetRemainingBits(), true
	}
	return 0, false
}

// totalBytesOf returns the size of a read buffer over the bytes of a message, see remainingBitsOf.
func totalBytesOf(readBuffer utils.ReadBuffer) (uint64, bool) {
	if _, ok := readBuffer.(interface{ GetRemainingBits() uint64 }); !ok {
		return 0, false
	}
	if sized, ok := readBuffer.(interface{ GetTotalBytes() uint64 }); ok {
		return sized.GetTotalBytes(), true
	}
	return 0, false
}

// progressCheck tells whether reading one array element moved the read position forward. It needs the
// position in bits, as elements can be smaller than a byte, and only the byte based buffer, which reads
// the data from the wire, can tell that without side effects (the XML buffer records every GetPos call
// to replay tokens on Reset). For any other buffer the check is off: it reports progress always.
type progressCheck struct {
	posInBits func() uint64
	before    uint64
}

func newProgressCheck[T any](dataReader io.DataReader[T]) *progressCheck {
	return newProgressCheckForBuffer(dataReader.GetReadBuffer())
}

func newProgressCheckForBuffer(readBuffer utils.ReadBuffer) *progressCheck {
	if bitPositionAware, ok := readBuffer.(interface{ GetPosInBits() uint64 }); ok {
		return &progressCheck{posInBits: bitPositionAware.GetPosInBits}
	}
	return &progressCheck{}
}

// mark records the position before an element is read.
func (p *progressCheck) mark() {
	if p.posInBits != nil {
		p.before = p.posInBits()
	}
}

// advanced reports whether the position is past the one recorded by mark.
func (p *progressCheck) advanced() bool {
	return p.posInBits == nil || p.posInBits() > p.before
}

// movedBack reports whether the position is before the one recorded by mark.
func (p *progressCheck) movedBack() bool {
	return p.posInBits != nil && p.posInBits() < p.before
}

func noProgressError(logicalName string, item int) error {
	return errors.Errorf("reading item %d of %s did not advance the read position", item, logicalName)
}
