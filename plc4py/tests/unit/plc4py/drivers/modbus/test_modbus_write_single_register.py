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
Exactly one register of a holding-register value goes out as write single
register (0x06), with the register's bytes in the effective byte order as its
value — what plc4j's ModbusTcpConnection.getWriteRequestPdu does (bytes.length == 2)
and plc4go's writer does (len(data) == 2). Two registers or more stay on write
multiple (0x10). A single-register response that does not echo address and value
back is still OK: plc4j echo-checks only the single coil response, and the shared
fixtures (generated from Java) confirm it - an FC 0x06 request answered with an
FC 0x10 response is still OK. The frames are injected directly at the driver
boundary, as the byte-order tests do.
"""

import pytest

from plc4py.api.exceptions.exceptions import PlcRuntimeException
from plc4py.api.messages.PlcRequest import PlcWriteRequest
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusDevice import ModbusDevice
from plc4py.drivers.modbus.ModbusTag import ModbusTagHoldingRegister
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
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
    PlcSINT,
    PlcSTRING,
    PlcUINT,
    PlcUSINT,
    PlcWORD,
)
from plc4py.utils.GenericTypes import ByteOrder

# The register's wire bytes per layout (the value sits in the low part of the
# register's 16-bit number, as in the byte-order layouts); the 0x06 value is
# these bytes read as a big-endian uint16, since the payload is already in the
# effective layout.
WIRE = {
    ByteOrder.BIG_ENDIAN: {
        42: bytes([0x00, 0x2A]),
        -42: bytes([0x00, 0xD6]),
        True: bytes([0x00, 0x01]),
        0x0102: bytes([0x01, 0x02]),
    },
    ByteOrder.LITTLE_ENDIAN: {
        42: bytes([0x2A, 0x00]),
        -42: bytes([0xD6, 0x00]),
        True: bytes([0x01, 0x00]),
        0x0102: bytes([0x02, 0x01]),
    },
    ByteOrder.BIG_ENDIAN_BYTE_SWAP: {
        42: bytes([0x2A, 0x00]),
        -42: bytes([0xD6, 0x00]),
        True: bytes([0x01, 0x00]),
        0x0102: bytes([0x02, 0x01]),
    },
    ByteOrder.LITTLE_ENDIAN_BYTE_SWAP: {
        42: bytes([0x00, 0x2A]),
        -42: bytes([0x00, 0xD6]),
        True: bytes([0x00, 0x01]),
        0x0102: bytes([0x01, 0x02]),
    },
}

# Every one-register data type, with one value of it.
ONE_REGISTER_VALUES = (
    (ModbusDataType.USINT, PlcUSINT(42), 42),
    (ModbusDataType.BYTE, PlcBYTE(42), 42),
    (ModbusDataType.SINT, PlcSINT(-42), -42),
    (ModbusDataType.BOOL, PlcBOOL(True), True),
    (ModbusDataType.INT, PlcINT(0x0102), 0x0102),
    (ModbusDataType.UINT, PlcUINT(0x0102), 0x0102),
    (ModbusDataType.WORD, PlcWORD(0x0102), 0x0102),
)

# Two packed bits are one register's worth of payload, so the split to write single
# register (0x06) is on the serialized length, not the register count: the bits sit
# MSB-first in the register's 16-bit number, as plc4j's codec packs them.
TWO_BITS_WIRE = {
    ByteOrder.BIG_ENDIAN: bytes([0x80, 0x00]),
    ByteOrder.LITTLE_ENDIAN: bytes([0x80, 0x00]),
    ByteOrder.BIG_ENDIAN_BYTE_SWAP: bytes([0x00, 0x80]),
    ByteOrder.LITTLE_ENDIAN_BYTE_SWAP: bytes([0x00, 0x80]),
}


def _device_for(byte_order: ByteOrder) -> ModbusDevice:
    return ModbusDevice(
        _configuration=ModbusConfiguration(
            "modbus://127.0.0.1:502?default-payload-byte-order=" + byte_order.name
        )
    )


class FakeModbusTransport:
    """Answers with a canned PDU and keeps the request bytes the driver sent."""

    def __init__(self, response_pdu):
        self.response_pdu = response_pdu
        self.request_adu = None
        self.protocol = self

    def write_wait_for_response(self, data, transport, transaction_identifier, future):
        self.request_adu = bytes(data)
        future.set_result(self.response_pdu)


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(WIRE))
async def test_one_register_goes_out_as_write_single_register(byte_order):
    device = _device_for(byte_order)
    for data_type, value, key in ONE_REGISTER_VALUES:
        wire = WIRE[byte_order][key]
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
        assert adu[7] == 0x06, f"{data_type.name} in {byte_order.name}"
        assert adu[10:12] == wire, f"{data_type.name} in {byte_order.name}"


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(WIRE))
async def test_two_registers_stay_on_write_multiple(byte_order):
    device = _device_for(byte_order)
    tag = ModbusTagHoldingRegister.create("holding-register:1:DINT")
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcDINT(0x01020304)}
    transport = FakeModbusTransport(
        ModbusPDUWriteMultipleHoldingRegistersResponse(tag.address, 2)
    )
    response = await device.write(request, transport)
    assert response.response_code == PlcResponseCode.OK

    adu = transport.request_adu
    assert adu[7] == 0x10


@pytest.mark.asyncio
async def test_a_single_register_response_that_does_not_echo_is_still_ok():
    """
    plc4j echo-checks only the write single coil response; a write single register
    response that does not echo address and value is still OK, and so is an FC 0x10
    response to an FC 0x06 request, as the shared all-datatypes fixtures (generated
    from Java) show. plc4go reports both as a remote error; plc4py follows plc4j
    where the two diverge.
    """
    device = _device_for(ByteOrder.BIG_ENDIAN)
    tag = ModbusTagHoldingRegister.create("holding-register:1:USINT")
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcUSINT(42)}

    transport = FakeModbusTransport(
        ModbusPDUWriteSingleRegisterResponse(tag.address, 43)
    )
    response = await device.write(request, transport)
    assert response.tags["value"].response_code == PlcResponseCode.OK

    transport = FakeModbusTransport(
        ModbusPDUWriteMultipleHoldingRegistersResponse(tag.address, 1)
    )
    response = await device.write(request, transport)
    assert response.tags["value"].response_code == PlcResponseCode.OK


@pytest.mark.asyncio
@pytest.mark.parametrize("byte_order", list(TWO_BITS_WIRE))
async def test_two_packed_bits_go_out_as_one_write_single_register(byte_order):
    device = _device_for(byte_order)
    wire = TWO_BITS_WIRE[byte_order]
    tag = ModbusTagHoldingRegister.create("holding-register:1[0..1]:BOOL")
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcList([PlcBOOL(True), PlcBOOL(False)])}
    transport = FakeModbusTransport(
        ModbusPDUWriteSingleRegisterResponse(tag.address, int.from_bytes(wire, "big"))
    )
    response = await device.write(request, transport)
    assert response.response_code == PlcResponseCode.OK

    adu = transport.request_adu
    assert adu[7] == 0x06, byte_order.name
    assert adu[10:12] == wire, byte_order.name


@pytest.mark.asyncio
async def test_a_two_character_string_goes_out_as_write_single_register():
    """
    STRING(2) pads to a two-byte payload, so it goes out as 0x06 too; the tag's declared
    string length sizes it (plc4j's registerCountOf uses it, the old data_type_size/2
    arithmetic could not).
    """
    device = _device_for(ByteOrder.BIG_ENDIAN)
    tag = ModbusTagHoldingRegister(0, 1, ModbusDataType.STRING, None, 2)
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": PlcSTRING("hi")}
    transport = FakeModbusTransport(
        ModbusPDUWriteSingleRegisterResponse(tag.address, 0x6869)
    )
    response = await device.write(request, transport)
    assert response.response_code == PlcResponseCode.OK

    adu = transport.request_adu
    assert adu[7] == 0x06
    assert adu[10:12] == b"hi"


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("tag", "values"),
    [
        (
            ModbusTagHoldingRegister(0, 1, ModbusDataType.STRING, None, 3),
            PlcSTRING("abc"),
        ),
        (
            ModbusTagHoldingRegister.create("holding-register:1[0..2]:BYTE"),
            PlcList([PlcBYTE(1), PlcBYTE(2), PlcBYTE(3)]),
        ),
    ],
)
async def test_a_payload_that_does_not_fill_whole_registers_is_an_error(tag, values):
    """
    A payload whose length is not a whole number of registers cannot be sent as 0x06 (it
    is not two bytes) nor as 0x10 (the quantity says how many registers it occupies); as
    plc4j's getWriteRequestPdu does, the mismatch is an error rather than a truncation.
    """
    device = _device_for(ByteOrder.BIG_ENDIAN)
    request = PlcWriteRequest({"value": tag})
    request.values = {"value": values}
    transport = FakeModbusTransport(None)
    with pytest.raises(PlcRuntimeException):
        await device.write(request, transport)
