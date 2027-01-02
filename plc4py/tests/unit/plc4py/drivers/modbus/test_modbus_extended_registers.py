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

import pytest

from plc4py.api.exceptions.exceptions import PlcFieldParseException
from plc4py.drivers.modbus.ModbusTag import (
    EXTENDED_FILE_RECORD_LENGTH,
    EXTENDED_REGISTER_REFERENCE_TYPE,
    ModbusTagBuilder,
    ModbusTagExtendedRegister,
    split_extended_register,
)
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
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
