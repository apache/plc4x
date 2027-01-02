#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with the work for additional information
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
The register layouts the four byte orders produce, pinned to the wire table of plc4j's
ModbusTcpByteOrderWireTest (plc4go's RegisterCodec_test.go and the .NET Reorder tests pin
the same table). The frames are injected directly at the driver boundary, as the
Java test injects them at the transport boundary, so no device is needed.
"""

import struct

import pytest

from plc4py.api.exceptions.exceptions import PlcFieldParseException
from plc4py.api.messages.PlcRequest import PlcReadRequest, PlcWriteRequest
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.drivers.modbus.ModbusByteOrder import (
    byte_swap,
    effective_byte_order,
    is_byte_swapped,
    to_plain_order,
)
from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusDevice import ModbusDevice
from plc4py.drivers.modbus.ModbusTag import ModbusTagCoil, ModbusTagHoldingRegister
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.protocols.modbus.readwrite.ModbusPDUReadCoilsResponse import (
    ModbusPDUReadCoilsResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadHoldingRegistersResponse import (
    ModbusPDUReadHoldingRegistersResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteMultipleCoilsResponse import (
    ModbusPDUWriteMultipleCoilsResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteMultipleHoldingRegistersResponse import (
    ModbusPDUWriteMultipleHoldingRegistersResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteSingleRegisterResponse import (
    ModbusPDUWriteSingleRegisterResponse,
)
from plc4py.spi.values.PlcValues import (
    PlcBOOL,
    PlcBYTE,
    PlcDINT,
    PlcINT,
    PlcList,
    PlcLINT,
    PlcLREAL,
    PlcREAL,
    PlcSINT,
    PlcUINT,
    PlcUSINT,
    PlcWORD,
)
from plc4py.utils.GenericTypes import ByteOrder

# The values have the big-endian bytes 1, 2, 3, 4 (32 bit) and 1..8 (64 bit), most
# significant byte first, as in the layouts() of the Java test.
INT_16 = 0x0102
INT_32 = 0x01020304
INT_64 = 0x0102030405060708
REAL_32 = struct.unpack(">f", bytes([1, 2, 3, 4]))[0]
LREAL_64 = struct.unpack(">d", bytes([1, 2, 3, 4, 5, 6, 7, 8]))[0]

# Wire bytes per mode, from the layout table of plc4j's ModbusTcpByteOrderWireTest.
LAYOUTS = {
    ByteOrder.BIG_ENDIAN: (
        bytes([1, 2]),
        bytes([1, 2, 3, 4]),
        bytes([1, 2, 3, 4, 5, 6, 7, 8]),
    ),
    ByteOrder.LITTLE_ENDIAN: (
        bytes([2, 1]),
        bytes([4, 3, 2, 1]),
        bytes([8, 7, 6, 5, 4, 3, 2, 1]),
    ),
    ByteOrder.BIG_ENDIAN_BYTE_SWAP: (
        bytes([2, 1]),
        bytes([2, 1, 4, 3]),
        bytes([2, 1, 4, 3, 6, 5, 8, 7]),
    ),
    ByteOrder.LITTLE_ENDIAN_BYTE_SWAP: (
        bytes([1, 2]),
        bytes([3, 4, 1, 2]),
        bytes([7, 8, 5, 6, 3, 4, 1, 2]),
    ),
}

# A lone value narrower than a register sits in the low part of the register's 16-bit number in
# every layout: 42 is 0x002A, -42 is 0x00D6, true is 0x0001, and each mode lays that number out
# like any other 16-bit value. (plc4j reads and writes the low byte of the register the same way.)
LAYOUTS_8 = {
    ByteOrder.BIG_ENDIAN: (
        bytes([0x00, 0x2A]),
        bytes([0x00, 0xD6]),
        bytes([0x00, 0x01]),
    ),
    ByteOrder.LITTLE_ENDIAN: (
        bytes([0x2A, 0x00]),
        bytes([0xD6, 0x00]),
        bytes([0x01, 0x00]),
    ),
    ByteOrder.BIG_ENDIAN_BYTE_SWAP: (
        bytes([0x2A, 0x00]),
        bytes([0xD6, 0x00]),
        bytes([0x01, 0x00]),
    ),
    ByteOrder.LITTLE_ENDIAN_BYTE_SWAP: (
        bytes([0x00, 0x2A]),
        bytes([0x00, 0xD6]),
        bytes([0x00, 0x01]),
    ),
}
VALUES_8 = (
    (ModbusDataType.USINT, PlcUSINT(0x2A), 0),
    (ModbusDataType.BYTE, PlcBYTE(0x2A), 0),
    (ModbusDataType.SINT, PlcSINT(-42), 1),
    (ModbusDataType.BOOL, PlcBOOL(True), 2),
)

# (data type, the value whose bytes are 1, 2, ...) per width.
VALUES_16 = (
    (ModbusDataType.INT, PlcINT(INT_16)),
    (ModbusDataType.UINT, PlcUINT(INT_16)),
    (ModbusDataType.WORD, PlcWORD(INT_16)),
)
VALUES_32 = (
    (ModbusDataType.DINT, PlcDINT(INT_32)),
    (ModbusDataType.REAL, PlcREAL(REAL_32)),
)
VALUES_64 = (
    (ModbusDataType.LINT, PlcLINT(INT_64)),
    (ModbusDataType.LREAL, PlcLREAL(LREAL_64)),
)


def _device_for(byte_order: ByteOrder) -> ModbusDevice:
    return ModbusDevice(
        _configuration=ModbusConfiguration(
            "modbus://127.0.0.1:502?default-payload-byte-order=" + byte_order.name
        )
    )


class FakeModbusTransport:
    """
    Answers with a canned PDU and keeps the request bytes the driver sent, as plc4j's
    FakeModbusTcpServer keeps them to assert the written bytes.
    """

    def __init__(self, response_pdu):
        self.response_pdu = response_pdu
        self.request_adu = None
        self.protocol = self

    def write_wait_for_response(self, data, transport, transaction_identifier, future):
        self.request_adu = bytes(data)
        future.set_result(self.response_pdu)


def test_the_byte_swap_maps_the_plain_layouts_to_the_swap_layouts():
    """The swap modes are the plain ones with the bytes of every register exchanged."""
    big_endian_32, big_endian_64 = LAYOUTS[ByteOrder.BIG_ENDIAN][1:]
    little_endian_32, little_endian_64 = LAYOUTS[ByteOrder.LITTLE_ENDIAN][1:]

    assert byte_swap(big_endian_32) == LAYOUTS[ByteOrder.BIG_ENDIAN_BYTE_SWAP][1]
    assert byte_swap(big_endian_64) == LAYOUTS[ByteOrder.BIG_ENDIAN_BYTE_SWAP][2]
    assert byte_swap(little_endian_32) == LAYOUTS[ByteOrder.LITTLE_ENDIAN_BYTE_SWAP][1]
    assert byte_swap(little_endian_64) == LAYOUTS[ByteOrder.LITTLE_ENDIAN_BYTE_SWAP][2]


def test_the_byte_swap_is_its_own_inverse():
    for byte_order in (
        ByteOrder.BIG_ENDIAN_BYTE_SWAP,
        ByteOrder.LITTLE_ENDIAN_BYTE_SWAP,
    ):
        for width in (1, 2):
            layout = LAYOUTS[byte_order][width]
            assert byte_swap(byte_swap(layout)) == layout


def test_the_byte_swap_leaves_a_trailing_odd_byte_alone():
    assert byte_swap(bytes([1, 2, 3])) == bytes([2, 1, 3])
    assert byte_swap(b"") == b""


def test_which_modes_swap_and_which_plain_order_their_codec_uses():
    for byte_order, swapped in (
        (ByteOrder.BIG_ENDIAN, False),
        (ByteOrder.LITTLE_ENDIAN, False),
        (ByteOrder.BIG_ENDIAN_BYTE_SWAP, True),
        (ByteOrder.LITTLE_ENDIAN_BYTE_SWAP, True),
    ):
        assert is_byte_swapped(byte_order) is swapped

    assert to_plain_order(ByteOrder.BIG_ENDIAN) is ByteOrder.BIG_ENDIAN
    assert to_plain_order(ByteOrder.BIG_ENDIAN_BYTE_SWAP) is ByteOrder.BIG_ENDIAN
    assert to_plain_order(ByteOrder.LITTLE_ENDIAN) is ByteOrder.LITTLE_ENDIAN
    assert to_plain_order(ByteOrder.LITTLE_ENDIAN_BYTE_SWAP) is ByteOrder.LITTLE_ENDIAN


def _assert_layout_writes(byte_order: ByteOrder):
    layout_16, layout_32, layout_64 = LAYOUTS[byte_order]
    device = _device_for(byte_order)
    for data_type, value, wire in (
        *[(d, v, layout_16) for d, v in VALUES_16],
        *[(d, v, layout_32) for d, v in VALUES_32],
        *[(d, v, layout_64) for d, v in VALUES_64],
    ):
        tag = ModbusTagHoldingRegister.create("holding-register:1:" + data_type.name)
        written = bytes(device._serialize_data_items(tag, value, byte_order))
        if is_byte_swapped(byte_order):
            written = byte_swap(written)
        assert written == wire, f"{data_type.name} in {byte_order.name}"


@pytest.mark.parametrize("byte_order", list(LAYOUTS))
def test_each_mode_lays_out_the_register_bytes_as_plc4j_does(byte_order):
    _assert_layout_writes(byte_order)


@pytest.mark.parametrize("byte_order", list(LAYOUTS_8))
def test_each_mode_lays_out_a_lone_byte_or_bit_value_in_the_low_part_of_its_register(
    byte_order,
):
    usint_wire, sint_wire, bool_wire = LAYOUTS_8[byte_order]
    device = _device_for(byte_order)
    for data_type, value, wire_index in VALUES_8:
        wire = (usint_wire, sint_wire, bool_wire)[wire_index]
        tag = ModbusTagHoldingRegister.create("holding-register:1:" + data_type.name)
        written = bytes(device._serialize_data_items(tag, value, byte_order))
        if is_byte_swapped(byte_order):
            written = byte_swap(written)
        assert written == wire, f"{data_type.name} in {byte_order.name}"


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(LAYOUTS_8))
async def test_each_mode_reads_back_the_lone_byte_or_bit_value(byte_order):
    usint_wire, sint_wire, bool_wire = LAYOUTS_8[byte_order]
    device = _device_for(byte_order)
    for data_type, value, wire_index in VALUES_8:
        wire = (usint_wire, sint_wire, bool_wire)[wire_index]
        tag = ModbusTagHoldingRegister.create("holding-register:1:" + data_type.name)
        transport = FakeModbusTransport(
            ModbusPDUReadHoldingRegistersResponse(list(wire))
        )
        response = await device.read(PlcReadRequest({"value": tag}), transport)
        assert response.response_code == PlcResponseCode.OK
        read_value = response.get_plc_value("value")
        if data_type is ModbusDataType.BOOL:
            assert read_value.get_bool() == value.get_bool(), data_type.name
        else:
            assert read_value.get_int() == value.get_int(), data_type.name


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(LAYOUTS_8))
async def test_the_lone_byte_or_bit_value_goes_out_as_plc4j_writes_it(byte_order):
    """
    A lone 8-bit value pads to a two-byte payload, so it goes out as write single
    register (0x06) with the register's bytes as its value, as plc4j's
    getWriteRequestPdu does for a two-byte payload.
    """
    usint_wire, sint_wire, bool_wire = LAYOUTS_8[byte_order]
    device = _device_for(byte_order)
    for data_type, value, wire_index in VALUES_8:
        wire = (usint_wire, sint_wire, bool_wire)[wire_index]
        tag = ModbusTagHoldingRegister.create("holding-register:1:" + data_type.name)
        request = PlcWriteRequest({"value": tag})
        request.values = {"value": value}
        transport = FakeModbusTransport(
            ModbusPDUWriteSingleRegisterResponse(
                tag.address, int.from_bytes(wire, "big")
            )
        )
        response = await device.write(request, transport)
        assert response.response_code == PlcResponseCode.OK

        adu = transport.request_adu
        assert adu[7] == 0x06
        assert adu[10:12] == wire, f"{data_type.name} in {byte_order.name}"


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(LAYOUTS))
async def test_each_mode_reads_back_what_it_wrote(byte_order):
    layout_16, layout_32, layout_64 = LAYOUTS[byte_order]
    device = _device_for(byte_order)
    for data_type, value, wire in (
        *[(d, v, layout_16) for d, v in VALUES_16],
        *[(d, v, layout_32) for d, v in VALUES_32],
        *[(d, v, layout_64) for d, v in VALUES_64],
    ):
        tag = ModbusTagHoldingRegister.create("holding-register:1:" + data_type.name)
        transport = FakeModbusTransport(
            ModbusPDUReadHoldingRegistersResponse(list(wire))
        )
        response = await device.read(PlcReadRequest({"value": tag}), transport)
        assert response.response_code == PlcResponseCode.OK
        read_value = response.get_plc_value("value")
        if data_type in (ModbusDataType.REAL, ModbusDataType.LREAL):
            assert read_value.get_float() == value.get_float(), data_type.name
        else:
            assert read_value.get_int() == value.get_int(), data_type.name


@pytest.mark.asyncio
async def test_the_written_bytes_go_out_as_plc4j_writes_them():
    """
    The full write path, as plc4j's test_written asserts on the ADU bytes: a two-byte
    payload goes out as write single register (0x06), wider payloads as write multiple
    (0x10) with the register count from the tag's layout.
    """
    for byte_order, (layout_16, layout_32, layout_64) in LAYOUTS.items():
        device = _device_for(byte_order)
        for data_type, value, wire in (
            *[(d, v, layout_16) for d, v in VALUES_16],
            *[(d, v, layout_32) for d, v in VALUES_32],
            *[(d, v, layout_64) for d, v in VALUES_64],
        ):
            tag = ModbusTagHoldingRegister.create(
                "holding-register:1:" + data_type.name
            )
            request = PlcWriteRequest({"value": tag})
            request.values = {"value": value}
            if len(wire) == 2:
                transport = FakeModbusTransport(
                    ModbusPDUWriteSingleRegisterResponse(
                        tag.address, int.from_bytes(wire, "big")
                    )
                )
            else:
                transport = FakeModbusTransport(
                    ModbusPDUWriteMultipleHoldingRegistersResponse(
                        tag.address, len(wire) // 2
                    )
                )
            response = await device.write(request, transport)
            assert response.response_code == PlcResponseCode.OK

            adu = transport.request_adu
            if len(wire) == 2:
                assert adu[7] == 0x06
                assert adu[10:12] == wire, f"{data_type.name} in {byte_order.name}"
            else:
                assert adu[7] == 0x10
                assert adu[13:] == wire, f"{data_type.name} in {byte_order.name}"


@pytest.mark.asyncio
async def test_the_tag_byte_order_overrides_the_connection_default():
    device = _device_for(ByteOrder.BIG_ENDIAN)
    layout_16, layout_32, layout_64 = LAYOUTS[ByteOrder.LITTLE_ENDIAN_BYTE_SWAP]
    for data_type, value, wire in (
        *[(d, v, layout_16) for d, v in VALUES_16],
        *[(d, v, layout_32) for d, v in VALUES_32],
        *[(d, v, layout_64) for d, v in VALUES_64],
    ):
        tag = ModbusTagHoldingRegister.create(
            "holding-register:1:"
            + data_type.name
            + "{byte-order: 'LITTLE_ENDIAN_BYTE_SWAP'}"
        )
        transport = FakeModbusTransport(
            ModbusPDUReadHoldingRegistersResponse(list(wire))
        )
        response = await device.read(PlcReadRequest({"value": tag}), transport)
        read_value = response.get_plc_value("value")
        if data_type in (ModbusDataType.REAL, ModbusDataType.LREAL):
            assert read_value.get_float() == value.get_float(), data_type.name
        else:
            assert read_value.get_int() == value.get_int(), data_type.name


def test_the_tag_address_names_the_byte_order():
    tag = ModbusTagHoldingRegister.create(
        "holding-register:1:DINT{byte-order: 'BIG_ENDIAN_BYTE_SWAP'}"
    )
    assert tag.byte_order is ByteOrder.BIG_ENDIAN_BYTE_SWAP


def test_the_tag_address_names_the_byte_order_with_double_quotes():
    tag = ModbusTagHoldingRegister.create(
        'holding-register:1:DINT{byte-order: "LITTLE_ENDIAN_BYTE_SWAP"}'
    )
    assert tag.byte_order is ByteOrder.LITTLE_ENDIAN_BYTE_SWAP


def test_a_tag_without_a_byte_order_follows_the_default():
    tag = ModbusTagHoldingRegister.create("holding-register:1:DINT")
    assert tag.byte_order is None
    assert effective_byte_order(tag, ByteOrder.LITTLE_ENDIAN) is ByteOrder.LITTLE_ENDIAN


def test_an_unknown_byte_order_in_the_address_is_refused():
    with pytest.raises(PlcFieldParseException):
        ModbusTagHoldingRegister.create("holding-register:1:DINT{byte-order: 'MIDDLE'}")


def test_the_quantity_and_the_byte_order_can_be_named_together():
    tag = ModbusTagHoldingRegister.create(
        "holding-register:1[0..3]:DINT{byte-order: 'LITTLE_ENDIAN'}"
    )
    assert tag.quantity == 4
    assert tag.byte_order is ByteOrder.LITTLE_ENDIAN


@pytest.mark.asyncio
async def test_coil_reads_apply_the_payload_swap():
    """
    The byte-swap exchange happens on the coil payload like on the register payload, so
    the same wire bytes yield the value the plain big-endian driver reads from the
    swapped ones.
    """
    device = _device_for(ByteOrder.BIG_ENDIAN_BYTE_SWAP)
    tag = ModbusTagCoil.create("coil:1[0..15]")
    transport = FakeModbusTransport(ModbusPDUReadCoilsResponse([0x01, 0x00]))
    response = await device.read(PlcReadRequest({"value": tag}), transport)
    swapped_read = [v.get_bool() for v in response.get_plc_value("value").get_list()]

    reference = _device_for(ByteOrder.BIG_ENDIAN)
    transport = FakeModbusTransport(ModbusPDUReadCoilsResponse([0x00, 0x01]))
    response = await reference.read(PlcReadRequest({"value": tag}), transport)
    plain_read = [v.get_bool() for v in response.get_plc_value("value").get_list()]

    assert swapped_read == plain_read


@pytest.mark.asyncio
async def test_coil_writes_apply_the_payload_swap():
    """
    The coil payload is register bytes too, so plc4go and plc4net swap it on writes. The
    coils pack least significant first (coil N into bit N - 1 of byte (N - 1) // 8, as in
    plc4j's fromPlcValueCoil plus its ArrayUtils.reverse); with a whole number of bytes of
    coils, the last coil lands in the last byte.
    """
    values = PlcList([PlcBOOL(True)] + [PlcBOOL(False)] * 14 + [PlcBOOL(True)])
    expected = {
        ByteOrder.BIG_ENDIAN: bytes([0x01, 0x80]),
        ByteOrder.BIG_ENDIAN_BYTE_SWAP: bytes([0x80, 0x01]),
    }
    for byte_order, wire in expected.items():
        device = _device_for(byte_order)
        tag = ModbusTagCoil.create("coil:1[0..15]")
        request = PlcWriteRequest({"value": tag})
        request.values = {"value": values}
        transport = FakeModbusTransport(
            ModbusPDUWriteMultipleCoilsResponse(tag.address, tag.quantity)
        )
        response = await device.write(request, transport)
        assert response.response_code == PlcResponseCode.OK

        adu = transport.request_adu
        assert adu[7] == 0x0F
        assert adu[13:] == wire, byte_order.name
