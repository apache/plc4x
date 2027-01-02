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
The Modbus read optimizer against the merging and splitting rules of plc4j's
ModbusReadOptimizerTest: tags of one area and unit-id in proximity merge into
a single block read within the per-request ceiling, and the block's payload
splits back into the exact payload bytes an unoptimized read of each tag on its
own would have been handed.
"""

import logging
import warnings


from plc4py.drivers.modbus.ModbusReadOptimizer import (
    DEFAULT_MAX_COILS_PER_REQUEST,
    DEFAULT_MAX_REGISTERS_PER_REQUEST,
    ModbusReadOptimizer,
)
from plc4py.drivers.modbus.ModbusTag import (
    ModbusTagCoil,
    ModbusTagDiscreteInput,
    ModbusTagHoldingRegister,
    ModbusTagInputRegister,
)
from plc4py.utils.GenericTypes import ByteOrder


def _optimizer(max_coils=None, max_registers=None):
    return ModbusReadOptimizer(
        DEFAULT_MAX_COILS_PER_REQUEST if max_coils is None else max_coils,
        DEFAULT_MAX_REGISTERS_PER_REQUEST if max_registers is None else max_registers,
        ByteOrder.BIG_ENDIAN,
    )


def _blocks(tags, **kwargs):
    """The merged tags of the optimizer's blocks, in request order."""
    return [block.merged_tag for block in _optimizer(**kwargs).optimize_reads(tags)]


# -- merging the bit areas ------------------------------------------------------


def test_single_coil_is_one_block():
    tags = {"c": ModbusTagCoil.create("coil:1")}
    [merged] = _blocks(tags)
    assert isinstance(merged, ModbusTagCoil)
    assert (merged.address, merged.quantity) == (0, 1)


def test_adjacent_coils_merge_to_one_block():
    tags = {
        "a": ModbusTagCoil.create("coil:1"),
        "b": ModbusTagCoil.create("coil:2"),
    }
    [merged] = _blocks(tags)
    assert (merged.address, merged.quantity) == (0, 2)


def test_coils_with_a_gap_merge_to_one_block():
    tags = {
        "a": ModbusTagCoil.create("coil:1"),
        "b": ModbusTagCoil.create("coil:101"),
    }
    [merged] = _blocks(tags)
    assert (merged.address, merged.quantity) == (0, 101)


def test_coils_with_a_gap_too_large_for_one_request_do_not_merge():
    tags = {
        "a": ModbusTagCoil.create("coil:1"),
        "b": ModbusTagCoil.create("coil:2101"),
    }
    first, second = _blocks(tags)
    assert (first.address, first.quantity) == (0, 1)
    assert (second.address, second.quantity) == (2100, 1)


def test_coils_merge_within_the_coil_ceiling_only():
    tags = {
        "a": ModbusTagCoil.create("coil:1"),
        "b": ModbusTagCoil.create("coil:2"),
        "c": ModbusTagCoil.create("coil:6"),
    }
    # The ceiling bounds the block from its first address, so the third tag
    # starts a second block rather than extending the first over the ceiling.
    first, second = _blocks(tags, max_coils=3)
    assert (first.address, first.quantity) == (0, 2)
    assert (second.address, second.quantity) == (5, 1)


def test_discrete_inputs_merge_like_coils():
    tags = {
        "a": ModbusTagDiscreteInput.create("discrete-input:1"),
        "b": ModbusTagDiscreteInput.create("discrete-input:2"),
    }
    [merged] = _blocks(tags)
    assert isinstance(merged, ModbusTagDiscreteInput)
    assert (merged.address, merged.quantity) == (0, 2)


# -- merging the register areas ---------------------------------------------------


def test_single_holding_register_is_one_block():
    tags = {"t": ModbusTagHoldingRegister.create("holding-register:1:INT")}
    [merged] = _blocks(tags)
    assert isinstance(merged, ModbusTagHoldingRegister)
    assert (merged.address, merged.quantity) == (0, 1)


def test_adjacent_holding_registers_merge_to_one_block():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT"),
        "b": ModbusTagHoldingRegister.create("holding-register:2:INT"),
    }
    [merged] = _blocks(tags)
    assert (merged.address, merged.quantity) == (0, 2)


def test_registers_merge_across_the_wider_tag_span():
    # A REAL occupies two registers, so the tag at 1..2 and the one at 3
    # touch, and the block covers all three registers.
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:REAL"),
        "b": ModbusTagHoldingRegister.create("holding-register:3:INT"),
    }
    [merged] = _blocks(tags)
    assert (merged.address, merged.quantity) == (0, 3)


def test_input_registers_do_not_merge_with_holding_registers():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT"),
        "b": ModbusTagInputRegister.create("input-register:2:INT"),
    }
    holding, input_ = _blocks(tags)
    assert isinstance(holding, ModbusTagHoldingRegister)
    assert isinstance(input_, ModbusTagInputRegister)


def test_registers_merge_within_the_register_ceiling_only():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT"),
        "b": ModbusTagHoldingRegister.create("holding-register:127:INT"),
    }
    first, second = _blocks(tags, max_registers=5)
    assert (first.address, first.quantity) == (0, 1)
    assert (second.address, second.quantity) == (126, 1)


def test_tags_are_merged_in_address_order_not_request_order():
    tags = {
        "first_named": ModbusTagHoldingRegister.create("holding-register:3:INT"),
        "second_named": ModbusTagHoldingRegister.create("holding-register:1:INT"),
    }
    [merged] = _blocks(tags)
    assert (merged.address, merged.quantity) == (0, 3)


# -- the unit-id groups ---------------------------------------------------------


def test_registers_with_different_unit_ids_do_not_merge():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT{unit-id: 2}"),
        "b": ModbusTagHoldingRegister.create("holding-register:2:INT{unit-id: 3}"),
    }
    first, second = _blocks(tags)
    assert (first.unit_id, first.address, first.quantity) == (2, 0, 1)
    assert (second.unit_id, second.address, second.quantity) == (3, 1, 1)


def test_coils_with_different_unit_ids_do_not_merge():
    tags = {
        "a": ModbusTagCoil.create("coil:1{unit-id: 2}"),
        "b": ModbusTagCoil.create("coil:2{unit-id: 3}"),
    }
    first, second = _blocks(tags)
    assert (first.unit_id, first.address, first.quantity) == (2, 0, 1)
    assert (second.unit_id, second.address, second.quantity) == (3, 1, 1)


def test_registers_with_the_same_unit_id_merge_keeping_the_unit_id():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT{unit-id: 7}"),
        "b": ModbusTagHoldingRegister.create("holding-register:2:INT{unit-id: 7}"),
    }
    [merged] = _blocks(tags)
    assert (merged.unit_id, merged.address, merged.quantity) == (7, 0, 2)


def test_a_tag_without_a_unit_id_does_not_merge_with_a_tag_having_one():
    tags = {
        "a": ModbusTagHoldingRegister.create("holding-register:1:INT"),
        "b": ModbusTagHoldingRegister.create("holding-register:2:INT{unit-id: 2}"),
    }
    first, second = _blocks(tags)
    assert first.unit_id is None
    assert second.unit_id == 2


def test_the_group_without_a_unit_id_comes_first():
    tags = {
        "explicit": ModbusTagHoldingRegister.create(
            "holding-register:1:INT{unit-id: 2}"
        ),
        "default": ModbusTagHoldingRegister.create("holding-register:2:INT"),
    }
    first, second = _blocks(tags)
    assert first.unit_id is None
    assert second.unit_id == 2


# -- the per-request ceilings ----------------------------------------------------


def test_a_zero_ceiling_uses_the_default_with_a_warning(caplog):
    with caplog.at_level(logging.WARNING):
        optimizer = _optimizer(max_coils=0, max_registers=0)
    assert optimizer.max_coils_per_request == DEFAULT_MAX_COILS_PER_REQUEST
    assert optimizer.max_registers_per_request == DEFAULT_MAX_REGISTERS_PER_REQUEST
    assert len(caplog.records) == 2


def test_a_ceiling_beyond_one_requests_capacity_is_clamped_with_a_warning(caplog):
    with caplog.at_level(logging.WARNING):
        optimizer = _optimizer(max_coils=2001, max_registers=126)
    assert optimizer.max_coils_per_request == DEFAULT_MAX_COILS_PER_REQUEST
    assert optimizer.max_registers_per_request == DEFAULT_MAX_REGISTERS_PER_REQUEST
    assert len(caplog.records) == 2


def test_a_usable_ceiling_passes_through_without_a_warning():
    with warnings.catch_warnings():
        warnings.simplefilter("error", UserWarning)
        optimizer = _optimizer(max_coils=64, max_registers=20)
    assert optimizer.max_coils_per_request == 64
    assert optimizer.max_registers_per_request == 20


# -- splitting the block response ---------------------------------------------------


def _merged_block(tags):
    [block] = _optimizer().optimize_reads(tags)
    return block


def test_tag_payload_slices_whole_registers_from_the_block():
    block = _merged_block(
        {
            "a": ModbusTagHoldingRegister.create("holding-register:1:REAL"),
            "b": ModbusTagHoldingRegister.create("holding-register:3:REAL"),
        }
    )
    payload = bytes(range(8))
    tag_a = block.original_tags["a"]
    tag_b = block.original_tags["b"]
    assert (
        ModbusReadOptimizer.tag_payload(tag_a, block.merged_tag, payload)
        == payload[0:4]
    )
    assert (
        ModbusReadOptimizer.tag_payload(tag_b, block.merged_tag, payload)
        == payload[4:8]
    )


def test_tag_payload_slices_whole_registers_for_an_odd_length_type():
    # A CHAR is one byte but occupies a whole register, and the split hands the
    # tag both of the register's bytes so the byte swap can swap the pair.
    block = _merged_block(
        {
            "a": ModbusTagHoldingRegister.create("holding-register:1:CHAR"),
            "b": ModbusTagHoldingRegister.create("holding-register:2:CHAR"),
        }
    )
    payload = bytes(range(4))
    tag_a = block.original_tags["a"]
    assert (
        ModbusReadOptimizer.tag_payload(tag_a, block.merged_tag, payload)
        == payload[0:2]
    )


def test_tag_payload_realigns_coils_to_a_byte_boundary():
    block = _merged_block(
        {
            "a": ModbusTagCoil.create("coil:4"),
            "b": ModbusTagCoil.create("coil:1"),
        }
    )
    # The block covers coils 0..3; only coil 3 is set, at bit 3 of byte 0.
    payload = bytes([0x08])
    tag_a = block.original_tags["a"]
    tag_b = block.original_tags["b"]
    # The unoptimized read of the tag starts at its own coil, which is bit 3 of
    # the block, not bit 3 of the tag's payload: the tag's payload has it at
    # bit 0.
    assert ModbusReadOptimizer.tag_payload(tag_a, block.merged_tag, payload) == bytes(
        [0x01]
    )
    assert ModbusReadOptimizer.tag_payload(tag_b, block.merged_tag, payload) == bytes(
        [0x00]
    )


def test_tag_payload_of_a_discrete_input_covers_the_whole_tag():
    block = _merged_block(
        {
            "a": ModbusTagDiscreteInput.create("discrete-input:1[0..11]"),
        }
    )
    payload = bytes([0xA5, 0x5A, 0xFF])
    tag = block.original_tags["a"]
    # The tag's own payload is its 12 bits re-aligned to a byte boundary, so the
    # second byte holds the tag's last four bits, not the block's byte.
    assert ModbusReadOptimizer.tag_payload(tag, block.merged_tag, payload) == bytes(
        [0xA5, 0x0A]
    )


def test_tag_payload_is_none_when_the_block_answered_short():
    block = _merged_block(
        {
            "a": ModbusTagHoldingRegister.create("holding-register:1:REAL"),
            "b": ModbusTagHoldingRegister.create("holding-register:3:REAL"),
        }
    )
    payload = bytes(range(6))
    tag_b = block.original_tags["b"]
    assert ModbusReadOptimizer.tag_payload(tag_b, block.merged_tag, payload) is None

    block = _merged_block({"a": ModbusTagCoil.create("coil:1")})
    payload = b""
    tag_a = block.original_tags["a"]
    assert ModbusReadOptimizer.tag_payload(tag_a, block.merged_tag, payload) is None
