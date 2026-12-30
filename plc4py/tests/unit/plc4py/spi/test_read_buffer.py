#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#     https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#

import pytest
from bitarray import bitarray

from plc4py.api.exceptions.exceptions import ParseException
from plc4py.spi.generation.ReadBuffer import (
    DEFAULT_MAX_NESTING_DEPTH,
    MAX_NESTING_DEPTH_ENV,
    ReadBufferByteBased,
)
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased

from plc4py.utils.GenericTypes import ByteOrder


def test_read_buffer_get_bytes(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    ba: memoryview = rb.get_bytes()
    assert 1 == ba.nbytes


def test_read_buffer_get_pos(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    pos: int = rb.get_pos()
    assert 0 == pos


def test_read_buffer_read_bit_little_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(
        bb, byte_order=ByteOrder.LITTLE_ENDIAN
    )
    assert False == rb.read_bit("Bit")


def test_read_buffer_read_bit_big_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert False == rb.read_bit("Bit")


def test_read_buffer_read_bit_get_pos(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    rb.read_bit("Bit")
    pos: int = rb.get_pos()
    assert 1 == pos


def test_read_buffer_read_bit_x2_get_pos(mocker) -> None:
    bb: bytearray = bytearray(b"\x01")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    rb.read_bit("Bit")
    rb.read_bit("Bit")
    pos: int = rb.get_pos()
    assert 2 == pos


def test_read_buffer_read_bit_x2_little_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_bit("Bit") == False
    assert rb.read_bit("Bit") == False


def test_read_buffer_read_bit_x2_big_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_bit("Bit") == False
    assert rb.read_bit("Bit") == False


def test_read_buffer_read_unsigned_byte_get_pos(mocker) -> None:
    bb: bytearray = bytearray(b"\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_unsigned_byte(logical_name="Byte") == 3
    pos: int = rb.get_pos()
    assert pos == 8


def test_read_buffer_read_unsigned_byte_little_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_unsigned_byte(logical_name="Byte") == 3


def test_read_buffer_read_unsigned_byte_big_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x12")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_unsigned_byte(logical_name="Byte") == 18


def test_read_buffer_read_unsigned_byte_little_endian_niblet(mocker) -> None:
    bb: bytearray = bytearray(b"\x84")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_unsigned_byte(bit_length=4, logical_name="Byte") == 8


def test_read_buffer_read_unsigned_byte_big_endian_niblet(mocker) -> None:
    bb: bytearray = bytearray(b"\x84")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_unsigned_byte(bit_length=4, logical_name="Byte") == 8


def test_read_buffer_read_unsigned_short_little_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x00\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_unsigned_short(logical_name="Byte") == 768


def test_read_buffer_read_unsigned_short_big_endian(mocker) -> None:
    bb: bytearray = bytearray(b"\x00\x03")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_unsigned_short(logical_name="Byte") == 3


def test_read_buffer_read_unsigned_int_little_endian(mocker) -> None:
    bb: bitarray = bitarray("0000 0000 0000 0000 0000 0000 0000 0011")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_unsigned_int(logical_name="Byte") == 50331648


def test_read_buffer_read_unsigned_int_big_endian(mocker) -> None:
    bb: bitarray = bitarray("0000 0000 0000 0000 0000 0000 0000 0011")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_unsigned_int(logical_name="Byte") == 3


def test_read_buffer_read_float_little_endian(mocker) -> None:
    bb: bitarray = bitarray("0000 0000 0000 0000 0000 0000 0000 0011")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.LITTLE_ENDIAN)
    assert rb.read_float(logical_name="Byte") == 3.76158192263132e-37


def test_read_buffer_read_float_big_endian(mocker) -> None:
    bb: bitarray = bitarray("1100 0000 0000 0000 0000 0000 0000 0000")
    rb: ReadBufferByteBased = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.read_float(logical_name="Byte") == -2.0


def test_read_buffer_bounds_nesting_depth() -> None:
    bb: bytearray = bytearray(b"\x01")
    rb = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    for _ in range(rb.max_depth):
        rb.push_context("level")
    with pytest.raises(ParseException, match="nesting depth"):
        rb.push_context("one_too_deep")


def test_read_buffer_leaving_a_context_makes_room_again() -> None:
    bb: bytearray = bytearray(b"\x01")
    rb = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    for _ in range(rb.max_depth):
        rb.push_context("level")
    rb.pop_context("level")
    rb.push_context("back_in_budget")


def test_read_buffer_nesting_depth_from_the_environment(monkeypatch) -> None:
    monkeypatch.setenv(MAX_NESTING_DEPTH_ENV, "8")
    bb: bytearray = bytearray(b"\x01")
    rb = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.max_depth == 8


@pytest.mark.parametrize("value", ["", "   ", "plenty", "0", "-1"])
def test_read_buffer_unusable_environment_value_keeps_the_default(
    monkeypatch, value
) -> None:
    monkeypatch.setenv(MAX_NESTING_DEPTH_ENV, value)
    bb: bytearray = bytearray(b"\x01")
    rb = ReadBufferByteBased(bb, ByteOrder.BIG_ENDIAN)
    assert rb.max_depth == DEFAULT_MAX_NESTING_DEPTH


class _BoundedElementReader:
    """Reads one array element by moving the position by a fixed number of bits.

    It gives up after a fixed number of calls, so an array loop that never ends
    fails the test instead of hanging it.
    """

    def __init__(self, bits_per_element: int, max_calls: int = 64):
        self.bits_per_element = bits_per_element
        self.max_calls = max_calls
        self.calls = 0

    def __call__(self, logical_name: str = "", read_buffer=None, **kwargs):
        self.calls += 1
        if self.calls > self.max_calls:
            raise AssertionError("the array loop did not stop")
        read_buffer.position += self.bits_per_element
        return self.calls


def test_read_array_field_length_reads_elements_up_to_the_length() -> None:
    rb = ReadBufferByteBased(bytearray(b"\x01\x02\x03"), ByteOrder.BIG_ENDIAN)
    result = rb.read_array_field(
        logical_name="items", read_function=_BoundedElementReader(8), length=3
    )
    assert result == [1, 2, 3]
    assert rb.get_pos() == 24


def test_read_array_field_length_fails_on_an_element_that_reads_nothing() -> None:
    rb = ReadBufferByteBased(bytearray(b"\x01\x02"), ByteOrder.BIG_ENDIAN)
    with pytest.raises(
        ParseException,
        match="reading item 0 of items did not advance the read position",
    ):
        rb.read_array_field(
            logical_name="items", read_function=_BoundedElementReader(0), length=2
        )


def test_read_array_field_length_fails_on_an_element_that_moves_back() -> None:
    rb = ReadBufferByteBased(bytearray(b"\x01\x02"), ByteOrder.BIG_ENDIAN)
    rb.position = 8
    with pytest.raises(ParseException, match="did not advance the read position"):
        rb.read_array_field(
            logical_name="items", read_function=_BoundedElementReader(-8), length=1
        )


def test_read_array_field_count_accepts_empty_elements() -> None:
    rb = ReadBufferByteBased(bytearray(b"\x01"), ByteOrder.BIG_ENDIAN)
    result = rb.read_array_field(
        logical_name="items", read_function=_BoundedElementReader(0), count=3
    )
    assert result == [1, 2, 3]
    assert rb.get_pos() == 0


def test_read_array_field_count_fails_on_an_element_that_moves_back() -> None:
    rb = ReadBufferByteBased(bytearray(b"\x01\x02"), ByteOrder.BIG_ENDIAN)
    rb.position = 8
    with pytest.raises(
        ParseException,
        match="reading item 0 of items did not advance the read position",
    ):
        rb.read_array_field(
            logical_name="items", read_function=_BoundedElementReader(-8), count=50
        )
