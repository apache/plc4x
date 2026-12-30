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
The options of the Modbus driver: those of modbus.options, read by the code generated from it,
with the names, defaults and values plc4j and plc4go use.
"""

import asyncio
import logging

import pytest

from plc4py.api.messages.PlcRequest import PlcWriteRequest
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.drivers.modbus.ModbusConfiguration import (
    BYTE_ORDERS,
    ModbusConfiguration,
)
from plc4py.drivers.modbus.ModbusConnection import ModbusConnection
from plc4py.drivers.modbus.ModbusDevice import ModbusDevice
from plc4py.drivers.modbus.ModbusProtocol import ModbusProtocol
from plc4py.drivers.modbus.ModbusTag import ModbusTagCoil
from plc4py.protocols.modbus.ModbusOptions import ModbusByteOrder
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteSingleCoilResponse import (
    ModbusPDUWriteSingleCoilResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.protocols.modbus.readwrite.DriverType import DriverType
from plc4py.spi.generation.ReadBuffer import ReadBufferByteBased
from plc4py.spi.values.PlcValues import PlcBOOL, PlcList
from plc4py.utils.GenericTypes import ByteOrder


def test_the_defaults_are_those_of_plc4j_and_plc4go():
    config = ModbusConfiguration("modbus://127.0.0.1")

    assert config.transport == "tcp"
    assert config.port == 502
    assert config.options.request_timeout_ms == 5000
    assert config.unit_identifier == 1
    assert config.byte_order == ByteOrder.BIG_ENDIAN
    assert config.options.single_coil_write is False


def test_the_options_are_read_under_their_names():
    config = ModbusConfiguration(
        "modbus://127.0.0.1?request-timeout-ms=2000&default-unit-identifier=3"
        "&default-payload-byte-order=LITTLE_ENDIAN_BYTE_SWAP&single-coil-write=TRUE"
    )

    assert config.options.request_timeout_ms == 2000
    assert config.unit_identifier == 3
    assert config.byte_order == ByteOrder.LITTLE_ENDIAN_BYTE_SWAP
    assert config.options.single_coil_write is True


@pytest.mark.parametrize(
    "option, message",
    [
        ("default-unit-identifier=256", "from 0 to 255"),
        ("default-unit-identifier=-1", "from 0 to 255"),
        ("request-timeout-ms=0", "from 1 to 2147483647"),
        ("request-timeout-ms=1.5", "whole number"),
        ("single-coil-write=yes", "must be true or false"),
        ("default-payload-byte-order=little_endian", "must be one of"),
    ],
)
def test_a_value_the_option_does_not_accept_is_refused(option, message):
    with pytest.raises(ValueError, match=message):
        ModbusConfiguration(f"modbus://127.0.0.1?{option}")


def test_the_old_names_still_work_with_a_warning(caplog):
    with caplog.at_level(logging.WARNING):
        config = ModbusConfiguration(
            "modbus://127.0.0.1?unit_identifier=7&byte_order=LITTLE_ENDIAN"
        )

    assert config.unit_identifier == 7
    assert config.byte_order == ByteOrder.LITTLE_ENDIAN
    assert (
        "'unit_identifier' is deprecated, use 'default-unit-identifier'" in caplog.text
    )
    assert "'byte_order' is deprecated, use 'default-payload-byte-order'" in caplog.text
    # Read, so not reported as unknown as well.
    assert "not known" not in caplog.text


def test_an_old_name_is_parsed_like_the_new_one():
    with pytest.raises(
        ValueError, match="unit_identifier .now default-unit-identifier.*0 to 255"
    ):
        ModbusConfiguration("modbus://127.0.0.1?unit_identifier=300")


def test_the_new_name_wins_over_the_old_one(caplog):
    with caplog.at_level(logging.WARNING):
        config = ModbusConfiguration(
            "modbus://127.0.0.1?unit_identifier=7&default-unit-identifier=9"
        )

    assert config.unit_identifier == 9
    assert "'unit_identifier' is ignored" in caplog.text


def test_an_unknown_option_is_reported_and_ignored(caplog):
    with caplog.at_level(logging.WARNING):
        config = ModbusConfiguration("modbus://127.0.0.1?unit-id=3")

    assert config.unit_identifier == 1
    assert "'unit-id' is not known to the modbus-tcp driver" in caplog.text


def test_an_option_plc4py_does_not_read_yet_is_reported_with_the_reason(caplog):
    with caplog.at_level(logging.WARNING):
        ModbusConfiguration("modbus://127.0.0.1?ping-address=4x00001:BOOL")

    assert (
        "'ping-address' is ignored by the plc4py modbus-tcp driver: "
        "plc4py connections have no ping yet" in caplog.text
    )


def test_every_byte_order_of_the_option_is_mapped_and_nothing_else():
    assert set(BYTE_ORDERS) == set(ModbusByteOrder)
    assert {value.name for value in ModbusByteOrder} == {
        order.name for order in ByteOrder
    }
    for option_value, byte_order in BYTE_ORDERS.items():
        assert option_value.name == byte_order.name


def test_the_request_timeout_bounds_reads_and_writes():
    config = ModbusConfiguration("modbus://127.0.0.1?request-timeout-ms=250")
    connection = ModbusConnection(config, None)

    assert connection._read_timeout_s() == 0.25
    assert connection._write_timeout_s() == 0.25


class _RecordingProtocol:
    """Answers every request at once and keeps what was sent."""

    def __init__(self, answer=None):
        self.sent = []
        self.answer = answer

    def write_wait_for_response(self, data, transport, transaction_id, message_future):
        self.sent.append(bytes(data))
        message_future.set_result(self.answer)


class _Transport:
    def __init__(self, answer=None):
        self.protocol = _RecordingProtocol(answer)


async def _write(url, quantity, value, answer=None):
    device = ModbusDevice(ModbusConfiguration(url))
    tag = ModbusTagCoil(0, quantity, ModbusDataType.BOOL)
    request = PlcWriteRequest(tags={"coil": tag}, values={"coil": value})
    transport = _Transport(answer)
    response = await device.write(request, transport)
    return transport, response


async def _write_coils(url, quantity, value):
    transport, _ = await _write(url, quantity, value)
    adu = ModbusTcpADU.static_parse_builder(
        ReadBufferByteBased(
            bytearray(transport.protocol.sent[0]), ByteOrder.BIG_ENDIAN
        ),
        DriverType.MODBUS_TCP,
        False,
    ).build(False)
    return adu.pdu


@pytest.mark.asyncio
@pytest.mark.parametrize("value, wire", [(True, 0xFF00), (False, 0x0000)])
async def test_single_coil_write_sends_function_code_5_for_one_coil(value, wire):
    pdu = await _write_coils(
        "modbus://127.0.0.1?single-coil-write=true", 1, PlcBOOL(value)
    )

    assert pdu.function_flag == 0x05
    assert pdu.value == wire


@pytest.mark.asyncio
async def test_single_coil_write_still_sends_function_code_15_for_several_coils():
    pdu = await _write_coils(
        "modbus://127.0.0.1?single-coil-write=true",
        2,
        PlcList([PlcBOOL(True), PlcBOOL(False)]),
    )

    assert pdu.function_flag == 0x0F


@pytest.mark.asyncio
async def test_without_single_coil_write_one_coil_goes_out_with_function_code_15():
    pdu = await _write_coils("modbus://127.0.0.1", 1, PlcBOOL(True))

    assert pdu.function_flag == 0x0F


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "answer, code",
    [
        (ModbusPDUWriteSingleCoilResponse(0, 0xFF00), PlcResponseCode.OK),
        (ModbusPDUWriteSingleCoilResponse(1, 0xFF00), PlcResponseCode.REMOTE_ERROR),
        (ModbusPDUWriteSingleCoilResponse(0, 0x0000), PlcResponseCode.REMOTE_ERROR),
    ],
)
async def test_a_single_coil_write_is_ok_only_when_the_device_echoes_it(answer, code):
    _, response = await _write(
        "modbus://127.0.0.1?single-coil-write=true", 1, PlcBOOL(True), answer
    )

    assert response.tags["coil"].response_code == code


@pytest.mark.asyncio
async def test_a_late_answer_to_a_request_that_timed_out_is_dropped():
    loop = asyncio.get_running_loop()
    protocol = ModbusProtocol(loop.create_future())
    message_future = loop.create_future()
    protocol.messages[1] = message_future
    message_future.cancel()
    answer = bytes.fromhex("000100000004010101" + "00")

    protocol.data_received(answer)

    assert 1 not in protocol.messages


def test_a_repeated_option_is_reported_and_the_first_value_is_used(caplog):
    with caplog.at_level(logging.WARNING):
        config = ModbusConfiguration(
            "modbus-tcp://127.0.0.1?default-unit-identifier=3&default-unit-identifier=4"
        )

    assert config.unit_identifier == 3
    assert (
        "Option 'default-unit-identifier' must be unique; the first value is used"
        in caplog.text
    )


def test_options_after_a_bare_one_are_read_and_the_bare_one_reported(caplog):
    with caplog.at_level(logging.WARNING):
        config = ModbusConfiguration(
            "modbus-tcp://127.0.0.1?flag&default-unit-identifier=5&unit-identifier=7"
        )

    assert config.unit_identifier == 5
    assert "'flag' is not known to the modbus-tcp driver" in caplog.text
    assert "'unit-identifier' is not known to the modbus-tcp driver" in caplog.text


def test_a_bare_option_means_its_default():
    config = ModbusConfiguration("modbus-tcp://127.0.0.1?default-unit-identifier")
    assert config.unit_identifier == 1


def test_unknown_options_are_reported_also_when_a_value_is_refused(caplog):
    # plc4go defers ReportUnknown, so a refused value does not hide a misspelt option
    with caplog.at_level(logging.WARNING):
        with pytest.raises(ValueError):
            ModbusConfiguration(
                "modbus-tcp://127.0.0.1?unit-id=3&default-unit-identifier=999"
            )
    assert "'unit-id' is not known to the modbus-tcp driver" in caplog.text
