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
from types import SimpleNamespace

import pytest

from plc4py.api.exceptions.exceptions import (
    PlcFieldParseException,
    PlcRuntimeException,
)
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasDevice import UmasDevice
from plc4py.drivers.umas.UmasTag import UmasTagBuilder
from plc4py.drivers.umas.UmasVariables import UmasArrayVariable
from plc4py.protocols.umas.readwrite.UmasDataType import UmasDataType
from plc4py.spi.values.PlcValues import PlcINT, PlcList

ARRAY_OFFSET = 0x10


def int_array(start: int, end: int, offset: int = ARRAY_OFFSET) -> UmasArrayVariable:
    return UmasArrayVariable("A", UmasDataType.INT.value, 1, 0, offset, start, end)


def ints(*values: int) -> PlcList:
    return PlcList([PlcINT(value) for value in values])


def test_a_whole_array_write_sends_the_supplied_values():
    reference = int_array(1, 3).get_write_variable_reference("A", ints(1, 2, 3))
    assert reference.is_array == 1
    assert reference.array_length == 3
    assert bytes(reference.record_data) == bytes([1, 0, 2, 0, 3, 0])


def test_a_whole_array_write_past_one_request_is_refused_before_it_is_built():
    # The device declares 100000 elements: 200000 bytes don't fit the 16 bit length of a
    # write reference, whatever the application supplied.
    with pytest.raises(PlcRuntimeException, match="more than"):
        int_array(0, 99999).get_write_variable_reference("A", ints(1, 2, 3))


def test_a_whole_array_write_past_the_frame_size_is_refused():
    with pytest.raises(PlcRuntimeException, match="more than the 4 bytes"):
        int_array(1, 3).get_write_variable_reference("A", ints(1, 2, 3), 4)


@pytest.mark.parametrize("value", [ints(1, 2), ints(1, 2, 3, 4), PlcINT(1)])
def test_a_whole_array_write_takes_exactly_one_value_per_element(value):
    with pytest.raises(PlcRuntimeException, match="list of 3 values"):
        int_array(1, 3).get_write_variable_reference("A", value)


def test_the_device_bounds_a_write_by_its_frame_size():
    device = UmasDevice(UmasConfiguration("umas://127.0.0.1"))
    device.max_frame_size = 100
    device.variables = {"A": int_array(0, 59)}
    request = SimpleNamespace(
        tags={"a": UmasTagBuilder.create("A")}, values={"a": ints(*range(60))}
    )
    with pytest.raises(PlcRuntimeException, match="more than the 100 bytes"):
        device._sort_write_tags_based_on_memory_address(request)


@pytest.mark.parametrize(
    "start, end, index, offset",
    [
        (1, 3, 1, ARRAY_OFFSET),
        (1, 3, 3, ARRAY_OFFSET + 4),
        (0, 2, 0, ARRAY_OFFSET),
        (0, 2, 2, ARRAY_OFFSET + 4),
        (-2, 2, -2, ARRAY_OFFSET),
        (-2, 2, 0, ARRAY_OFFSET + 4),
    ],
)
def test_an_element_write_sends_one_element_at_its_offset(start, end, index, offset):
    reference = int_array(start, end).get_write_variable_reference(
        f"A.{index}", PlcINT(7)
    )
    assert reference.is_array == 0
    assert reference.offset == offset
    assert bytes(reference.record_data) == bytes([7, 0])


@pytest.mark.parametrize(
    "start, end, index, offset",
    [
        (1, 3, 3, ARRAY_OFFSET + 4),
        (0, 2, 0, ARRAY_OFFSET),
        (-2, 2, 0, ARRAY_OFFSET + 4),
    ],
)
def test_an_element_read_reads_one_element_at_its_offset(start, end, index, offset):
    reference = int_array(start, end).get_read_variable_reference(f"A.{index}")
    assert reference.is_array == 0
    assert reference.base_offset == 0
    assert reference.offset == offset


def test_an_element_read_past_the_first_256_bytes_moves_into_the_base_offset():
    # A read reference has 8 bits of offset: the rest goes into the base offset, as for
    # a variable that is not an array.
    reference = int_array(0, 199, 0x1F0).get_read_variable_reference("A.20")
    assert (reference.base_offset, reference.offset) == (0x02, 0x18)
    whole = int_array(0, 199, 0x1F0).get_read_variable_reference("A")
    assert (whole.base_offset, whole.offset, whole.array_length) == (0x01, 0xF0, 200)


@pytest.mark.parametrize("address", ["A.0", "A.4", "A.-1", "A.", "A.x"])
def test_an_element_outside_the_bounds_is_refused(address):
    with pytest.raises(PlcFieldParseException):
        int_array(1, 3).get_write_variable_reference(address, PlcINT(7))
    with pytest.raises(PlcFieldParseException):
        int_array(1, 3).get_read_variable_reference(address)
