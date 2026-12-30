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
from types import SimpleNamespace
from typing import Dict, List

import pytest

from plc4py.api.exceptions.exceptions import PlcRuntimeException
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasDevice import UmasDevice
from plc4py.drivers.umas.UmasProtocol import UmasProtocol
from plc4py.drivers.umas.UmasVariables import UmasVariable
from plc4py.protocols.umas.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.spi.generation.ReadBuffer import ReadBufferByteBased
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.utils.GenericTypes import ByteOrder

# Short enough to keep the tests fast, long enough for an answer the test sends at once.
TIMEOUT_URL = "umas://127.0.0.1?request-timeout-ms=50"
# What a test waits at most for something that should take one request timeout.
TEST_BOUND = 2.0


def test_the_request_timeout_defaults_to_that_of_plc4j_and_plc4go():
    assert UmasConfiguration("umas://127.0.0.1").request_timeout_ms == 4000


def test_the_request_timeout_is_read_from_the_url():
    assert UmasConfiguration(TIMEOUT_URL).request_timeout_ms == 50


# strconv.ParseUint(value, 10, 32), as plc4go parses it: no sign, no blanks, at most 2^32 - 1
@pytest.mark.parametrize(
    "value", ["0", "-5", "soon", "+5", "%205", "5_000", "4294967296"]
)
def test_a_request_timeout_which_is_not_a_positive_number_is_refused(value):
    with pytest.raises(ValueError):
        UmasConfiguration(f"umas://127.0.0.1?request-timeout-ms={value}")


class ScriptedProtocol:
    """Stands in for UmasProtocol: answers a request only while answering is on."""

    def __init__(self):
        self.answering = False
        self.pending: Dict[int, asyncio.Future] = {}
        self._next_id = 0

    def write_wait_for_response(self, request_pdu, transport, message_future) -> int:
        self._next_id += 1
        self.pending[self._next_id] = message_future
        if self.answering:
            # A project status answer: blocks 3 and 4 make up the project CRC.
            message_future.set_result(
                SimpleNamespace(number_of_blocks=5, blocks=[0, 0, 0, 0x10, 0x20])
            )
        return self._next_id

    def forget(self, transaction_id: int) -> None:
        self.pending.pop(transaction_id, None)


class DownloadCountingDevice(UmasDevice):
    """Answers the dictionary download at once, it is tested elsewhere."""

    def __init__(self):
        super().__init__(UmasConfiguration(TIMEOUT_URL))
        self.downloads = 0

    async def _download_data_dictionary(
        self, transport, loop
    ) -> Dict[str, UmasVariable]:
        self.downloads += 1
        return {}


async def test_a_request_the_device_does_not_answer_fails_and_releases_the_lock():
    protocol = ScriptedProtocol()
    transport = SimpleNamespace(protocol=protocol)
    device = DownloadCountingDevice()
    loop = asyncio.get_running_loop()

    with pytest.raises(PlcRuntimeException, match="did not answer"):
        await asyncio.wait_for(
            device._update_plc_project_info(transport, loop), TEST_BOUND
        )
    assert not device._dictionary_lock.locked()
    assert protocol.pending == {}
    assert device.downloads == 0

    # The device answers again: the next request checks the project and downloads.
    protocol.answering = True
    await asyncio.wait_for(device._update_plc_project_info(transport, loop), TEST_BOUND)
    assert device.project_crc == 0x30
    assert device.downloads == 1


async def test_a_request_waiting_for_the_lock_runs_once_the_unanswered_one_failed():
    protocol = ScriptedProtocol()
    transport = SimpleNamespace(protocol=protocol)
    device = DownloadCountingDevice()
    loop = asyncio.get_running_loop()

    first = asyncio.ensure_future(device._update_plc_project_info(transport, loop))
    await asyncio.sleep(0)
    protocol.answering = True
    second = asyncio.ensure_future(device._update_plc_project_info(transport, loop))
    results = await asyncio.wait_for(
        asyncio.gather(first, second, return_exceptions=True), TEST_BOUND
    )
    assert isinstance(results[0], PlcRuntimeException)
    assert results[1] is None
    assert device.downloads == 1


def adu_bytes(transaction_identifier: int, pdu: List[int]) -> bytes:
    adu = ModbusTcpADU(transaction_identifier, 1, pdu)
    write_buffer = WriteBufferByteBased(adu.length_in_bytes(), ByteOrder.BIG_ENDIAN)
    adu.serialize(write_buffer)
    return bytes(write_buffer.get_bytes())


class RecordingTransport:
    def __init__(self, protocol: UmasProtocol):
        self.protocol = protocol
        self.written: List[bytes] = []

    def write(self, data) -> None:
        self.written.append(bytes(data))


def transaction_of(frame: bytes) -> int:
    return ModbusTcpADU.static_parse(
        ReadBufferByteBased(bytearray(frame), ByteOrder.BIG_ENDIAN)
    ).transaction_identifier


async def test_an_answer_after_the_timeout_is_dropped(caplog):
    loop = asyncio.get_running_loop()
    protocol = UmasProtocol(loop.create_future(), False, 1)
    transport = RecordingTransport(protocol)
    device = UmasDevice(UmasConfiguration(TIMEOUT_URL))

    with pytest.raises(PlcRuntimeException, match="did not answer"):
        await asyncio.wait_for(device._send_project_info(transport, loop), TEST_BOUND)
    assert protocol.messages == {}

    # The answer arrives late: it is dropped and the connection keeps working.
    late = adu_bytes(transaction_of(transport.written[0]), [0x5A, 0x00, 0xFE])
    with caplog.at_level(logging.WARNING):
        protocol.data_received(late)
    assert "not waited for" in caplog.text
    assert protocol.messages == {}


async def test_a_modbus_error_answer_fails_the_request_at_once():
    loop = asyncio.get_running_loop()
    protocol = UmasProtocol(loop.create_future(), False, 1)
    transport = RecordingTransport(protocol)
    device = UmasDevice(UmasConfiguration("umas://127.0.0.1?request-timeout-ms=60000"))

    request = asyncio.ensure_future(device._send_project_info(transport, loop))
    await asyncio.sleep(0)
    # Function 0x5A with the error flag, exception code 1.
    protocol.data_received(
        adu_bytes(transaction_of(transport.written[0]), [0xDA, 0x01])
    )
    with pytest.raises(PlcRuntimeException, match="Modbus error"):
        await asyncio.wait_for(request, TEST_BOUND)
    assert protocol.messages == {}


async def test_a_lost_connection_fails_the_waiting_requests_at_once():
    loop = asyncio.get_running_loop()
    protocol = UmasProtocol(loop.create_future(), False, 1)
    transport = RecordingTransport(protocol)
    device = UmasDevice(UmasConfiguration("umas://127.0.0.1?request-timeout-ms=60000"))

    request = asyncio.ensure_future(device._send_project_info(transport, loop))
    await asyncio.sleep(0)
    protocol.connection_lost(None)
    with pytest.raises(PlcRuntimeException, match="closed"):
        await asyncio.wait_for(request, TEST_BOUND)
    assert protocol.messages == {}
