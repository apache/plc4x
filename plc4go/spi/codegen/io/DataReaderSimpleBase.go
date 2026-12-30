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

package io

import (
	"encoding/binary"

	"github.com/apache/plc4x/plc4go/spi/codegen"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// DataReaderSimpleBaseContract is a DataReader minus the Read method.
type DataReaderSimpleBaseContract[T any] interface {
	utils.ByteOrderAware
	codegen.PositionMover
	ContextReader
	GetReadBuffer() utils.ReadBuffer
}

type DataReaderSimpleBase[T any] struct {
	readBuffer utils.ReadBuffer
	bitLength  uint
}

var _ DataReaderSimpleBaseContract[string] = (*DataReaderSimpleBase[string])(nil)

func NewDataReaderSimpleBase[T any](readBuffer utils.ReadBuffer, bitLength uint) *DataReaderSimpleBase[T] {
	return &DataReaderSimpleBase[T]{
		readBuffer: readBuffer,
		bitLength:  bitLength,
	}
}

func (d *DataReaderSimpleBase[T]) GetPos() uint32 {
	return d.readBuffer.GetPos()
}

func (d *DataReaderSimpleBase[T]) SetPos(pos uint32) {
	d.readBuffer.Reset(pos)
}

func (d *DataReaderSimpleBase[T]) GetByteOrder() binary.ByteOrder {
	return d.readBuffer.GetByteOrder()
}

func (d *DataReaderSimpleBase[T]) SetByteOrder(byteOrder binary.ByteOrder) {
	d.readBuffer.SetByteOrder(byteOrder)
}

func (d *DataReaderSimpleBase[T]) PullContext(logicalName string, readerArgs ...utils.WithReaderArgs) error {
	return d.readBuffer.PullContext(logicalName, readerArgs...)
}

func (d *DataReaderSimpleBase[T]) CloseContext(logicalName string, readerArgs ...utils.WithReaderArgs) error {
	return d.readBuffer.CloseContext(logicalName, readerArgs...)
}

func (d *DataReaderSimpleBase[T]) GetReadBuffer() utils.ReadBuffer {
	return d.readBuffer
}

// MinimumReadLengthInBits is the fewest bits one successful Read takes from the input: a value of 1 to 64
// bits takes at least one bit, whatever its encoding. Not more is promised, as a variable length encoding
// reads fewer bits than the declared width. Wider values are narrowed to 8 bits on their way to the read
// buffer, so they promise nothing. The array readers use it to refuse a count that cannot fit in the input.
func (d *DataReaderSimpleBase[T]) MinimumReadLengthInBits() uint {
	if d.bitLength >= 1 && d.bitLength <= 64 {
		return 1
	}
	return 0
}
