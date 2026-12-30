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

from plc4py.api.exceptions.exceptions import PlcRuntimeException
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasDevice import UmasDevice
from plc4py.drivers.umas.UmasTag import UmasTagBuilder
from plc4py.drivers.umas.UmasVariables import UmasArrayVariable, UmasElementryVariable
from plc4py.protocols.umas.readwrite.UmasDataType import UmasDataType
from plc4py.protocols.umas.readwrite.UmasPDUReadVariableRequest import (
    UmasPDUReadVariableRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUWriteVariableRequest import (
    UmasPDUWriteVariableRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDU import UmasPDUBuilder
from plc4py.spi.values.PlcValues import PlcINT, PlcList


def device_with(frame_size: int, count: int) -> UmasDevice:
    device = UmasDevice(UmasConfiguration("umas://127.0.0.1"))
    device.max_frame_size = frame_size
    device.variables = {
        f"V{i}": UmasElementryVariable(f"V{i}", UmasDataType.INT.value, 1, 0, 2 * i)
        for i in range(count)
    }
    return device


def request_for(count: int):
    return SimpleNamespace(
        tags={f"v{i}": UmasTagBuilder.create(f"V{i}") for i in range(count)},
        values={f"v{i}": PlcINT(i) for i in range(count)},
    )


def frame_bytes(item) -> int:
    """The size of a request from the Modbus function code on, as the device counts it."""
    return UmasPDUBuilder(item).build(item.umas_function_key, 0).length_in_bytes()


def read_frames(requests):
    return [
        frame_bytes(
            UmasPDUReadVariableRequestBuilder(
                crc=0, variable_count=len(r), variables=[ref for _, ref in r]
            ).build(0, 0)
        )
        for r in requests
    ]


def write_frames(requests):
    return [
        frame_bytes(
            UmasPDUWriteVariableRequestBuilder(
                crc=0, variable_count=len(r), variables=[ref for _, ref in r]
            ).build(0, 0)
        )
        for r in requests
    ]


def test_read_requests_fit_the_frame_size_with_their_header():
    # A read reference takes 7 bytes and the request 8 more: 13 references make 99 bytes.
    device = device_with(100, 14)
    requests = device._sort_tags_based_on_memory_address(request_for(14))
    assert [len(r) for r in requests] == [13, 1]
    assert max(read_frames(requests)) <= 100


def test_write_requests_fit_the_frame_size_with_their_header():
    # A write reference of an INT takes 9 bytes and the request 8 more: 10 make 98 bytes.
    device = device_with(100, 11)
    requests = device._sort_write_tags_based_on_memory_address(request_for(11))
    assert [len(r) for r in requests] == [10, 1]
    assert max(write_frames(requests)) <= 100


def test_a_request_holds_at_most_255_variables():
    device = device_with(0xFFFF, 300)
    requests = device._sort_tags_based_on_memory_address(request_for(300))
    assert [len(r) for r in requests] == [255, 45]


@pytest.mark.parametrize("elements, fits", [(41, True), (42, False)])
def test_a_whole_array_write_fits_the_frame_size_with_its_header(elements, fits):
    # 8 bytes of request header and 9 of array reference leave 83 of 100 for the values.
    device = UmasDevice(UmasConfiguration("umas://127.0.0.1"))
    device.max_frame_size = 100
    device.variables = {
        "A": UmasArrayVariable("A", UmasDataType.INT.value, 1, 0, 0, 1, elements)
    }
    request = SimpleNamespace(
        tags={"a": UmasTagBuilder.create("A")},
        values={"a": PlcList([PlcINT(i) for i in range(elements)])},
    )
    if fits:
        requests = device._sort_write_tags_based_on_memory_address(request)
        assert write_frames(requests) == [8 + 9 + 2 * elements]
    else:
        with pytest.raises(PlcRuntimeException, match="more than the 83 bytes"):
            device._sort_write_tags_based_on_memory_address(request)
