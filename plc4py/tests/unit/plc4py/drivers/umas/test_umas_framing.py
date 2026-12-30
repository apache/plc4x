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
from typing import List

from plc4py.drivers.umas.UmasProtocol import UmasProtocol
from plc4py.protocols.umas.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.utils.GenericTypes import ByteOrder

# The function key of a read variables request: its answer is a block of bytes.
READ_VARIABLES = 0x22


def adu_bytes(transaction_identifier: int, pdu: List[int]) -> bytes:
    adu = ModbusTcpADU(transaction_identifier, 1, pdu)
    write_buffer = WriteBufferByteBased(adu.length_in_bytes(), ByteOrder.BIG_ENDIAN)
    adu.serialize(write_buffer)
    return bytes(write_buffer.get_bytes())


def read_answer(transaction_identifier: int, block: List[int]) -> bytes:
    return adu_bytes(transaction_identifier, [0x5A, 0x00, 0xFE] + block)


def waiting_protocol(*transaction_identifiers: int):
    loop = asyncio.get_running_loop()
    protocol = UmasProtocol(loop.create_future(), False, 1)
    futures = []
    for transaction_identifier in transaction_identifiers:
        future = loop.create_future()
        protocol.messages[transaction_identifier] = (READ_VARIABLES, future)
        futures.append(future)
    return protocol, futures


async def test_an_answer_split_across_segments_completes_once_whole():
    protocol, (future,) = waiting_protocol(7)
    frame = read_answer(7, [0x01, 0x02, 0x03])

    # The header alone, then the header's last byte with part of the PDU, then the rest.
    for segment in (frame[:5], frame[5:9], frame[9:]):
        assert not future.done()
        protocol.data_received(segment)

    assert future.result().block == [0x01, 0x02, 0x03]
    assert protocol.messages == {}


async def test_an_answer_arriving_byte_by_byte_completes_once_whole():
    protocol, (future,) = waiting_protocol(7)
    frame = read_answer(7, [0x0A, 0x0B])

    for i in range(len(frame)):
        assert not future.done()
        protocol.data_received(frame[i : i + 1])

    assert future.result().block == [0x0A, 0x0B]


async def test_two_answers_in_one_segment_complete_both_requests():
    protocol, (first, second) = waiting_protocol(8, 9)

    protocol.data_received(read_answer(8, [0x01, 0x02]) + read_answer(9, [0x03]))

    assert first.result().block == [0x01, 0x02]
    assert second.result().block == [0x03]
    assert protocol.messages == {}


async def test_an_answer_followed_by_part_of_the_next_keeps_the_part():
    protocol, (first, second) = waiting_protocol(8, 9)
    next_frame = read_answer(9, [0x03, 0x04])

    protocol.data_received(read_answer(8, [0x01]) + next_frame[:4])
    assert first.result().block == [0x01]
    assert not second.done()

    protocol.data_received(next_frame[4:])
    assert second.result().block == [0x03, 0x04]


async def test_bytes_that_are_no_modbus_tcp_header_are_skipped():
    protocol, (future,) = waiting_protocol(7)

    # Read as a header, each position gives a protocol identifier other than 0.
    protocol.data_received(bytes([0xFF, 0xFF, 0xFF, 0xFF]))
    protocol.data_received(bytes([0xFF, 0xFF, 0xFF]) + read_answer(7, [0x05]))

    assert future.result().block == [0x05]


async def test_an_answer_that_does_not_parse_fails_its_request_and_not_the_next():
    protocol, (broken, good) = waiting_protocol(8, 9)
    # A read answer needs a status byte after the pairing key: this one ends before it.
    broken_frame = adu_bytes(8, [0x5A, 0x00])

    protocol.data_received(broken_frame + read_answer(9, [0x06]))

    assert broken.exception() is not None
    assert good.result().block == [0x06]
    assert protocol.messages == {}


async def test_a_lost_connection_drops_a_partly_received_answer():
    protocol, (future,) = waiting_protocol(7)
    protocol.data_received(read_answer(7, [0x01, 0x02])[:8])

    protocol.connection_lost(None)
    assert future.exception() is not None

    # A new answer on a new stream starts from an empty buffer.
    loop = asyncio.get_running_loop()
    future = loop.create_future()
    protocol.messages[7] = (READ_VARIABLES, future)
    protocol.data_received(read_answer(7, [0x09]))
    assert future.result().block == [0x09]
