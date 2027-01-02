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
"""
End-to-end checks of the merged multi-tag read over a real TCP transport.

The shared driver-testsuite fixtures pin the exact bytes of the merged requests
and the unit tests pin the optimizer's merge and split rules. Neither goes
through a socket, so this module starts a loopback Modbus TCP server
(pymodbus, in-process, on an ephemeral port) that counts the requests it
answers, and drives the driver against it the way a user would.
"""

from typing import AsyncGenerator

import pytest
import pytest_asyncio
from pymodbus.pdu import ModbusControlBlock
from pymodbus.server import ModbusTcpServer
from pymodbus.simulator.simdata import SimData
from pymodbus.simulator.simdevice import SimDevice
from pymodbus.simulator.simutils import DataType

from plc4py.PlcDriverManager import PlcDriverManager
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.spi.values.PlcValues import PlcBOOL, PlcINT

POINTS = 1000


def _sim_device() -> SimDevice:
    return SimDevice(
        1,
        simdata=(
            [SimData(0, values=[False] * POINTS, datatype=DataType.BITS)],  # coils
            [SimData(0, values=[False] * POINTS, datatype=DataType.BITS)],  # discrete
            [SimData(0, values=[0] * POINTS, datatype=DataType.REGISTERS)],  # holding
            [SimData(0, values=[0] * POINTS, datatype=DataType.REGISTERS)],  # input
        ),
        mcb=ModbusControlBlock(),
    )


class SimServer:
    """A loopback Modbus TCP server that counts the requests it answers."""

    def __init__(self, modbus_server: ModbusTcpServer):
        self.port = modbus_server.transport.sockets[0].getsockname()[1]
        self.url = f"modbus://127.0.0.1:{self.port}"
        self.reads = 0
        self.writes = 0

        # The server's request handler resolves these on every request, so
        # wrapping them counts every request the driver puts on the wire.
        orig_get = modbus_server.context.async_getValues
        orig_set = modbus_server.context.async_setValues
        counts = self

        async def counting_get(device_id, func_code, address, count=1):
            counts.reads += 1
            return await orig_get(device_id, func_code, address, count)

        async def counting_set(device_id, func_code, address, values):
            counts.writes += 1
            return await orig_set(device_id, func_code, address, values)

        modbus_server.context.async_getValues = counting_get
        modbus_server.context.async_setValues = counting_set


@pytest_asyncio.fixture
async def sim() -> AsyncGenerator[SimServer, None]:
    server = ModbusTcpServer([_sim_device()], address=("127.0.0.1", 0))
    await server.serve_forever(background=True)
    try:
        yield SimServer(server)
    finally:
        await server.shutdown()


def _read_request(connection, items):
    with connection.read_request_builder() as builder:
        for alias, tag in items:
            builder.add_item(alias, tag)
        return builder.build()


def _write_request(connection, tag, value):
    with connection.write_request_builder() as builder:
        builder.add_item("w", tag, value)
        return builder.build()


@pytest.mark.asyncio
async def test_merged_read_of_holding_registers_is_one_request(sim):
    # Three tags, two adjacent and one distant: the span (10 registers) fits
    # under the max-registers-per-request default of 125, so plc4j and plc4go
    # answer the request with a single block read - and so must plc4py.
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        await connection.execute(_write_request(connection, "4x00001", PlcINT(83)))
        await connection.execute(_write_request(connection, "4x00010", PlcINT(17)))
        reads_before = sim.reads
        response = await connection.execute(
            _read_request(
                connection,
                [("first", "4x00001"), ("second", "4x00002"), ("third", "4x00010")],
            )
        )

    assert sim.reads - reads_before == 1, "the merged read went out as several requests"
    for alias, expected in (("first", 83), ("second", 0), ("third", 17)):
        tag = response.tags[alias]
        assert tag.response_code == PlcResponseCode.OK, alias
        assert tag.value == PlcINT(expected), alias


@pytest.mark.asyncio
async def test_registers_beyond_the_ceiling_are_split(sim):
    # The span (200 registers) exceeds the max-registers-per-request default
    # of 125, so the tags must go out as two requests.
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        reads_before = sim.reads
        response = await connection.execute(
            _read_request(connection, [("near", "4x00001"), ("far", "4x00200")])
        )

    assert sim.reads - reads_before == 2, "the read was not split at the ceiling"
    for alias in ("near", "far"):
        assert response.tags[alias].response_code == PlcResponseCode.OK, alias
        assert response.tags[alias].value == PlcINT(0), alias


@pytest.mark.asyncio
async def test_merged_read_of_coils_is_one_request(sim):
    # The bit areas re-align their bits to a byte boundary when the block
    # answer is split back apart; this pins that re-alignment on a socket,
    # which the shared fixtures do not cover (they only merge register areas).
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        reads_before = sim.reads
        response = await connection.execute(
            _read_request(
                connection,
                [("first", "0x00001"), ("second", "0x00002"), ("third", "0x00010")],
            )
        )

    assert (
        sim.reads - reads_before == 1
    ), "the merged coil read went out as several requests"
    for alias in ("first", "second", "third"):
        tag = response.tags[alias]
        assert tag.response_code == PlcResponseCode.OK, alias
        assert tag.value == PlcBOOL(False), alias
