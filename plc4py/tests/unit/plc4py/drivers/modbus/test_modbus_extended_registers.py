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
The extended register area: the tag, the file-record requests it goes out as
(FC 0x14 / FC 0x15), the optimizer's own group and 123-register cap for it, and
an end-to-end round trip against a loopback Modbus TCP server.

Nothing in the shared driver-testsuite fixtures pins this area (no reference
driver serves file records there), so the frames are pinned here against the
behavior of plc4j's ModbusTcpConnection and plc4go's ExtendedRegister.go, the
same way the byte-order tests pin plc4j's wire table. The end-to-end half
speaks to a raw-socket server that implements FC 0x14 and FC 0x15 over an
in-memory file table: pymodbus, which the other suites use, has no
file-record data store at all.
"""

import asyncio
from typing import AsyncGenerator, Dict, List

import pytest
import pytest_asyncio

from plc4py.api.exceptions.exceptions import PlcFieldParseException, PlcRuntimeException
from plc4py.api.messages.PlcRequest import PlcReadRequest, PlcWriteRequest
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusDevice import ModbusDevice
from plc4py.drivers.modbus.ModbusReadOptimizer import (
    MAX_EXTENDED_REGISTERS_PER_REQUEST,
    ModbusReadOptimizer,
)
from plc4py.drivers.modbus.ModbusTag import (
    EXTENDED_FILE_RECORD_LENGTH,
    EXTENDED_REGISTER_REFERENCE_TYPE,
    ModbusTagBuilder,
    ModbusTagExtendedRegister,
    split_extended_register,
)
from plc4py.PlcDriverManager import PlcDriverManager
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.protocols.modbus.readwrite.ModbusPDUReadFileRecordResponse import (
    ModbusPDUReadFileRecordResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadFileRecordResponseItem import (
    ModbusPDUReadFileRecordResponseItem,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteFileRecordResponse import (
    ModbusPDUWriteFileRecordResponse,
)
from plc4py.spi.values.PlcValues import PlcDINT, PlcINT, PlcList, PlcSTRING
from plc4py.utils.GenericTypes import ByteOrder

# ---------------------------------------------------------------------------
# the file layout


def test_how_many_registers_one_file_record_file_holds():
    assert EXTENDED_FILE_RECORD_LENGTH == 10000
    assert EXTENDED_REGISTER_REFERENCE_TYPE == 6


@pytest.mark.parametrize(
    "address, length, expected",
    [
        # one file, no boundary
        (1, 1, [(1, 1, 1)]),
        (9999, 1, [(1, 9999, 1)]),
        # the last register of a file is record 9999 (0-based within the file)
        (9999, 2, [(1, 9999, 1), (2, 0, 1)]),
        # crossing the boundary
        (9990, 51, [(1, 9990, 10), (2, 0, 41)]),
        # a whole file and more
        (1, 10000, [(1, 1, 9999), (2, 0, 1)]),
        (1, 10001, [(1, 1, 9999), (2, 0, 2)]),
        # starting on a file boundary: file numbers run from 1
        (10000, 10, [(2, 0, 10)]),
        (19995, 20, [(2, 9995, 5), (3, 0, 15)]),
        # beyond the first file: file number and record number are each 16-bit fields
        (69995, 20, [(7, 9995, 5), (8, 0, 15)]),
    ],
)
def test_split_extended_register_maps_a_flat_address_onto_the_file_layout(
    address, length, expected
):
    assert split_extended_register(address, length) == expected


# ---------------------------------------------------------------------------
# the tag


def test_the_full_form_addresses_the_flat_0_based_space():
    # 100000 is register 10000 of file 2; the address the user writes is the
    # wire address, unlike every other area (plc4j
    # ModbusTagExtendedRegister.getLogicalAddress, plc4go logicalAddressOffset).
    tag = ModbusTagExtendedRegister.create("extended-register:100000:INT")
    assert tag.address == 100000
    assert tag.quantity == 1
    assert tag.data_type == ModbusDataType.INT


def test_the_short_and_shorter_forms():
    assert ModbusTagExtendedRegister.create("6x09990:INT").address == 9990
    assert ModbusTagExtendedRegister.create("609990:INT").address == 9990


def test_the_builder_dispatches_the_extended_area():
    for address_string in (
        "extended-register:1:INT",
        "6x00001:INT",
        "600001:INT",
    ):
        assert isinstance(
            ModbusTagBuilder.create(address_string), ModbusTagExtendedRegister
        )


def test_the_default_data_type_is_int():
    tag = ModbusTagExtendedRegister.create("extended-register:1")
    assert tag.data_type == ModbusDataType.INT


def test_the_selection_and_string_length_count_like_the_other_register_areas():
    tag = ModbusTagExtendedRegister.create("extended-register:100[0..3]:INT")
    assert tag.address == 100
    assert tag.quantity == 4
    assert tag.explicit_range is True
    assert tag.register_count == 4

    string = ModbusTagExtendedRegister.create("extended-register:1:STRING(4)")
    assert string.string_length == 4
    assert string.register_count == 2

    wide_string = ModbusTagExtendedRegister.create("extended-register:1:WSTRING(2)")
    assert wide_string.register_count == 2


def test_the_config_block_names_the_unit_id_and_byte_order():
    tag = ModbusTagExtendedRegister.create(
        "extended-register:1:INT{unit-id: 2, byte-order: 'BIG_ENDIAN_BYTE_SWAP'}"
    )
    assert tag.unit_id == 2
    assert tag.byte_order is ByteOrder.BIG_ENDIAN_BYTE_SWAP


def test_address_zero_is_not_addressable():
    # The area is 0-based on the wire, but its start is rejected, as plc4j's
    # ModbusTag constructor (a logical address of zero) and plc4go's
    # validateAddressAndQuantity both reject it.
    with pytest.raises(PlcFieldParseException) as exc:
        ModbusTagExtendedRegister.create("extended-register:0:INT")
    assert "address must be greater than zero" in str(exc.value)


def test_the_address_space_ends_where_the_file_number_fills_16_bits():
    # plc4j's REGISTER_MAXADDRESS. (plc4go's whole tag model is 16-bit and caps
    # the area at 65535; plc4py follows plc4j here, as it does for the register
    # count.)
    ModbusTagExtendedRegister.create("extended-register:655359999:INT")
    with pytest.raises(PlcFieldParseException) as exc:
        ModbusTagExtendedRegister.create("extended-register:655360000:INT")
    assert "Address must be less than or equal to 655359999" in str(exc.value)


def test_a_range_paying_past_the_address_space_is_refused():
    with pytest.raises(PlcFieldParseException) as exc:
        ModbusTagExtendedRegister.create("extended-register:655359999[0..1]:INT")
    assert "Last requested address is out of range" in str(exc.value)


def test_one_tag_may_span_at_most_125_registers():
    # as plc4j's ModbusTagExtendedRegister.of and plc4go's maxRegisterQuantity
    # allow
    ModbusTagExtendedRegister.create("extended-register:1[0..124]:INT")
    with pytest.raises(PlcFieldParseException) as exc:
        ModbusTagExtendedRegister.create("extended-register:1[0..125]:INT")
    assert "quantity may not be larger than 125 registers" in str(exc.value)


# ---------------------------------------------------------------------------
# the requests, pinned to the wire


def _device_for(byte_order: ByteOrder = ByteOrder.BIG_ENDIAN) -> ModbusDevice:
    return ModbusDevice(
        _configuration=ModbusConfiguration(
            "modbus://127.0.0.1:502?default-payload-byte-order=" + byte_order.name
        )
    )


class FakeModbusTransport:
    """
    Answers with a canned PDU and keeps the request bytes the driver sent, as
    the byte-order tests' does.
    """

    def __init__(self, response_pdu):
        self.response_pdu = response_pdu
        self.request_adu = None
        self.protocol = self

    def write_wait_for_response(self, data, transport, transaction_identifier, future):
        self.request_adu = bytes(data)
        future.set_result(self.response_pdu)


def _write_file_record_response() -> ModbusPDUWriteFileRecordResponse:
    # A write file record response echoes the items it wrote; the driver does
    # not inspect the echo, only that the answer is not an exception.
    return ModbusPDUWriteFileRecordResponse([])


def _words(words) -> List[int]:
    return [byte for word in words for byte in word.to_bytes(2, "big")]


@pytest.mark.asyncio
async def test_a_read_goes_out_as_read_file_record_with_one_item_per_file():
    # Address 10001 is record 1 of file 2; one register.
    tag = ModbusTagExtendedRegister.create("extended-register:10001:INT")
    device = _device_for()
    response = ModbusPDUReadFileRecordResponse(
        [ModbusPDUReadFileRecordResponseItem(6, _words([0x002A]))]
    )
    transport = FakeModbusTransport(response)

    read_response = await device.read(PlcReadRequest({"value": tag}), transport)

    adu = transport.request_adu
    # MBAP, then the PDU: function 0x14, the byte count of the items, the item
    # with reference type 6, the file number, the record number, the length in
    # registers.
    adu[6] == 1  # unit identifier
    assert adu[7] == 0x14
    assert adu[8] == 7  # one item, seven bytes
    assert adu[9] == 6  # reference type
    assert adu[10:12] == (2).to_bytes(2, "big")  # file
    assert adu[12:14] == (1).to_bytes(2, "big")  # record
    assert adu[14:16] == (1).to_bytes(2, "big")  # length in registers
    assert read_response.get_plc_value("value") == PlcINT(0x002A)


@pytest.mark.asyncio
async def test_a_read_that_crosses_a_file_boundary_sends_one_item_per_file():
    # 51 registers starting at 9990: ten stay in file 1, forty-one continue at
    # record 0 of file 2.
    tag = ModbusTagExtendedRegister.create("extended-register:9990[0..50]:INT")
    device = _device_for()
    response = ModbusPDUReadFileRecordResponse([])
    transport = FakeModbusTransport(response)

    await device.read(PlcReadRequest({"value": tag}), transport)

    adu = transport.request_adu
    assert adu[7] == 0x14
    assert adu[8] == 14  # two items, seven bytes each
    assert adu[9] == 6
    assert adu[10:12] == (1).to_bytes(2, "big")  # file 1
    assert adu[12:14] == (9990).to_bytes(2, "big")
    assert adu[14:16] == (10).to_bytes(2, "big")
    assert adu[16] == 6
    assert adu[17:19] == (2).to_bytes(2, "big")  # file 2
    assert adu[19:21] == (0).to_bytes(2, "big")  # record 0
    assert adu[21:23] == (41).to_bytes(2, "big")


@pytest.mark.asyncio
async def test_a_file_record_read_decodes_the_items_of_the_answer_in_order():
    # The request crossed the boundary, so the answer carries one item per
    # request item, and the value is the registers of all of them in order.
    # plc4j only looks at the first item and silently drops everything behind
    # the boundary - plc4go concatenates, and so do we.
    tag = ModbusTagExtendedRegister.create("extended-register:9990[0..50]:INT")
    device = _device_for()
    file1_values = list(range(100, 110))  # the ten registers that stay in file 1
    file2_values = list(range(200, 241))  # the forty-one that continue in file 2
    response = ModbusPDUReadFileRecordResponse(
        [
            ModbusPDUReadFileRecordResponseItem(6, _words(file1_values)),
            ModbusPDUReadFileRecordResponseItem(6, _words(file2_values)),
        ]
    )
    transport = FakeModbusTransport(response)

    read_response = await device.read(PlcReadRequest({"value": tag}), transport)

    assert read_response.response_code == PlcResponseCode.OK
    read_value = read_response.get_plc_value("value")
    assert read_value == PlcList([PlcINT(v) for v in file1_values + file2_values])


@pytest.mark.asyncio
async def test_a_write_goes_out_as_write_file_record():
    # Four INTs at 9998: two stay in file 1 (records 9998 and 9999), two
    # continue at record 0 of file 2, and the payload is cut along the same
    # boundary.
    tag = ModbusTagExtendedRegister.create("extended-register:9998[0..3]:INT")
    value = PlcList([PlcINT(1000), PlcINT(1001), PlcINT(1002), PlcINT(1003)])
    device = _device_for()
    transport = FakeModbusTransport(_write_file_record_response())
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": value}

    await device.write(request, transport)

    adu = transport.request_adu
    # function 0x15, the byte count of the items, then the items: reference
    # type, file, record, register length, the payload bytes
    assert adu[7] == 0x15
    assert adu[8] == 22  # two items: 7 + 4 bytes each
    # item 1: file 1, record 9998, two registers, the first half of the payload
    assert adu[9] == 6
    assert adu[10:12] == (1).to_bytes(2, "big")
    assert adu[12:14] == (9998).to_bytes(2, "big")
    assert adu[14:16] == (2).to_bytes(2, "big")
    assert adu[16:20] == bytes(_words([1000, 1001]))
    # item 2: file 2, record 0, the second half of the payload
    assert adu[20] == 6
    assert adu[21:23] == (2).to_bytes(2, "big")
    assert adu[23:25] == (0).to_bytes(2, "big")
    assert adu[25:27] == (2).to_bytes(2, "big")
    assert adu[27:31] == bytes(_words([1002, 1003]))


@pytest.mark.asyncio
async def test_an_odd_length_extended_write_is_refused():
    # A payload that is not whole registers - an odd-length string - would go
    # out as a frame no conforming device accepts, so it is refused, as plc4go
    # refuses it. (plc4j performs no check at all; the generated item
    # serializer would even truncate the length field to the whole registers.)
    tag = ModbusTagExtendedRegister.create("extended-register:1:STRING(3)")
    device = _device_for()
    transport = FakeModbusTransport(_write_file_record_response())
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcSTRING("abc")}

    with pytest.raises(PlcRuntimeException) as exc:
        await device.write(request, transport)
    assert (
        "Number of requested values (1) doesn't match number of requested addresses (2)"
        in str(exc.value)
    )
    assert transport.request_adu is None


@pytest.mark.asyncio
async def test_the_byte_swap_applies_to_the_file_record_payload():
    # The file-record payload is register bytes, so the tag's byte order lays
    # it out and the decode undoes it, exactly like the holding register area.
    device = _device_for()
    tag = ModbusTagExtendedRegister.create(
        "extended-register:1:DINT{byte-order: 'BIG_ENDIAN_BYTE_SWAP'}"
    )
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcDINT(0x01020304)}
    transport = FakeModbusTransport(_write_file_record_response())
    await device.write(request, transport)
    # big endian byte swap of 01 02 03 04 is 02 01 04 03
    assert transport.request_adu[16:20] == bytes([2, 1, 4, 3])

    response = ModbusPDUReadFileRecordResponse(
        [ModbusPDUReadFileRecordResponseItem(6, [2, 1, 4, 3])]
    )
    read_transport = FakeModbusTransport(response)
    read_response = await device.read(PlcReadRequest({"value": tag}), read_transport)
    assert read_response.get_plc_value("value").get_int() == 0x01020304


# ---------------------------------------------------------------------------
# the optimizer


def _extended_tags(count: int, base: int = 1) -> Dict[str, ModbusTagExtendedRegister]:
    return {
        f"t{i}": ModbusTagExtendedRegister.create(f"extended-register:{base + i}:INT")
        for i in range(count)
    }


def _optimizer(max_registers_per_request: int = 125) -> ModbusReadOptimizer:
    return ModbusReadOptimizer(2000, max_registers_per_request, ByteOrder.BIG_ENDIAN)


def test_extended_registers_get_their_own_group_capped_at_123():
    # 123 is the widest block that still answers within an FC 0x14 response,
    # including the two-item shape a boundary-crossing block takes, and it
    # applies even though the default register ceiling is 125.
    assert MAX_EXTENDED_REGISTERS_PER_REQUEST == 123
    blocks = _optimizer().optimize_reads(_extended_tags(130))
    assert [len(block.original_tags) for block in blocks] == [123, 7]
    for block in blocks:
        merged = block.merged_tag
        assert isinstance(merged, ModbusTagExtendedRegister)
        assert merged.data_type == ModbusDataType.WORD
    assert blocks[0].merged_tag.address == 1
    assert blocks[0].merged_tag.quantity == 123
    assert blocks[1].merged_tag.address == 124
    assert blocks[1].merged_tag.quantity == 7


def test_the_extended_cap_respects_a_smaller_register_ceiling():
    blocks = _optimizer(max_registers_per_request=50).optimize_reads(
        _extended_tags(130)
    )
    assert [len(block.original_tags) for block in blocks] == [50, 50, 30]


def test_the_extended_group_sits_between_the_input_and_discrete_areas():
    tags = {
        "coil": ModbusTagBuilder.create("coil:1:BOOL"),
        "holding": ModbusTagBuilder.create("holding-register:1:INT"),
        "input": ModbusTagBuilder.create("input-register:1:INT"),
        "extended": ModbusTagBuilder.create("extended-register:1:INT"),
        "discrete": ModbusTagBuilder.create("discrete-input:1:BOOL"),
    }
    blocks = _optimizer().optimize_reads(tags)
    assert [next(iter(block.original_tags)) for block in blocks] == [
        "coil",
        "holding",
        "input",
        "extended",
        "discrete",
    ]


def test_extended_registers_of_different_unit_ids_stay_apart():
    tags = {
        "default": ModbusTagExtendedRegister.create("extended-register:1:INT"),
        "two": ModbusTagExtendedRegister.create("extended-register:2:INT{unit-id: 2}"),
    }
    blocks = _optimizer().optimize_reads(tags)
    assert [block.merged_tag.unit_id for block in blocks] == [None, 2]


# ---------------------------------------------------------------------------
# end to end, against a loopback server


def _u16(buf: bytes, at: int) -> int:
    """The unsigned 16-bit value at offset ``at`` of ``buf``, big-endian."""
    end = at + 2
    return int.from_bytes(buf[at:end], "big")


class FileRecordSimServer:
    """
    A loopback Modbus TCP server that implements FC 0x14 and FC 0x15 over an
    in-memory file table.

    pymodbus, which the other suites use, has no file-record data store, so
    this is raw MBAP and PDU handling against the spec's layout: files of
    10000 two-byte registers, the first file numbered 1, reference type 6.
    """

    FILES = 8
    RECORDS = 10000

    def __init__(self):
        self.files: Dict[int, bytearray] = {}
        self.read_requests = 0
        self.write_requests = 0
        self._server = None
        self.url = None

    async def start(self):
        self._server = await asyncio.start_server(self._handle, "127.0.0.1", 0)
        self.url = "modbus://127.0.0.1:" + str(self._server.sockets[0].getsockname()[1])

    async def stop(self):
        self._server.close()
        await self._server.wait_closed()

    def _file(self, file_number: int) -> bytearray:
        return self.files.setdefault(file_number, bytearray(2 * self.RECORDS))

    def _exception(self, function_code: int, code: int) -> bytes:
        return bytes([function_code | 0x80, code])

    def _read_file_record(self, pdu: bytes) -> bytes:
        self.read_requests += 1
        byte_count = pdu[1]
        items = []
        position = 2
        for _ in range(byte_count // 7):
            reference_type = pdu[position]
            file_number = _u16(pdu, position + 1)
            record_number = _u16(pdu, position + 3)
            length = _u16(pdu, position + 5)
            position += 7
            file = self._file(file_number)
            start = 2 * record_number
            end = start + 2 * length
            if end > len(file):
                return self._exception(0x14, 0x02)  # illegal data address
            data = file[start:end]
            # the item's length byte counts the reference byte with the data, as
            # the generated serializer writes it
            items.append(bytes([len(data) + 1, reference_type]) + data)
        body = b"".join(items)
        return bytes([0x14, len(body)]) + body

    def _write_file_record(self, pdu: bytes) -> bytes:
        # Request: function, the byte count of the items, the items.
        # Answer: modeled the way the generated PDU code (shared by plc4j,
        # plc4go, and plc4py) parses it - a byte count, then one item per
        # request item echoing the reference type, file, record, length, and
        # the data written. A bare spec echo would not parse.
        self.write_requests += 1
        echoes = []
        position = 2
        while position < len(pdu):
            reference_type = pdu[position]
            file_number = _u16(pdu, position + 1)
            record_number = _u16(pdu, position + 3)
            length = _u16(pdu, position + 5)
            position += 7
            data_end = position + 2 * length
            data = pdu[position:data_end]
            if len(data) < 2 * length:
                return self._exception(0x15, 0x03)  # illegal data value
            position += 2 * length
            file = self._file(file_number)
            start = 2 * record_number
            end = start + 2 * length
            if end > len(file):
                return self._exception(0x15, 0x02)
            file[start:end] = data
            echoes.append(
                bytes([reference_type])
                + file_number.to_bytes(2, "big")
                + record_number.to_bytes(2, "big")
                + length.to_bytes(2, "big")
                + data
            )
        body = b"".join(echoes)
        return bytes([0x15, len(body)]) + body

    def _respond(self, pdu: bytes) -> bytes:
        if pdu[0] == 0x14:
            return self._read_file_record(pdu)
        if pdu[0] == 0x15:
            return self._write_file_record(pdu)
        return self._exception(pdu[0], 0x01)  # illegal function

    async def _handle(self, reader: asyncio.StreamReader, writer: asyncio.StreamWriter):
        try:
            while True:
                header = await reader.readexactly(7)
                transaction_id = header[0:2]
                length = int.from_bytes(header[4:6], "big")
                unit_identifier = header[6]
                pdu = await reader.readexactly(length - 1)
                response_pdu = self._respond(pdu)
                frame = (
                    transaction_id
                    + b"\x00\x00"
                    + (1 + len(response_pdu)).to_bytes(2, "big")
                    + bytes([unit_identifier])
                    + response_pdu
                )
                writer.write(frame)
                await writer.drain()
        except (asyncio.IncompleteReadError, ConnectionResetError):
            pass
        finally:
            writer.close()


@pytest_asyncio.fixture
async def sim() -> AsyncGenerator[FileRecordSimServer, None]:
    server = FileRecordSimServer()
    await server.start()
    try:
        yield server
    finally:
        await server.stop()


def _write_request(connection, tag, value):
    with connection.write_request_builder() as builder:
        builder.add_item("w", tag, value)
        return builder.build()


def _read_request(connection, items):
    with connection.read_request_builder() as builder:
        for alias, tag in items:
            builder.add_item(alias, tag)
        return builder.build()


@pytest.mark.asyncio
async def test_an_extended_register_write_read_round_trip(sim):
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        values = [PlcINT(value) for value in range(100, 110)]
        tag = "extended-register:50[0..9]:INT"
        assert (
            await connection.execute(_write_request(connection, tag, PlcList(values)))
        ).response_code == PlcResponseCode.OK
        response = await connection.execute(_read_request(connection, [("r", tag)]))

    assert sim.write_requests == 1
    assert sim.read_requests == 1
    assert response.response_code == PlcResponseCode.OK
    assert response.tags["r"].response_code == PlcResponseCode.OK
    assert response.tags["r"].value == PlcList(values)


@pytest.mark.asyncio
async def test_an_extended_register_round_trip_across_a_file_boundary(sim):
    # 10 registers starting at 9995: five stay in file 1, five continue at
    # record 0 of file 2 - both halves of the request and both items of the
    # answer have to line up for the values to come back whole.
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        values = [PlcINT(value) for value in range(1, 11)]
        tag = "extended-register:9995[0..9]:INT"
        assert (
            await connection.execute(_write_request(connection, tag, PlcList(values)))
        ).response_code == PlcResponseCode.OK
        response = await connection.execute(_read_request(connection, [("r", tag)]))

    assert response.tags["r"].response_code == PlcResponseCode.OK
    assert response.tags["r"].value == PlcList(values)


@pytest.mark.asyncio
async def test_a_merged_extended_register_read_is_one_request(sim):
    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        await connection.execute(
            _write_request(connection, "extended-register:1:INT", PlcINT(7))
        )
        await connection.execute(
            _write_request(connection, "extended-register:2:INT", PlcINT(9))
        )
        reads_before = sim.read_requests
        response = await connection.execute(
            _read_request(
                connection,
                [
                    ("first", "extended-register:1:INT"),
                    ("second", "extended-register:2:INT"),
                ],
            )
        )

    assert sim.read_requests - reads_before == 1
    assert response.tags["first"].value == PlcINT(7)
    assert response.tags["second"].value == PlcINT(9)


@pytest.mark.asyncio
async def test_extended_register_layout_against_a_pre_seeded_file(sim):
    # File 2, record 0 (address 10000) holds the big-endian words 01 02 03 04:
    # a big-endian DINT read of it comes back as 0x01020304, and the same
    # registers read as two INTs come back as 0x0102 and 0x0304.
    sim.files[2] = bytearray(2 * FileRecordSimServer.RECORDS)
    sim.files[2][0:4] = bytes([1, 2, 3, 4])

    driver_manager = PlcDriverManager()
    async with driver_manager.connection(sim.url) as connection:
        dint = await connection.execute(
            _read_request(connection, [("d", "extended-register:10000:DINT")])
        )
        words = await connection.execute(
            _read_request(
                connection,
                [
                    ("low", "extended-register:10000:INT"),
                    ("high", "extended-register:10001:INT"),
                ],
            )
        )

    assert dint.tags["d"].value == PlcDINT(0x01020304)
    assert words.tags["low"].value == PlcINT(0x0102)
    assert words.tags["high"].value == PlcINT(0x0304)
