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
	"encoding/binary"
	stderrors "errors"
	stdIo "io"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/codegen/io"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type failingDataReader[T any] struct {
	err error
}

func (f failingDataReader[T]) GetByteOrder() binary.ByteOrder                     { return binary.BigEndian }
func (f failingDataReader[T]) SetByteOrder(binary.ByteOrder)                      {}
func (f failingDataReader[T]) GetPos() uint32                                     { return 0 }
func (f failingDataReader[T]) SetPos(uint32)                                      {}
func (f failingDataReader[T]) PullContext(string, ...utils.WithReaderArgs) error  { return nil }
func (f failingDataReader[T]) CloseContext(string, ...utils.WithReaderArgs) error { return nil }
func (f failingDataReader[T]) GetReadBuffer() utils.ReadBuffer                    { return nil }
func (f failingDataReader[T]) Read(context.Context, string, ...utils.WithReaderArgs) (T, error) {
	var zero T
	return zero, f.err
}

var _ io.DataReader[uint8] = failingDataReader[uint8]{}

func TestFieldReaderChecksum_returnsReadErrorEvenWhenZeroMatchesExpected(t *testing.T) {
	reader := NewFieldReaderChecksum[uint8](zerolog.Nop())

	t.Run("EOF on empty buffer", func(t *testing.T) {
		rb := utils.NewReadBufferByteBased(nil)
		_, err := reader.ReadChecksumField(t.Context(), "lrc", io.ReadUnsignedByte(rb, 8), 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, stdIo.EOF)
	})

	t.Run("arbitrary read error", func(t *testing.T) {
		sentinel := stderrors.New("read failed")
		_, err := reader.ReadChecksumField(t.Context(), "lrc", failingDataReader[uint8]{err: sentinel}, 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, sentinel)
	})
}

func TestFieldReaderConst_returnsReadErrorEvenWhenZeroMatchesExpected(t *testing.T) {
	reader := NewFieldReaderConst[uint8](zerolog.Nop())

	t.Run("EOF on empty buffer", func(t *testing.T) {
		rb := utils.NewReadBufferByteBased(nil)
		_, err := reader.ReadConstField(t.Context(), "marker", io.ReadUnsignedByte(rb, 8), 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, stdIo.EOF)
	})

	t.Run("arbitrary read error", func(t *testing.T) {
		sentinel := stderrors.New("read failed")
		_, err := reader.ReadConstField(t.Context(), "marker", failingDataReader[uint8]{err: sentinel}, 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, sentinel)
	})
}

func TestFieldReaderAssert_returnsReadErrorEvenWhenZeroMatchesExpected(t *testing.T) {
	reader := NewFieldReaderAssert[uint8](zerolog.Nop())

	t.Run("EOF returns ParseAssertError wrapping EOF", func(t *testing.T) {
		rb := utils.NewReadBufferByteBased(nil)
		_, err := reader.ReadAssertField(t.Context(), "asserted", io.ReadUnsignedByte(rb, 8), 0)
		require.Error(t, err)
		var pae utils.ParseAssertError
		require.ErrorAs(t, err, &pae)
		assert.ErrorIs(t, pae.Err, stdIo.EOF)
	})

	t.Run("non-EOF read error is not swallowed", func(t *testing.T) {
		sentinel := stderrors.New("read failed")
		_, err := reader.ReadAssertField(t.Context(), "asserted", failingDataReader[uint8]{err: sentinel}, 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, sentinel)
	})
}
