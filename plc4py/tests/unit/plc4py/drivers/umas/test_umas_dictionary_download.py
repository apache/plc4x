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
import asyncio
import logging
from typing import Callable, Dict, List, Tuple

import pytest

from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasDevice import DictionaryLimits, UmasDevice
from plc4py.drivers.umas.UmasVariables import (
    UmasCustomVariable,
    UmasElementryVariable,
)
from plc4py.protocols.umas.readwrite.UmasDatatypeReference import (
    UmasDatatypeReference,
)
from plc4py.protocols.umas.readwrite.UmasUDTDefinition import UmasUDTDefinition
from plc4py.protocols.umas.readwrite.UmasUnlocatedVariableReference import (
    UmasUnlocatedVariableReference,
)

STRUCT_CLASS = 2
INT = 5
FIRST_CUSTOM_TYPE = 100

# Every scripted exchange counts against this, so a download that does not stop fails the
# test instead of hanging it.
MAX_EXCHANGES = 200


def struct_type(index: int) -> UmasDatatypeReference:
    return UmasDatatypeReference(
        2, 0, STRUCT_CLASS, FIRST_CUSTOM_TYPE + index, 6, f"T{index}"
    )


def symbol(name: str, data_type: int) -> UmasUnlocatedVariableReference:
    return UmasUnlocatedVariableReference(data_type, 1, 0, 0, len(name), name)


def member(name: str, data_type: int = INT) -> UmasUDTDefinition:
    return UmasUDTDefinition(data_type, 0, 0, 0, name)


class ScriptedDevice(UmasDevice):
    """A UmasDevice whose exchanges with the PLC are answered by functions of the test."""

    def __init__(
        self,
        datatype_page: Callable[[int], Tuple[int, List[UmasDatatypeReference], int]],
        type_definition: Callable[[str], Tuple[List[UmasUDTDefinition], int]],
        symbol_page: Callable[
            [int], Tuple[int, Dict[str, UmasUnlocatedVariableReference], int]
        ],
        limits: DictionaryLimits = DictionaryLimits(),
    ):
        super().__init__(
            UmasConfiguration("umas://127.0.0.1:502"), dictionary_limits=limits
        )
        self.datatype_page = datatype_page
        self.type_definition = type_definition
        self.symbol_page = symbol_page
        self.crc = 0x1234
        self.datatype_requests: List[int] = []
        self.type_definition_requests: List[str] = []
        self.symbol_requests: List[int] = []

    def _count(self) -> None:
        exchanges = (
            len(self.datatype_requests)
            + len(self.type_definition_requests)
            + len(self.symbol_requests)
        )
        if exchanges > MAX_EXCHANGES:
            raise AssertionError("the download did not stop")

    async def _send_project_info(self, transport, loop):
        self.project_crc = self.crc

    async def _send_read_memory_block(self, transport, loop):
        pass

    async def _send_unlocated_variable_datatype_request(
        self, transport, loop, offset=0
    ):
        self.datatype_requests.append(offset)
        self._count()
        await asyncio.sleep(0)
        return self.datatype_page(offset)

    async def _send_unlocated_variable_datatype_format_request(
        self, transport, loop, index, data_type_name
    ):
        self.type_definition_requests.append(data_type_name)
        self._count()
        await asyncio.sleep(0)
        return self.type_definition(data_type_name)

    async def _send_unlocated_variable_request(self, transport, loop, offset=0):
        self.symbol_requests.append(offset)
        self._count()
        await asyncio.sleep(0)
        return self.symbol_page(offset)


def one_page(records, block_length=100):
    return lambda offset: (0, records, block_length)


def no_symbols(offset):
    return 0, {}, 0


def two_members(name):
    return [member(name + "_a"), member(name + "_b")], 100


async def update(device: UmasDevice) -> None:
    await device._update_plc_project_info(None, asyncio.get_running_loop())


async def test_datatype_table_stops_at_an_offset_it_requested_before(caplog):
    # The device answers 0 -> 1 -> 2 -> 1 -> 2 ... and never ends the table.
    device = ScriptedDevice(
        lambda offset: ({0: 1, 1: 2, 2: 1}[offset], [], 10),
        two_members,
        no_symbols,
    )
    with caplog.at_level(logging.WARNING):
        await update(device)
    assert device.datatype_requests == [0, 1, 2]
    assert "requested before" in caplog.text


async def test_symbol_table_stops_at_an_offset_it_requested_before(caplog):
    device = ScriptedDevice(
        one_page([]),
        two_members,
        lambda offset: (7, {f"S{offset}": symbol(f"S{offset}", INT)}, 10),
    )
    with caplog.at_level(logging.WARNING):
        await update(device)
    assert device.symbol_requests == [0, 7]
    assert set(device.variables) == {"S0", "S7"}
    assert "requested before" in caplog.text


async def test_a_table_keeps_at_most_its_byte_limit(caplog):
    # Every page names a new offset, so only the byte limit ends the table.
    device = ScriptedDevice(
        one_page([]),
        two_members,
        lambda offset: (
            offset + 1,
            {f"S{offset}": symbol(f"S{offset}", INT)},
            100,
        ),
        DictionaryLimits(table_bytes=250),
    )
    with caplog.at_level(logging.WARNING):
        await update(device)
    assert device.symbol_requests == [0, 1, 2]
    assert set(device.variables) == {"S0", "S1"}
    assert "250 bytes" in caplog.text


async def test_the_download_requests_at_most_the_type_definition_limit(caplog):
    types = [struct_type(i) for i in range(10)]
    symbols = {f"S{i}": symbol(f"S{i}", FIRST_CUSTOM_TYPE + i) for i in range(10)}
    device = ScriptedDevice(
        one_page(types),
        two_members,
        lambda offset: (0, symbols, 10),
        DictionaryLimits(type_definitions=4),
    )
    with caplog.at_level(logging.WARNING):
        await update(device)
    assert device.type_definition_requests == ["T0", "T1", "T2", "T3"]
    # The types it did not resolve are listed without their members.
    assert set(device.variables["S3"].children) == {"T3_a", "T3_b"}
    assert isinstance(device.variables["S4"], UmasCustomVariable)
    assert device.variables["S4"].children == {}
    assert "unresolved" in caplog.text


async def test_the_download_keeps_at_most_the_type_definition_bytes():
    types = [struct_type(i) for i in range(10)]
    symbols = {f"S{i}": symbol(f"S{i}", FIRST_CUSTOM_TYPE + i) for i in range(10)}
    device = ScriptedDevice(
        one_page(types),
        two_members,
        lambda offset: (0, symbols, 10),
        DictionaryLimits(type_definition_bytes=250),
    )
    await update(device)
    assert len(device.type_definition_requests) == 3
    assert set(device.variables["S1"].children) == {"T1_a", "T1_b"}
    assert device.variables["S2"].children == {}


async def test_the_download_keeps_at_most_the_type_member_limit():
    types = [struct_type(i) for i in range(10)]
    symbols = {f"S{i}": symbol(f"S{i}", FIRST_CUSTOM_TYPE + i) for i in range(10)}
    device = ScriptedDevice(
        one_page(types),
        lambda name: ([member(f"{name}_{m}") for m in range(3)], 10),
        lambda offset: (0, symbols, 10),
        DictionaryLimits(type_members=7),
    )
    await update(device)
    assert len(device.type_definition_requests) == 3
    assert len(device.variables["S1"].children) == 3
    assert device.variables["S2"].children == {}


async def test_an_unchanged_project_is_not_downloaded_again():
    device = ScriptedDevice(one_page([]), two_members, no_symbols)
    await update(device)
    await update(device)
    assert device.datatype_requests == [0]
    device.crc = 0x4321
    await update(device)
    assert device.datatype_requests == [0, 0]


async def test_a_failed_download_is_tried_again():
    failures = [RuntimeError("connection lost")]

    def symbol_page(offset):
        if failures:
            raise failures.pop()
        return 0, {"S": symbol("S", INT)}, 10

    device = ScriptedDevice(one_page([]), two_members, symbol_page)
    with pytest.raises(RuntimeError):
        await update(device)
    await update(device)
    assert device.datatype_requests == [0, 0]
    assert isinstance(device.variables["S"], UmasElementryVariable)


async def test_concurrent_updates_download_once():
    device = ScriptedDevice(
        one_page([]), two_members, lambda offset: (0, {"S": symbol("S", INT)}, 10)
    )
    await asyncio.gather(update(device), update(device))
    assert device.datatype_requests == [0]
    assert device.symbol_requests == [0]


async def test_a_symbol_of_an_unknown_type_is_left_out_and_not_downloaded_again(
    caplog,
):
    # The datatype table does not declare type 999, e.g. because it was cut off at its
    # byte limit: that costs the symbol, not the dictionary.
    device = ScriptedDevice(
        one_page([]),
        two_members,
        lambda offset: (0, {"S": symbol("S", INT), "U": symbol("U", 999)}, 10),
    )
    with caplog.at_level(logging.WARNING):
        await update(device)
    assert set(device.variables) == {"S"}
    assert "Left out 1 symbols" in caplog.text
    await update(device)
    assert device.datatype_requests == [0]
