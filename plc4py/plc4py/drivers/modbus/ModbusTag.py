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
import re
from typing import AnyStr, Optional, Pattern

from plc4py.api.exceptions.exceptions import PlcFieldParseException
from plc4py.api.messages.PlcField import PlcTag
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.spi.messages.PlcRequest import TagBuilder
from plc4py.utils.GenericTypes import ByteOrder

# Data types whose element carries a declared length in the address (STRING(n), WSTRING(n)).
# The length of one string, or 1 for every other type, keeps the size arithmetic unchanged
# (plc4j ModbusTag: "A string's length is part of its address, because nothing on the wire
# announces it").
_STRING_TYPES = (ModbusDataType.STRING, ModbusDataType.WSTRING)


class ModbusTag(PlcTag):
    _ADDRESS_PATTERN: str = (
        r"(?P<address>\d+)(:(?P<datatype>[a-zA-Z_]+))?(\[(?P<quantity>\d+)\])?"
        r"(\{\s*byte-order:\s*['\"](?P<byte_order>[A-Z_]+)['\"]\s*\})?"
    )
    _FIXED_DIGIT_MODBUS_PATTERN: str = (
        r"(?P<address>\d{4,5})?(:(?P<datatype>[a-zA-Z_]+))?(\[(?P<quantity>\d+)\])?"
        r"(\{\s*byte-order:\s*['\"](?P<byte_order>[A-Z_]+)['\"]\s*\})?"
    )
    _PROTOCOL_ADDRESS_OFFSET: int = 1
    _REGISTER_MAX_ADDRESS: int = 65535

    _ADDRESS_SHORTER_PATTERN: Pattern[AnyStr] = re.compile(_FIXED_DIGIT_MODBUS_PATTERN)
    _ADDRESS_SHORT_PATTERN: Pattern[AnyStr] = re.compile(_FIXED_DIGIT_MODBUS_PATTERN)
    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.INT

    _QUANTITY_MAX: int = 120

    def __init__(
        self,
        address: int,
        quantity: int,
        data_type: ModbusDataType,
        byte_order: Optional[ByteOrder] = None,
        string_length: int = 1,
    ):
        self.address: int = address
        self.quantity: int = quantity
        self.data_type: ModbusDataType = data_type
        # The declared length of one string, 1 for every data type that is not a string.
        self.string_length: int = string_length
        # The byte order named in the tag's address, or None when the tag follows the
        # connection's default-payload-byte-order.
        self.byte_order: Optional[ByteOrder] = byte_order

    @property
    def register_count(self) -> int:
        """
        How many register-area addresses (registers, or coils) this tag's value occupies on
        the wire - the quantity the read/write PDU carries.

        Mirrors plc4j's ModbusTag.getLengthWords() / registerCountOf() and plc4go's
        lengthWords(): every element takes its natural width - a string its declared length
        times its character size, anything else the data type's size - and the total is
        rounded up to whole registers, never to nothing, because a value narrower than a
        register still occupies a whole one and every request has to ask for something.
        (The coil areas address one coil per element, so the count is the quantity itself.)
        The register codec still decides the payload bytes; the two differ for packed
        narrow types, which the wire count deliberately over-covers, as plc4j does.
        """
        if isinstance(self, (ModbusTagCoil, ModbusTagDiscreteInput)):
            return self.quantity
        bytes_per_element = self.data_type.data_type_size
        if self.data_type in _STRING_TYPES:
            bytes_per_element = self.string_length * bytes_per_element
        return max(1, (self.quantity * bytes_per_element + 1) // 2)

    @classmethod
    def matches(cls, address_string: str):
        return (
            cls._ADDRESS_PATTERN.match(address_string) is not None
            or cls._ADDRESS_SHORTER_PATTERN.match(address_string) is not None
            or cls._ADDRESS_SHORT_PATTERN.match(address_string) is not None
        )

    @classmethod
    def _matcher(cls, address_string):
        match = cls._ADDRESS_PATTERN.match(address_string)
        if match is not None:
            return match
        match = cls._ADDRESS_SHORT_PATTERN.match(address_string)
        if match is not None:
            return match
        match = cls._ADDRESS_SHORTER_PATTERN.match(address_string)
        if match is not None:
            return match

    @classmethod
    def create(cls, address_string):
        matcher = cls._matcher(address_string)
        address: int = (
            int(matcher.group("address")) - ModbusTag._PROTOCOL_ADDRESS_OFFSET
        )
        if address > cls._REGISTER_MAX_ADDRESS:
            raise PlcFieldParseException(
                "Address must be less than or equal to "
                + str(cls._REGISTER_MAX_ADDRESS)
                + ". Was "
                + str(address + cls._PROTOCOL_ADDRESS_OFFSET)
            )

        quantity: int = (
            int(matcher.group("quantity"))
            if "quantity" in matcher.groupdict()
            and matcher.group("quantity") is not None
            else 1
        )
        if (address + quantity) > cls._REGISTER_MAX_ADDRESS:
            raise PlcFieldParseException(
                "Last requested address is out of range, should be between "
                + str(cls._PROTOCOL_ADDRESS_OFFSET)
                + " and "
                + str(cls._REGISTER_MAX_ADDRESS)
                + ". Was "
                + str(address + cls._PROTOCOL_ADDRESS_OFFSET + (quantity - 1))
            )

        if quantity > cls._QUANTITY_MAX:
            raise PlcFieldParseException(
                "quantity may not be larger than 2000. Was " + str(quantity)
            )

        data_type = (
            ModbusDataType[matcher.group("datatype")]
            if "datatype" in matcher.groupdict()
            and matcher.group("datatype") is not None
            else cls._DEFAULT_DATA_TYPE
        )

        byte_order = None
        if matcher.group("byte_order") is not None:
            try:
                byte_order = ByteOrder[matcher.group("byte_order")]
            except KeyError:
                raise PlcFieldParseException(
                    "Unknown byte-order '"
                    + matcher.group("byte_order")
                    + "', one of BIG_ENDIAN, LITTLE_ENDIAN, BIG_ENDIAN_BYTE_SWAP, "
                    + "LITTLE_ENDIAN_BYTE_SWAP is expected"
                ) from None

        return cls(address, quantity, data_type, byte_order)



class ModbusTagCoil(ModbusTag):
    _ADDRESS_PREFIX: str = "0x"
    _ADDRESS_PATTERN: Pattern[AnyStr] = re.compile("coil:" + ModbusTag._ADDRESS_PATTERN)
    _ADDRESS_SHORTER_PATTERN: Pattern[AnyStr] = re.compile(
        "0" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _ADDRESS_SHORT_PATTERN: Pattern[AnyStr] = re.compile(
        "0x" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.BOOL
    _QUANTITY_MAX: int = 2000


class ModbusTagDiscreteInput(ModbusTag):
    _ADDRESS_PREFIX: str = "1x"
    _ADDRESS_PATTERN: Pattern[AnyStr] = re.compile(
        "discrete-input:" + ModbusTag._ADDRESS_PATTERN
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[AnyStr] = re.compile(
        "1" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _ADDRESS_SHORT_PATTERN: Pattern[AnyStr] = re.compile(
        "1x" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.BOOL
    _QUANTITY_MAX: int = 2000


class ModbusTagInputRegister(ModbusTag):
    _ADDRESS_PREFIX: str = "3x"
    _ADDRESS_PATTERN: Pattern[AnyStr] = re.compile(
        "input-register:" + ModbusTag._ADDRESS_PATTERN
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[AnyStr] = re.compile(
        "3" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _ADDRESS_SHORT_PATTERN: Pattern[AnyStr] = re.compile(
        "3x" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )


class ModbusTagHoldingRegister(ModbusTag):
    _ADDRESS_PREFIX: str = "4x"
    _ADDRESS_PATTERN: Pattern[AnyStr] = re.compile(
        "holding-register:" + ModbusTag._ADDRESS_PATTERN
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[AnyStr] = re.compile(
        "4" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )
    _ADDRESS_SHORT_PATTERN: Pattern[AnyStr] = re.compile(
        "4x" + ModbusTag._FIXED_DIGIT_MODBUS_PATTERN
    )


class ModbusTagBuilder(TagBuilder):
    @staticmethod
    def create(address_string: str) -> ModbusTag:
        if ModbusTagCoil.matches(address_string):
            return ModbusTagCoil.create(address_string)
        elif ModbusTagDiscreteInput.matches(address_string):
            return ModbusTagDiscreteInput.create(address_string)
        elif ModbusTagInputRegister.matches(address_string):
            return ModbusTagInputRegister.create(address_string)
        elif ModbusTagHoldingRegister.matches(address_string):
            return ModbusTagHoldingRegister.create(address_string)
        else:
            raise PlcFieldParseException("Unable to parse address: " + address_string)
