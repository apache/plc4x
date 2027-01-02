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
Modbus tag model: one tag per Modbus register area, mirroring plc4j's
org.apache.plc4x.java.modbus.base.tag classes and plc4go's Tag.go.

An address is the area, a wire address, an optional selection, an optional
data type and an optional config block - the whole string is full-matched:

    holding-register:1[0..3]:DINT{unit-id: 2, byte-order: 'BIG_ENDIAN'}
    4x00001:REAL
    coil:123[5..12]
    extended-register:100000:INT

The selection (plc4j's ArrayNotationParser) is one dimension - an index or an
inclusive range, with an optional declared lower bound: ``[4]`` selects one
element four past the address, ``[4..7]`` selects four elements, and
``;base`` says where the array was declared to start. Behind it all, the
curly braces may carry per-tag settings (plc4j's TagConfigParser) - the driver
knows ``unit-id`` and ``byte-order``.
"""

import re
from typing import List, Optional, Pattern, Tuple

from plc4py.api.exceptions.exceptions import PlcFieldParseException
from plc4py.api.messages.PlcField import PlcTag
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.spi.messages.PlcRequest import TagBuilder
from plc4py.utils.GenericTypes import ByteOrder

# One dimension of the array notation: an index or an inclusive range, with an
# optional declared lower bound (plc4j's ArrayNotationParser.DIMENSION).
_ARRAY_DIMENSION = r"\d+(?:\.\.\d+)?(?:;\d+)?"

# The optional selection between the address and the type, as one named group
# (plc4j's ArrayNotationParser.ARRAY_GROUP).
_ARRAY_GROUP = r"(?P<array>(?:\[" + _ARRAY_DIMENSION + r"\])+)"

# The address, the selection, and the type with its optional declared string
# length (plc4j's ModbusTag.ADDRESS_PATTERN / FIXED_DIGIT_MODBUS_PATTERN).
_ADDRESS_FRAGMENT = (
    r"(?P<address>\d{1,9})"
    + r"(?:"
    + _ARRAY_GROUP
    + r")?"
    + r"(:(?P<datatype>[a-zA-Z_]+)(\((?P<stringLength>\d{1,5})\))?)?"
)
_FIXED_DIGIT_ADDRESS_FRAGMENT = (
    r"(?P<address>\d{4,5})?"
    + r"(?:"
    + _ARRAY_GROUP
    + r")?"
    + r"(:(?P<datatype>[a-zA-Z_]+)(\((?P<stringLength>\d{1,5})\))?)?"
)

# The optional trailing config block, full-matched (plc4j's
# TagConfigParser.TAG_CONFIG_PATTERN).
_TAG_CONFIG_FRAGMENT = r"(\{(?P<config>.*?)\})?"

# The individual settings inside that block: JSON syntax with unquoted keys,
# as plc4j's TagConfigParser.KEY_VALUE_PATTERN - a number, a quoted string, or
# a boolean. A setting that matches neither is left alone, as plc4j leaves it
# in its map.
_TAG_CONFIG_KEY_VALUE: Pattern[str] = re.compile(
    r"(?P<parameter>[\w\-_]+):\s*(?P<value>-?\d+\.\d+|-?\d+|\"[^\"]*\"|'[^']*'|true|false),?"
)

# A string's length is part of its address, because nothing on the wire
# announces it; 1 is the value it has for every data type that is not a
# string (plc4j's ModbusTag).
_STRING_TYPES = (ModbusDataType.STRING, ModbusDataType.WSTRING)
_MAX_STRING_LENGTH = 65535

# The extended register area is addressed flat, but FC 0x14 and FC 0x15 address
# it as a set of files of 10000 registers each, so an address has to be mapped
# onto a file and an offset within it (plc4j ModbusTcpConnection
# FC_EXTENDED_REGISTERS_FILE_RECORD_LENGTH, plc4go fileRecordLength).
EXTENDED_FILE_RECORD_LENGTH = 10000
# The only reference type FC 0x14 and FC 0x15 define; every item carries it
# (plc4j passes a literal 6, plc4go extendedRegisterReferenceType).
EXTENDED_REGISTER_REFERENCE_TYPE = 6


def split_extended_register(
    address: int, length_words: int
) -> List[Tuple[int, int, int]]:
    """
    Maps a flat extended-register address and a register count onto the file
    layout FC 0x14 and FC 0x15 use: for the part of the request that stays in
    one file, the file it addresses, the offset of the first register within it
    and how many registers it covers.

    The first file starts at file number 1, and a request that would run past
    the end of a file continues at offset 0 of the next one (plc4j
    ModbusTcpConnection.getReadRequestPdu / getWriteRequestPdu). Unlike plc4j,
    which only ever emits a second group, this keeps splitting until the whole
    request is covered: a wide span can touch several files, and plc4j's single
    extra group would claim more registers than a file holds (plc4go
    splitExtendedRegister).
    """
    file_number = address // EXTENDED_FILE_RECORD_LENGTH + 1
    record_number = address % EXTENDED_FILE_RECORD_LENGTH
    groups: List[Tuple[int, int, int]] = []
    remaining = length_words
    while remaining > 0:
        in_this_file = min(EXTENDED_FILE_RECORD_LENGTH - record_number, remaining)
        groups.append((file_number, record_number, in_this_file))
        remaining -= in_this_file
        file_number += 1
        record_number = 0
    return groups


def _parse_tag_config(config: Optional[str]) -> dict:
    """
    Reads the per-tag settings out of the config block, as plc4j's
    TagConfigParser.parse does: an empty or absent block leaves everything at
    the connection's defaults, and a setting that is not a number, a quoted
    string, or a boolean is skipped rather than reported.
    """
    config_map = {}
    if config is None or config.strip() == "":
        return config_map
    for match in _TAG_CONFIG_KEY_VALUE.finditer(config):
        parameter = match.group("parameter")
        raw_value = match.group("value")
        if raw_value.startswith(("'", '"')) and raw_value.endswith(raw_value[0]):
            value = raw_value[1:-1]
        elif raw_value == "true":
            value = True
        elif raw_value == "false":
            value = False
        elif "." in raw_value:
            value = float(raw_value)
        else:
            value = int(raw_value)
        config_map[parameter] = value
    return config_map


class ModbusTag(PlcTag):
    PROTOCOL_ADDRESS_OFFSET: int = 1
    REGISTER_MAX_ADDRESS: int = 65535

    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.INT
    # How many addresses (coils) or registers (register areas) one tag may span
    # - what a single request can carry.
    _QUANTITY_MAX: int = 125
    _QUANTITY_MAX_UNITS: str = "registers"
    # The bit areas address one element per address, the register areas count
    # registers, and only the latter have to convert an element offset through
    # the type's width to a register offset.
    _IS_BIT_AREA: bool = False

    _ADDRESS_PATTERN: Pattern[str]
    _ADDRESS_SHORT_PATTERN: Pattern[str]
    _ADDRESS_SHORTER_PATTERN: Pattern[str]

    def __init__(
        self,
        address: int,
        quantity: int,
        data_type: ModbusDataType,
        byte_order: Optional[ByteOrder] = None,
        string_length: int = 1,
        unit_id: Optional[int] = None,
        explicit_range: bool = False,
    ):
        self.address: int = address
        self.quantity: int = quantity if quantity is not None else 1
        if self.quantity <= 0:
            raise PlcFieldParseException(
                "quantity must be greater than zero. Was " + str(self.quantity)
            )
        self.data_type: ModbusDataType = (
            data_type if data_type is not None else ModbusDataType.INT
        )
        # A string's length is required for STRING and WSTRING and refused for
        # everything else, as plc4j's constructor enforces it.
        if self.data_type in _STRING_TYPES:
            if string_length is None:
                raise PlcFieldParseException(
                    self.data_type.name()
                    + " requires the length of one string, for example '"
                    + self.data_type.name()
                    + "(20)'"
                )
            if string_length <= 0:
                raise PlcFieldParseException(
                    "string length must be greater than zero. Was " + str(string_length)
                )
            if string_length > _MAX_STRING_LENGTH:
                raise PlcFieldParseException(
                    "string length may not be larger than "
                    + str(_MAX_STRING_LENGTH)
                    + ". Was "
                    + str(string_length)
                )
        else:
            if string_length is not None and string_length != 1:
                raise PlcFieldParseException(
                    "A length in parentheses is only supported for STRING and "
                    "WSTRING, not for " + self.data_type.name()
                )
            string_length = 1
        self.string_length: int = string_length
        # The byte order named in the tag's config, or None when the tag follows
        # the connection's default-payload-byte-order.
        self.byte_order: Optional[ByteOrder] = byte_order
        # The unit identifier named in the tag's config, or None when the tag
        # follows the connection's default-unit-identifier.
        self.unit_id: Optional[int] = unit_id
        # Whether the address wrote the selection as a range - a one-element
        # range is still a range, and the count alone cannot say which was
        # written (plc4j's explicitRange).
        self.explicit_range: bool = explicit_range

    # -- address space and sizing -------------------------------------------

    @property
    def register_count(self) -> int:
        """
        How many addresses (coils) or registers this tag's value occupies on
        the wire - the quantity the read/write PDU carries.

        Mirrors plc4j's ModbusTag.getLengthWords() / registerCountOf(): every
        element takes its natural width - a string its declared length times
        its character size, anything else the data type's size - and the total
        is rounded up to whole registers, never to nothing, because a value
        narrower than a register still occupies a whole one and every request
        has to ask for something. (The bit areas address one element per
        address, so the count is the quantity itself.) The register codec
        still decides the payload bytes; the two differ for packed narrow
        types, which the wire count deliberately over-covers, as plc4j does.
        """
        return self.__class__.register_count_of(
            self.quantity, self.data_type, self.string_length
        )

    @classmethod
    def register_count_of(
        cls, quantity: int, data_type: ModbusDataType, string_length: Optional[int]
    ) -> int:
        if cls._IS_BIT_AREA:
            return quantity
        return (quantity * cls._bytes_per_element(data_type, string_length) + 1) // 2

    @staticmethod
    def _bytes_per_element(
        data_type: ModbusDataType, string_length: Optional[int]
    ) -> int:
        return (string_length or 1) * data_type.data_type_size

    @classmethod
    def _register_offset_of(
        cls,
        element_offset: int,
        data_type: ModbusDataType,
        string_length: Optional[int],
        address_string: str,
    ) -> int:
        """
        How far into the area a selection starts, in addresses.

        A bit area addresses individual bits, so one element is one address
        and nothing is scaled. A register area addresses registers, and the
        conversion goes through the total byte offset rather than rounding
        each element up on its own: the register codec packs elements narrower
        than a register, so rounding per element would place the start where
        nothing was written. An offset that does not land on a register
        boundary cannot be addressed by a Modbus read at all, and is rejected
        here rather than silently moved to the register before or after it
        (plc4j's registerOffsetOf).
        """
        if cls._IS_BIT_AREA or element_offset == 0:
            return element_offset
        byte_offset = element_offset * cls._bytes_per_element(data_type, string_length)
        if byte_offset % 2 != 0:
            raise PlcFieldParseException(
                "Selection starts "
                + str(byte_offset)
                + " bytes into the address, which is not a register boundary. A "
                "Modbus read starts at a register, so an odd byte offset cannot "
                "be addressed. Was " + address_string
            )
        return byte_offset // 2

    # -- parsing --------------------------------------------------------------

    @classmethod
    def matches(cls, address_string: str) -> bool:
        return (
            cls._ADDRESS_PATTERN.fullmatch(address_string) is not None
            or cls._ADDRESS_SHORT_PATTERN.fullmatch(address_string) is not None
            or cls._ADDRESS_SHORTER_PATTERN.fullmatch(address_string) is not None
        )

    @classmethod
    def _matcher(cls, address_string: str):
        # The patterns are full-matched, as plc4j's getMatcher does; the order
        # is the named form, the short numeric form, and the shorter one.
        for pattern in (
            cls._ADDRESS_PATTERN,
            cls._ADDRESS_SHORT_PATTERN,
            cls._ADDRESS_SHORTER_PATTERN,
        ):
            match = pattern.fullmatch(address_string)
            if match is not None:
                return match
        raise PlcFieldParseException(
            "Invalid address '"
            + address_string
            + "': expected {area}:{address}[selection]:{TYPE} - for example "
            + "holding-register:1[0..3]:INT"
        )

    @staticmethod
    def _selection_of(matcher, address_string: str) -> Tuple[int, int, bool]:
        """
        Resolves the address's array expression to the offset from the base
        address, the number of elements, and whether a range was written. An
        absent expression selects one element at the address itself.

        The third value is not derivable from the other two: ``[4]`` and
        ``[4..4]`` both select one element, and only the range is an array.
        """
        expression = matcher.group("array")
        if expression is None:
            return 0, 1, False
        # Modbus addresses one contiguous run, so a selection has a single
        # dimension; anything else is not a selection at all.
        content = expression[1:-1]
        if "," in content:
            raise PlcFieldParseException(
                "Invalid array expression '"
                + expression
                + "' in tag '"
                + address_string
                + "': a Modbus selection has a single dimension"
            )
        base = 0
        if ";" in content:
            content, base_string = content.split(";", 1)
            base = int(base_string)
        if ".." in content:
            lower_string, upper_string = content.split("..", 1)
            lower, upper = int(lower_string), int(upper_string)
            if lower > upper:
                raise PlcFieldParseException(
                    "Invalid array expression '"
                    + expression
                    + "' in tag '"
                    + address_string
                    + "': the range's upper bound is below its lower"
                )
            return lower - base, upper - lower + 1, True
        return int(content) - base, 1, False

    @classmethod
    def create(cls, address_string: str):
        matcher = cls._matcher(address_string)
        address_group = matcher.group("address")
        if address_group is None:
            raise PlcFieldParseException(
                "Invalid address '"
                + address_string
                + "': an address is required, for example "
                + "holding-register:1:INT"
            )
        address: int = int(address_group) - cls.PROTOCOL_ADDRESS_OFFSET
        if address > cls.REGISTER_MAX_ADDRESS:
            raise PlcFieldParseException(
                "Address must be less than or equal to "
                + str(cls.REGISTER_MAX_ADDRESS)
                + ". Was "
                + str(address + cls.PROTOCOL_ADDRESS_OFFSET)
            )

        data_type = (
            ModbusDataType[matcher.group("datatype")]
            if matcher.group("datatype") is not None
            else cls._DEFAULT_DATA_TYPE
        )
        string_length = (
            int(matcher.group("stringLength"))
            if matcher.group("stringLength") is not None
            else None
        )

        offset, quantity, explicit_range = cls._selection_of(matcher, address_string)
        # The offset counts elements; a register address counts registers.
        address += cls._register_offset_of(
            offset, data_type, string_length, address_string
        )
        # The wire carries registers, not elements: the limits below are about
        # how much a request can hold and where the address space ends, so
        # both have to be measured in addresses. The last requested address may
        # be the area's last one, as plc4j's and plc4go's range checks allow.
        registers = cls.register_count_of(quantity, data_type, string_length)
        if (address + registers - 1) > cls.REGISTER_MAX_ADDRESS:
            raise PlcFieldParseException(
                "Last requested address is out of range, should be between "
                + "1"
                + " and "
                + str(cls.REGISTER_MAX_ADDRESS)
                + ". Was "
                + str(address + cls.PROTOCOL_ADDRESS_OFFSET + (registers - 1))
            )
        if registers > cls._QUANTITY_MAX:
            raise PlcFieldParseException(
                "quantity may not be larger than "
                + str(cls._QUANTITY_MAX)
                + (" " + cls._QUANTITY_MAX_UNITS if cls._QUANTITY_MAX_UNITS else "")
                + ". Was "
                + str(registers)
            )

        config = _parse_tag_config(matcher.group("config"))
        unit_id = config.get("unit-id")
        if unit_id is not None and not isinstance(unit_id, int):
            raise PlcFieldParseException(
                "Couldn't parse unit-id '" + str(unit_id) + "' into an integer"
            )
        byte_order = None
        if "byte-order" in config:
            try:
                byte_order = ByteOrder[str(config["byte-order"])]
            except (KeyError, TypeError):
                raise PlcFieldParseException(
                    "Unknown byte-order '"
                    + str(config["byte-order"])
                    + "', one of BIG_ENDIAN, LITTLE_ENDIAN, BIG_ENDIAN_BYTE_SWAP, "
                    + "LITTLE_ENDIAN_BYTE_SWAP is expected"
                ) from None

        return cls(
            address,
            quantity,
            data_type,
            byte_order,
            string_length if string_length is not None else 1,
            unit_id,
            explicit_range,
        )


class ModbusTagCoil(ModbusTag):
    _ADDRESS_PATTERN: Pattern[str] = re.compile(
        "coil:" + _ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORT_PATTERN: Pattern[str] = re.compile(
        "0x" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[str] = re.compile(
        "0" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.BOOL
    _QUANTITY_MAX: int = 2000
    _QUANTITY_MAX_UNITS: str = ""
    _IS_BIT_AREA: bool = True


class ModbusTagDiscreteInput(ModbusTag):
    _ADDRESS_PATTERN: Pattern[str] = re.compile(
        "discrete-input:" + _ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORT_PATTERN: Pattern[str] = re.compile(
        "1x" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[str] = re.compile(
        "1" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _DEFAULT_DATA_TYPE: ModbusDataType = ModbusDataType.BOOL
    _QUANTITY_MAX: int = 2000
    _QUANTITY_MAX_UNITS: str = ""
    _IS_BIT_AREA: bool = True


class ModbusTagInputRegister(ModbusTag):
    _ADDRESS_PATTERN: Pattern[str] = re.compile(
        "input-register:" + _ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORT_PATTERN: Pattern[str] = re.compile(
        "3x" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[str] = re.compile(
        "3" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )


class ModbusTagHoldingRegister(ModbusTag):
    _ADDRESS_PATTERN: Pattern[str] = re.compile(
        "holding-register:" + _ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORT_PATTERN: Pattern[str] = re.compile(
        "4x" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[str] = re.compile(
        "4" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )


class ModbusTagExtendedRegister(ModbusTag):
    """
    The extended register area: the memory FC 0x14 (read file record) and
    FC 0x15 (write file record) address as a set of files.

    Unlike the other areas, its address is the flat, 0-based file-record
    address itself - 10000 registers per file, the first file numbered 1 - and
    it goes onto the wire unchanged (plc4j
    ModbusTagExtendedRegister.getLogicalAddress, plc4go logicalAddressOffset).
    """

    PROTOCOL_ADDRESS_OFFSET: int = 0
    # The file number must fit the request's 16-bit field (plc4j
    # ModbusTagExtendedRegister.REGISTER_MAXADDRESS). plc4go's whole tag model
    # is 16-bit and caps the area at 65535; plc4py follows plc4j here, as it
    # does for the register count.
    REGISTER_MAX_ADDRESS: int = 655359999
    _QUANTITY_MAX: int = 125

    _ADDRESS_PATTERN: Pattern[str] = re.compile(
        "extended-register:" + _ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORT_PATTERN: Pattern[str] = re.compile(
        "6x" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )
    _ADDRESS_SHORTER_PATTERN: Pattern[str] = re.compile(
        "6" + _FIXED_DIGIT_ADDRESS_FRAGMENT + _TAG_CONFIG_FRAGMENT
    )

    def __init__(
        self,
        address: int,
        quantity: int,
        data_type: ModbusDataType,
        byte_order: Optional[ByteOrder] = None,
        string_length: int = 1,
        unit_id: Optional[int] = None,
        explicit_range: bool = False,
    ):
        # The base class only checks the upper bound, but this area cannot
        # address its own start, which is 0 (plc4j's ModbusTag constructor
        # rejects a logical address of zero, and for this area the logical
        # address is the wire address; plc4go validates the same).
        if address < 1:
            raise PlcFieldParseException(
                "address must be greater than zero. Was " + str(address)
            )
        super().__init__(
            address,
            quantity,
            data_type,
            byte_order,
            string_length,
            unit_id,
            explicit_range,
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
        elif ModbusTagExtendedRegister.matches(address_string):
            return ModbusTagExtendedRegister.create(address_string)
        else:
            raise PlcFieldParseException(
                "Invalid address '"
                + address_string
                + "': expected {area}:{address}[selection]:{TYPE} - for example "
                + "holding-register:1[0..3]:INT"
            )
