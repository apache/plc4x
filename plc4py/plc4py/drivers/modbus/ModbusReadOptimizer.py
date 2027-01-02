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
Optimizer for Modbus read requests that merges tags of one area and unit-id into
larger block reads, mirroring plc4j's ModbusReadOptimizer: tags in close
proximity become a single request, and the response is split back apart to serve
each original tag.

A block read is addressed to exactly one unit, so tags carrying different
unit-ids never end up in the same request, and the unit-id of a group is passed
on to the merged tag (otherwise the request would fall back to the connection's
default unit-id).

The split reproduces, for every original tag, the exact payload bytes an
unoptimized read of that tag on its own would have been handed, and hands them
to the same decode the single-tag path uses - a merged read of a tag reports
what the same tag read alone reports, byte for byte.
"""

import logging
from dataclasses import dataclass
from typing import Dict, List, Optional

from plc4py.drivers.modbus.ModbusTag import (
    ModbusTag,
    ModbusTagCoil,
    ModbusTagDiscreteInput,
    ModbusTagExtendedRegister,
    ModbusTagHoldingRegister,
    ModbusTagInputRegister,
)
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType
from plc4py.utils.GenericTypes import ByteOrder

# The ceilings the merge runs within when the connection string names none, the
# defaults modbus.options declares for max-coils-per-request and
# max-registers-per-request.
DEFAULT_MAX_COILS_PER_REQUEST = 2000
DEFAULT_MAX_REGISTERS_PER_REQUEST = 125

# The ceiling that applies to a block of extended registers: the configured
# register limit, capped at what an FC 0x14 response can carry back - 123 is
# the widest block that fits, including the shape a block takes when it
# crosses a file boundary and goes out as two items (plc4j
# ModbusReadOptimizer.MAX_EXTENDED_REGISTERS_PER_REQUEST, plc4go
# maxExtendedRegisterQuantity).
MAX_EXTENDED_REGISTERS_PER_REQUEST = 123


def _pin_per_request(name: str, value: int, default: int, ceiling: int) -> int:
    """
    Pins one of the two per-request ceilings to something usable, as plc4go's
    clampPerRequest does: zero would mean no tag may ever be read, and a value
    beyond what one Modbus request can physically carry would only fail at the
    device, so both ends are pinned and the reason is logged.
    """
    if value == 0:
        logging.warning(
            "a per-request ceiling of zero for '%s' would read nothing, so the "
            "default %d is used",
            name,
            default,
        )
        return default
    if value > ceiling:
        logging.warning(
            "a per-request ceiling of %d for '%s' beyond what one modbus "
            "request can carry is clamped to %d",
            value,
            name,
            ceiling,
        )
        return ceiling
    return value


@dataclass
class OptimizedRead:
    """One optimized read: a merged tag covering several original tags."""

    merged_tag: ModbusTag
    original_tags: Dict[str, ModbusTag]


class ModbusReadOptimizer:
    def __init__(
        self,
        max_coils_per_request: int,
        max_registers_per_request: int,
        default_byte_order: ByteOrder,
    ):
        self.max_coils_per_request = _pin_per_request(
            "max-coils-per-request",
            max_coils_per_request,
            DEFAULT_MAX_COILS_PER_REQUEST,
            DEFAULT_MAX_COILS_PER_REQUEST,
        )
        self.max_registers_per_request = _pin_per_request(
            "max-registers-per-request",
            max_registers_per_request,
            DEFAULT_MAX_REGISTERS_PER_REQUEST,
            DEFAULT_MAX_REGISTERS_PER_REQUEST,
        )
        self.default_byte_order: ByteOrder = default_byte_order

    # -- merging --------------------------------------------------------------

    def optimize_reads(self, tags_by_name: Dict[str, ModbusTag]) -> List[OptimizedRead]:
        """
        Groups tags by area and unit-id and merges the ones in proximity into
        block reads, each within its area's per-request ceiling.
        """
        coils: Dict[Optional[int], Dict[str, ModbusTag]] = {}
        holding: Dict[Optional[int], Dict[str, ModbusTag]] = {}
        input_registers: Dict[Optional[int], Dict[str, ModbusTag]] = {}
        extended_registers: Dict[Optional[int], Dict[str, ModbusTag]] = {}
        discrete: Dict[Optional[int], Dict[str, ModbusTag]] = {}
        for name, tag in tags_by_name.items():
            if isinstance(tag, ModbusTagCoil):
                self._add(coils, name, tag)
            elif isinstance(tag, ModbusTagHoldingRegister):
                self._add(holding, name, tag)
            elif isinstance(tag, ModbusTagInputRegister):
                self._add(input_registers, name, tag)
            elif isinstance(tag, ModbusTagExtendedRegister):
                self._add(extended_registers, name, tag)
            elif isinstance(tag, ModbusTagDiscreteInput):
                self._add(discrete, name, tag)
            else:
                raise NotImplementedError(
                    "Modbus tag type not implemented " + str(tag.__class__)
                )

        result: List[OptimizedRead] = []
        for area, max_per_request in (
            (coils, self.max_coils_per_request),
            (holding, self.max_registers_per_request),
            (input_registers, self.max_registers_per_request),
            (
                extended_registers,
                min(self.max_registers_per_request, MAX_EXTENDED_REGISTERS_PER_REQUEST),
            ),
            (discrete, self.max_coils_per_request),
        ):
            for unit_id, group in self._ordered_units(area).items():
                tag_class = next(iter(group.values())).__class__
                span = (
                    (lambda tag: tag.quantity)
                    if tag_class in (ModbusTagCoil, ModbusTagDiscreteInput)
                    else (lambda tag: tag.register_count)
                )
                result.extend(
                    self._merge(group, unit_id, max_per_request, span, tag_class)
                )
        return result

    @staticmethod
    def _add(
        groups: Dict[Optional[int], Dict[str, ModbusTag]], name: str, tag: ModbusTag
    ) -> None:
        groups.setdefault(tag.unit_id, {})[name] = tag

    @staticmethod
    def _ordered_units(groups: Dict[Optional[int], Dict[str, ModbusTag]]):
        # The group without an explicit unit-id (read with the connection's
        # default) comes first, then the explicit ones in ascending order.
        return dict(
            sorted(groups.items(), key=lambda item: (item[0] is not None, item[0] or 0))
        )

    def _merge(
        self,
        tags_by_name: Dict[str, ModbusTag],
        unit_id: Optional[int],
        max_per_request: int,
        span,
        tag_class,
    ) -> List[OptimizedRead]:
        # Sorted by address; the sort is stable, so tags at one address keep
        # the request's order. The bit areas' span is one address per element,
        # and the register areas' the tag's own register count - in both the
        # quantity an unoptimized read of the tag puts into its request and
        # the width the split slices back out.
        sorted_tags = sorted(tags_by_name.items(), key=lambda item: item[1].address)

        result: List[OptimizedRead] = []
        first_address = -1
        last_address = -1
        current_group: Dict[str, ModbusTag] = {}

        for name, tag in sorted_tags:
            tag_end = tag.address + span(tag)
            if first_address == -1:
                first_address = tag.address
                last_address = tag_end
                current_group[name] = tag
                continue
            if tag_end > first_address + max_per_request:
                result.append(
                    self._merged_block(
                        current_group, first_address, last_address, unit_id, tag_class
                    )
                )
                current_group = {}
                first_address = tag.address
                last_address = tag_end
            else:
                last_address = max(last_address, tag_end)
            current_group[name] = tag

        if current_group:
            result.append(
                self._merged_block(
                    current_group, first_address, last_address, unit_id, tag_class
                )
            )
        return result

    @staticmethod
    def _merged_block(
        group: Dict[str, ModbusTag],
        first_address: int,
        last_address: int,
        unit_id: Optional[int],
        tag_class,
    ) -> OptimizedRead:
        # The merged tag's data type is never decoded - it only addresses the
        # block read - so it names the area's unit, as plc4j's merged tags do.
        data_type = (
            ModbusDataType.BYTE
            if tag_class in (ModbusTagCoil, ModbusTagDiscreteInput)
            else ModbusDataType.WORD
        )
        merged_tag = tag_class(
            first_address,
            last_address - first_address,
            data_type,
            unit_id=unit_id,
        )
        return OptimizedRead(merged_tag, group)

    # -- splitting --------------------------------------------------------------

    @staticmethod
    def tag_payload(
        tag: ModbusTag, merged_tag: ModbusTag, block_payload: bytes
    ) -> Optional[bytes]:
        """
        The payload bytes an unoptimized read of this tag on its own would have
        been handed, cut out of the block read's payload. None when the device
        answered with fewer elements than the block asked for.

        The register areas slice whole registers, not the tag's packed byte
        length: the two differ for any type whose payload is an odd number of
        bytes (a scalar CHAR, a STRING of odd declared length), and the byte
        swap the decode performs can only swap whole pairs. Slicing to the
        payload length would leave the last byte unswapped and decode a
        different value than the same tag read on its own, as plc4j's split
        explains. The bit areas re-align the tag's bits to a byte boundary, as
        a device answers a read of its coils starting at the requested one.
        """
        if isinstance(tag, (ModbusTagCoil, ModbusTagDiscreteInput)):
            offset = tag.address - merged_tag.address
            if offset + tag.quantity > 8 * len(block_payload):
                return None
            # A device answers a read of its coils starting at the requested
            # one, with the first answered coil at bit 0 of byte 0, so the tag's
            # payload is its bits re-aligned to a byte boundary, not the block's
            # bytes as they sit.
            out = bytearray((tag.quantity + 7) // 8)
            for i in range(tag.quantity):
                bit = (block_payload[(offset + i) // 8] >> ((offset + i) % 8)) & 1
                if bit:
                    out[i // 8] |= 1 << (i % 8)
            return bytes(out)
        offset = 2 * (tag.address - merged_tag.address)
        length = 2 * tag.register_count
        if offset + length > len(block_payload):
            return None
        return block_payload[offset : offset + length]
