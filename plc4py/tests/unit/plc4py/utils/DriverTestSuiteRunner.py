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
Runner for the shared cross-language driver-testsuite wire fixtures in
``protocols/<proto>/src/test/resources/...`` — the same ``test:driver-testsuite``
files plc4j runs through its test-utils DriverTestsuite/MessageValidator and
plc4go through modbus_driver_test.go.

Each testcase is a sequence of steps: an ``api-request`` (TestReadRequest or
TestWriteRequest with named tags) is issued against a real driver device whose
transport is faked. The fake keeps the full ADU bytes the driver sends and
answers with the PDU the case's ``incoming-plc-message`` parses to (the same
hand-over ModbusProtocol performs on a real socket: parsed ADU -> .pdu). The
sent bytes must equal the fixture's ``outgoing-plc-message`` byte for byte,
which pins MBAP (transaction id, length, unit id) and the whole PDU. The
``api-response`` then has to match the values the device reported. No device
is needed, and the fixtures stay the single source of truth shared by all
languages.

The fixture model is turned into wire bytes by driving a WriteBufferByteBased
directly from the XML leaves (dataType/bitLength attributes). Modbus is
big-endian on the wire, and the fixture's uint16 leaves already carry the
payload layout of the effective byte order (the little-endian suite stores
e.g. 42 as 10752 = 0x2A00), so the buffer is always big-endian; the suite
root's ``byteOrder`` attribute is parser-argument context, not a wire order.
"""

import os
import re
import struct
import xml.etree.ElementTree as ET
from dataclasses import dataclass, field
from typing import Dict, List, Optional

from plc4py.api.messages.PlcRequest import PlcReadRequest, PlcWriteRequest
from plc4py.api.value.PlcValue import PlcResponseCode
from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusDevice import ModbusDevice
from plc4py.drivers.modbus.ModbusTag import (
    ModbusTagCoil,
    ModbusTagDiscreteInput,
    ModbusTagHoldingRegister,
    ModbusTagInputRegister,
)
from plc4py.protocols.modbus.readwrite.DriverType import DriverType
from plc4py.protocols.modbus.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.spi.generation.ReadBuffer import ReadBufferByteBased
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.spi.values.PlcValues import (
    PlcBOOL,
    PlcBYTE,
    PlcDINT,
    PlcDWORD,
    PlcINT,
    PlcLINT,
    PlcLREAL,
    PlcREAL,
    PlcSINT,
    PlcUDINT,
    PlcUINT,
    PlcULINT,
    PlcUSINT,
    PlcWORD,
)
from plc4py.utils.GenericTypes import ByteOrder


def _short(tag: str) -> str:
    """Element local name without the namespace part."""
    return tag.split("}")[-1]


def _model_element(message_element) -> ET.Element:
    """The single model child of a (outgoing|incoming)-plc-message step."""
    children = [c for c in message_element if _short(c.tag) != "parser-arguments"]
    if len(children) != 1:
        raise ValueError(
            "expected exactly one model element in a plc-message step, got "
            + ", ".join(_short(c.tag) for c in children)
        )
    return children[0]


def _parser_arguments(message_element) -> Dict[str, str]:
    args_element = message_element.find("parser-arguments")
    return {_short(c.tag): c.text.strip() for c in args_element}


def _write_leaf(buffer: WriteBufferByteBased, element: ET.Element) -> None:
    """Writes one fixture leaf (an element with a dataType attribute)."""
    data_type = element.get("dataType")
    text = (element.text or "").strip()
    bit_length = int(element.get("bitLength") or 0)
    if data_type == "bit":
        buffer.write_bit(text.lower() in ("true", "1"))
    elif data_type == "uint":
        value = int(text)
        if bit_length <= 8:
            buffer.write_unsigned_byte(value, bit_length)
        elif bit_length <= 16:
            buffer.write_unsigned_short(value, bit_length)
        elif bit_length <= 32:
            buffer.write_unsigned_int(value, bit_length)
        else:
            buffer.write_unsigned_long(value, bit_length)
    elif data_type == "int":
        value = int(text)
        if bit_length <= 8:
            buffer.write_signed_byte(value, bit_length)
        elif bit_length <= 16:
            buffer.write_short(value, bit_length)
        elif bit_length <= 32:
            buffer.write_int(value, bit_length)
        else:
            buffer.write_long(value, bit_length)
    elif data_type == "byte":
        hex_text = text[2:] if text.lower().startswith("0x") else text
        buffer.write_byte_array(list(bytes.fromhex(hex_text)))
    elif data_type == "float":
        buffer.write_float(float(text), bit_length)
    elif data_type == "double":
        buffer.write_double(float(text), bit_length)
    elif data_type == "string":
        buffer.write_str(text, bit_length)
    else:
        raise ValueError(f"unsupported fixture dataType {data_type!r}")


def fixture_to_bytes(model_element: ET.Element) -> bytes:
    """Serializes a fixture model element to its wire bytes."""
    total_bits = 0
    for element in model_element.iter():
        if element.get("dataType"):
            total_bits += int(element.get("bitLength") or 0)
    buffer = WriteBufferByteBased((total_bits + 7) // 8, ByteOrder.BIG_ENDIAN)
    for element in model_element.iter():
        if element.get("dataType"):
            _write_leaf(buffer, element)
    return bytes(buffer.get_bytes())


def _incoming_pdu(incoming_element: ET.Element):
    """Parses the incoming-plc-message the way ModbusProtocol parses a socket read."""
    args = _parser_arguments(incoming_element)
    raw = fixture_to_bytes(_model_element(incoming_element))
    read_buffer = ReadBufferByteBased(raw, ByteOrder.BIG_ENDIAN)
    adu = ModbusTcpADU.static_parse_context(
        read_buffer,
        DriverType[args["driverType"]],
        args["response"] == "true",
    )
    return adu.pdu


_TAG_CLASSES = {
    "coil": ModbusTagCoil,
    "discrete-input": ModbusTagDiscreteInput,
    "input-register": ModbusTagInputRegister,
    "holding-register": ModbusTagHoldingRegister,
}

_VALUE_CLASSES = {
    "BOOL": PlcBOOL,
    "SINT": PlcSINT,
    "USINT": PlcUSINT,
    "BYTE": PlcBYTE,
    "WORD": PlcWORD,
    "INT": PlcINT,
    "UINT": PlcUINT,
    "DINT": PlcDINT,
    "UDINT": PlcUDINT,
    "LINT": PlcLINT,
    "ULINT": PlcULINT,
    "DWORD": PlcDWORD,
    "REAL": PlcREAL,
    "LREAL": PlcLREAL,
}


def create_modbus_tag(address: str):
    """Creates the driver tag for a fixture address (dispatch by area prefix)."""
    prefix = address.split(":", 1)[0]
    return _TAG_CLASSES[prefix].create(address)


def make_plc_value(data_type_name: str, text: str):
    """Builds the PlcValue a fixture's typed value element (or tag value) describes.

    REAL texts are round-tripped through float32, as the driver decodes them, so the
    expected value compares equal to what the device reports (3.1415927 -> 3.14159274…).
    """
    value_class = _VALUE_CLASSES[data_type_name]
    text = text.strip()
    if data_type_name == "BOOL":
        return value_class(text.lower() in ("true", "1"))
    if data_type_name in ("REAL", "LREAL"):
        number = float(text)
        if data_type_name == "REAL":
            number = struct.unpack("f", struct.pack("f", number))[0]
        return value_class(number)
    if text.lower().startswith("0x"):
        return value_class(int(text, 16))
    return value_class(int(text))


class _FixtureTransport:
    """
    Keeps the ADU bytes the driver sends and answers with the case's incoming PDU,
    as plc4j's FakeModbusTcpServer keeps the written bytes to assert on them.
    """

    def __init__(self, response_pdu):
        self._response_pdu = response_pdu
        self.protocol = self
        self.sent_adu: Optional[bytes] = None

    def write_wait_for_response(self, data, transport, transaction_identifier, future):
        self.sent_adu = bytes(data)
        future.set_result(self._response_pdu)


@dataclass
class DriverTestCase:
    """One <testcase> of a driver-testsuite file, with its steps pre-parsed."""

    name: str
    parameters: Dict[str, str]
    api_request: ET.Element
    outgoing: ET.Element
    incoming: ET.Element
    api_response: ET.Element

    expected_sent: bytes = field(init=False)
    response_pdu: object = field(init=False)

    def __post_init__(self):
        self.expected_sent = fixture_to_bytes(_model_element(self.outgoing))
        self.response_pdu = _incoming_pdu(self.incoming)

    # -- fixture facts the tests use to mark known gaps ----------------------
    @property
    def _request_root(self) -> ET.Element:
        return list(self.api_request)[0]

    @property
    def _request_kind(self) -> str:
        return _short(self._request_root.tag)

    @property
    def tag_addresses(self) -> List[str]:
        return [tag.findtext("address") for tag in self._request_root.iter("tag")]

    @property
    def is_write(self) -> bool:
        return self._request_kind == "TestWriteRequest"

    @property
    def outgoing_function_flags(self) -> List[str]:
        return [
            el.text.strip()
            for el in _model_element(self.outgoing).iter()
            if _short(el.tag) == "functionFlag"
        ]

    @property
    def expects_single_register_write(self) -> bool:
        """True when the case pins an FC 0x06 write (one-register values)."""
        return self.is_write and self.outgoing_function_flags == ["6"]

    @property
    def is_multi_tag_read(self) -> bool:
        """True when the case reads several tags and pins one merged request."""
        return not self.is_write and len(self.tag_addresses) > 1

    @property
    def uses_range_syntax(self) -> bool:
        """True when an address uses the [start..end] element range."""
        return any(
            re.search(r"\[\d+\.\.\d+\]", address or "")
            for address in self.tag_addresses
        )

    @property
    def uses_little_endian_padded_value(self) -> bool:
        """
        True for 8-bit (or bit) values under a little-endian payload order, where the driver
        still pads them with the big-endian layout (G1b).
        """
        default = self.parameters.get("default-payload-byte-order", "BIG_ENDIAN")
        if default not in ("LITTLE_ENDIAN", "LITTLE_ENDIAN_BYTE_SWAP"):
            return False
        return any(
            (address or "").rsplit(":", 1)[1] in ("BOOL", "BYTE", "SINT", "USINT")
            for address in self.tag_addresses
        )

    # -- driving --------------------------------------------------------------
    def build_request(self):
        tags = {}
        values = {}
        for tag_element in self._request_root.iter("tag"):
            name = tag_element.findtext("name")
            address = tag_element.findtext("address")
            tags[name] = create_modbus_tag(address)
            value_element = tag_element.find("value")
            if value_element is not None and (value_element.text or "").strip():
                data_type_name = address.rsplit(":", 1)[1].strip()
                values[name] = make_plc_value(data_type_name, value_element.text)
        if not self.is_write:
            return PlcReadRequest(tags)
        request = PlcWriteRequest(tags)
        request.values = values
        return request

    def make_device(self) -> ModbusDevice:
        """A fresh device per case: the transaction counter starts at 1, as in the fixtures."""
        url = "modbus://127.0.0.1:502"
        if self.parameters:
            url += "?" + "&".join(f"{k}={v}" for k, v in self.parameters.items())
        return ModbusDevice(_configuration=ModbusConfiguration(url))

    async def run(self, device: ModbusDevice) -> None:
        request = self.build_request()
        transport = _FixtureTransport(self.response_pdu)
        if self.is_write:
            response = await device.write(request, transport)
        else:
            response = await device.read(request, transport)
        assert transport.sent_adu is not None, "the driver sent no request at all"
        assert transport.sent_adu == self.expected_sent, (
            f"wire mismatch in {self.name!r}\n"
            f"expected: {self.expected_sent.hex()}\n"
            f"actual:   {transport.sent_adu.hex()}"
        )
        self._check_response(response)

    def _check_response(self, response) -> None:
        root = list(self.api_response)[0]
        if _short(root.tag) == "PlcReadResponse":
            for name_element in root.find("values"):
                name = _short(name_element.tag)
                item = list(name_element)[0]
                expected_code = PlcResponseCode[item.findtext("code").strip()]
                actual = response.tags[name]
                assert actual.response_code == expected_code, (
                    f"{self.name!r}: {name} code {actual.response_code} "
                    f"!= expected {expected_code}"
                )
                value_element = item.find("value")
                if expected_code is PlcResponseCode.OK and value_element is not None:
                    value_node = list(value_element)[0]
                    # response value nodes are the PlcValue class names (PlcREAL, …)
                    value_type_name = _short(value_node.tag).removeprefix("Plc")
                    expected_value = make_plc_value(value_type_name, value_node.text)
                    actual_value = response.get_plc_value(name)
                    assert actual_value == expected_value, (
                        f"{self.name!r}: {name} = {actual_value!r}, "
                        f"expected {expected_value!r}"
                    )
        elif _short(root.tag) == "PlcWriteResponse":
            for name_element in root.find("responseCodes"):
                name = _short(name_element.tag)
                code_node = list(name_element)[0]
                code_name = (
                    code_node.get("stringRepresentation")
                    or (code_node.text or "").strip()
                )
                expected_code = PlcResponseCode[code_name]
                actual = response.tags[name]
                assert actual.response_code == expected_code, (
                    f"{self.name!r}: {name} code {actual.response_code} "
                    f"!= expected {expected_code}"
                )
        else:
            raise ValueError(f"unsupported api-response kind {root.tag!r}")


class DriverTestSuiteRunner:
    """Loads a test:driver-testsuite XML file into runnable testcases."""

    def __init__(self, path: str):
        self.path = path
        root = ET.parse(path).getroot()
        self.suite_name = (root.findtext("name") or os.path.basename(path)).strip()
        self.driver_name = root.findtext("driver-name").strip()
        self.test_case_tests: List[DriverTestCase] = [
            DriverTestCase(
                name=tc.findtext("name").strip(),
                parameters={
                    p.findtext("name").strip(): p.findtext("value").strip()
                    for p in root.iter("parameter")
                },
                api_request=tc.find("steps").find("api-request"),
                outgoing=tc.find("steps").find("outgoing-plc-message"),
                incoming=tc.find("steps").find("incoming-plc-message"),
                api_response=tc.find("steps").find("api-response"),
            )
            for tc in root.iter("testcase")
        ]
