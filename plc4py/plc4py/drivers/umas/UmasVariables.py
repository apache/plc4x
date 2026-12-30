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
from dataclasses import dataclass, field
from typing import Dict, List, Optional, Pattern, Set, Union

from plc4py.api.value.PlcValue import PlcValue
from plc4py.api.exceptions.exceptions import (
    PlcDataTypeNotFoundException,
    PlcFieldParseException,
    PlcRuntimeException,
)
from plc4py.protocols.umas.readwrite.UmasDataType import UmasDataType
from plc4py.protocols.umas.readwrite.UmasDatatypeReference import (
    UmasDatatypeReference,
)
from plc4py.protocols.umas.readwrite.UmasUDTDefinition import UmasUDTDefinition
from plc4py.protocols.umas.readwrite.UmasUnlocatedVariableReference import (
    UmasUnlocatedVariableReference,
)
from plc4py.protocols.umas.readwrite.VariableReadRequestReference import (
    VariableReadRequestReference,
)
from plc4py.protocols.umas.readwrite.VariableWriteRequestReference import (
    VariableWriteRequestReference,
)
from plc4py.protocols.umas.readwrite.DataItem import DataItem
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.spi.values.PlcValues import PlcList
from plc4py.utils.GenericTypes import ByteOrder

# The most one write request carries for one variable: a write reference gives the number of
# array elements in 16 bits, and plc4go refuses a payload beyond that too. The device's frame
# size, once known, bounds it further.
MAX_WRITE_PAYLOAD_BYTES = 0xFFFF


@dataclass
class UmasVariable:
    variable_name: str
    data_type: int
    block_no: int
    base_offset: int
    offset: int

    def get_read_variable_reference(self, address: str) -> VariableReadRequestReference:
        raise NotImplementedError(
            f"UmasVariable subclass not implemented for variable {self.variable_name}"
        )

    def get_write_variable_reference(
        self,
        address: str,
        value: PlcValue,
        max_payload_bytes: int = MAX_WRITE_PAYLOAD_BYTES,
    ) -> VariableWriteRequestReference:
        raise NotImplementedError(
            f"UmasVariable subclass not implemented for variable {self.variable_name}"
        )

    def get_byte_length(self) -> int:
        raise NotImplementedError(
            f"UmasVariable subclass not implemented for variable {self.variable_name}"
        )


@dataclass
class UmasElementryVariable(UmasVariable):
    def get_read_variable_reference(self, address: str) -> VariableReadRequestReference:
        base_offset = self.base_offset + (self.offset // 0x100)
        offset = self.offset % 0x100
        if self.data_type == UmasDataType.STRING.value:
            return VariableReadRequestReference(
                is_array=1,
                data_size_index=UmasDataType(self.data_type).request_size,
                block=self.block_no,
                base_offset=base_offset,
                offset=offset,
                array_length=16,
            )
        else:
            return VariableReadRequestReference(
                is_array=0,
                data_size_index=UmasDataType(self.data_type).request_size,
                block=self.block_no,
                base_offset=base_offset,
                offset=offset,
                array_length=None,
            )

    def get_write_variable_reference(
        self,
        address: str,
        value: PlcValue,
        max_payload_bytes: int = MAX_WRITE_PAYLOAD_BYTES,
    ) -> VariableWriteRequestReference:
        write_buffer = WriteBufferByteBased(
            UmasDataType(self.data_type).data_type_size, ByteOrder.LITTLE_ENDIAN
        )
        DataItem.static_serialize(
            write_buffer,
            value,
            UmasDataType(self.data_type),
            1,
            ByteOrder.LITTLE_ENDIAN,
        )
        if self.data_type == UmasDataType.STRING.value:
            return VariableWriteRequestReference(
                is_array=1,
                data_size_index=1,
                block=self.block_no,
                base_offset=self.offset,
                offset=self.base_offset,
                array_length=len(value.value),
                record_data=bytearray(write_buffer.bb),
            )
        else:
            return VariableWriteRequestReference(
                is_array=0,
                data_size_index=UmasDataType(self.data_type).request_size,
                block=self.block_no,
                base_offset=self.offset,
                offset=self.base_offset,
                array_length=None,
                record_data=bytearray(write_buffer.bb),
            )

    def get_byte_length(self) -> int:
        return 7


@dataclass
class UmasCustomVariable(UmasVariable):
    children: Dict[str, UmasVariable]

    def get_read_variable_reference(self, address: str) -> VariableReadRequestReference:
        split_tag_address: List[str] = address.split(".")
        child_index = None
        if len(split_tag_address) > 1:
            child_index = split_tag_address[1]
            return self.children[child_index].get_read_variable_reference(
                ".".join(split_tag_address[1:])
            )
        else:
            raise NotImplementedError("Unable to read structures of UDT's")

    def get_write_variable_reference(
        self,
        address: str,
        value: PlcValue,
        max_payload_bytes: int = MAX_WRITE_PAYLOAD_BYTES,
    ) -> VariableWriteRequestReference:
        split_tag_address: List[str] = address.split(".")
        child_index = None
        if len(split_tag_address) > 1:
            child_index = split_tag_address[1]
            return self.children[child_index].get_write_variable_reference(
                ".".join(split_tag_address[1:]), value, max_payload_bytes
            )
        else:
            raise NotImplementedError("Unable to write structures of UDT's")

    def get_byte_length(self) -> int:
        byte_count = 0
        for key, child in self.children.items():
            byte_count += child.get_byte_length()
        return byte_count


@dataclass
class UmasArrayVariable(UmasVariable):
    start_index: int
    end_index: int

    def _element_index(self, address: str) -> Optional[int]:
        """The element an address names after the array's name ("A.3"), in the array's
        own bounds; None for an address naming the whole array ("A")."""
        split_tag_address: List[str] = address.split(".")
        if len(split_tag_address) < 2:
            return None
        try:
            index = int(split_tag_address[1])
        except ValueError:
            raise PlcFieldParseException(
                f"{split_tag_address[1]!r} is not an element index of array "
                f"{self.variable_name}"
            ) from None
        if not self.start_index <= index <= self.end_index:
            raise PlcFieldParseException(
                f"Element {index} is outside the bounds "
                f"[{self.start_index}..{self.end_index}] of array {self.variable_name}"
            )
        return index

    def get_read_variable_reference(self, address: str) -> VariableReadRequestReference:
        address_index = self._element_index(address)
        data_type_enum = UmasDataType(self.data_type)
        # A read reference has 8 bits of offset, the rest goes into the base offset as
        # for an elementary variable.
        if address_index is not None:
            byte_offset = (
                self.offset
                + (address_index - self.start_index) * data_type_enum.data_type_size
            )
        else:
            byte_offset = self.offset
        base_offset = self.base_offset + (byte_offset // 0x100)
        offset = byte_offset % 0x100
        if address_index is not None:
            return VariableReadRequestReference(
                is_array=0,
                data_size_index=data_type_enum.request_size,
                block=self.block_no,
                base_offset=base_offset,
                offset=offset,
                array_length=None,
            )
        else:
            return VariableReadRequestReference(
                is_array=1,
                data_size_index=data_type_enum.request_size,
                block=self.block_no,
                base_offset=base_offset,
                offset=offset,
                array_length=self.end_index - self.start_index + 1,
            )

    def get_write_variable_reference(
        self,
        address: str,
        value: PlcValue,
        max_payload_bytes: int = MAX_WRITE_PAYLOAD_BYTES,
    ) -> VariableWriteRequestReference:
        address_index = self._element_index(address)
        data_type_enum = UmasDataType(self.data_type)

        if address_index is not None:
            write_buffer = WriteBufferByteBased(
                data_type_enum.data_type_size, ByteOrder.LITTLE_ENDIAN
            )
            DataItem.static_serialize(
                write_buffer,
                value,
                data_type_enum,
                1,
                ByteOrder.LITTLE_ENDIAN,
            )
            return VariableWriteRequestReference(
                is_array=0,
                data_size_index=data_type_enum.request_size,
                block=self.block_no,
                base_offset=self.base_offset,
                offset=self.offset
                + (address_index - self.start_index) * data_type_enum.data_type_size,
                array_length=None,
                record_data=bytearray(write_buffer.bb),
            )
        else:
            # The bounds are the device's, so check what they ask for against what one
            # request carries and what the application supplied before building anything.
            count = self.end_index - self.start_index + 1
            payload_bytes = count * data_type_enum.data_type_size
            limit = min(max_payload_bytes, MAX_WRITE_PAYLOAD_BYTES)
            if count <= 0 or count > MAX_WRITE_PAYLOAD_BYTES or payload_bytes > limit:
                raise PlcRuntimeException(
                    f"Array {self.variable_name} declares {count} elements of "
                    f"{data_type_enum.name}, {payload_bytes} bytes: more than the "
                    f"{limit} bytes one write request carries"
                )
            supplied = value.value if isinstance(value, PlcList) else None
            if supplied is None or len(supplied) != count:
                raise PlcRuntimeException(
                    f"Writing array {self.variable_name} takes a list of {count} values, "
                    + (
                        f"not {len(supplied)}"
                        if supplied is not None
                        else f"not a {type(value).__name__}"
                    )
                )
            write_buffer = WriteBufferByteBased(payload_bytes, ByteOrder.LITTLE_ENDIAN)
            DataItem.static_serialize(
                write_buffer,
                value,
                data_type_enum,
                count,
                ByteOrder.LITTLE_ENDIAN,
            )
            return VariableWriteRequestReference(
                is_array=1,
                data_size_index=data_type_enum.request_size,
                block=self.block_no,
                base_offset=self.base_offset,
                offset=self.offset,
                array_length=count,
                record_data=bytearray(write_buffer.bb),
            )

    def get_byte_length(self) -> int:
        return 9


# How deeply the variable tree lists members of members, one level per member; structs a
# project nests stay well inside it. A struct which contains itself is cut off before that,
# see VariableTreeWalk.
MAX_TYPE_NESTING_DEPTH = 16

# The members the variable tree lists come from the type definitions the device sends, where
# a struct may hold several members of the next struct type, level after level: without a
# bound the tree grows exponentially with the depth even though no type contains itself. So
# listing a member costs its name plus MEMBER_COST (what a listed member takes besides its
# name, rounded up), plus DIMENSION_COST if it is an array, and one tree lists members for at
# most MAX_VARIABLE_TREE_COST: about half a million members with short names, more than the
# largest projects declare in all their symbols together. The symbols themselves are always
# listed. These are the bounds of the plc4go and plc4j UMAS browsers.
MEMBER_COST = 1024
DIMENSION_COST = 64
MAX_VARIABLE_TREE_COST = 512 << 20

_STRUCT_CLASS_IDENTIFIER = 2
_ARRAY_CLASS_IDENTIFIER = 4

# The name the dictionary gives an array type, such as "ARRAY[1..10] OF INT". The bounds are
# integers of at most ten digits, which may be negative, separated by two dots.
_ARRAY_COMPILED: Pattern[str] = re.compile(
    r"^ARRAY\[(?P<start_number>-?[0-9]{1,10})\.\.(?P<end_number>-?[0-9]{1,10})\] OF (?P<data_type>[a-zA-Z0-9_]*)"
)


@dataclass
class VariableTreeWalk:
    """What building one variable tree keeps track of while it lists members."""

    # What is left of the tree's budget, and whether members were left out because it ran out.
    left: int = MAX_VARIABLE_TREE_COST
    exhausted: bool = False
    # The struct types whose members are being listed on the way to the current member: a
    # struct among them contains itself, and is listed without its members again. Only the
    # path counts, the same type side by side in two members is ordinary.
    expanding: Set[int] = field(default_factory=set)
    self_containing: bool = False
    # The type references by id and by name, the first of each as the dictionary lists them,
    # so that looking up a member's type does not scan the whole dictionary.
    _types_by_id: Optional[Dict[int, UmasDatatypeReference]] = None
    _types_by_name: Optional[Dict[str, UmasDatatypeReference]] = None

    def index(self, references: List[UmasDatatypeReference]) -> None:
        if self._types_by_id is not None:
            return
        self._types_by_id = {}
        self._types_by_name = {}
        for reference in references:
            self._types_by_id.setdefault(reference.data_type, reference)
            self._types_by_name.setdefault(reference.value, reference)

    def type_by_id(self, data_type: int) -> Optional[UmasDatatypeReference]:
        return self._types_by_id.get(data_type)

    def type_by_name(self, name: str) -> Optional[UmasDatatypeReference]:
        return self._types_by_name.get(name)

    def member_cost(self, name: str, data_type: int) -> int:
        cost = MEMBER_COST + len(name)
        reference = self.type_by_id(data_type)
        if reference is not None and (
            reference.class_identifier == _ARRAY_CLASS_IDENTIFIER
        ):
            cost += DIMENSION_COST
        return cost


@dataclass
class UmasVariableBuilder:
    tag_name: str
    tag_reference: Union[UmasUnlocatedVariableReference, UmasUDTDefinition]
    data_type_references: List[UmasDatatypeReference]
    udt_definitions: Dict[str, List[UmasUDTDefinition]]
    block: int = -1
    base_offset: int = 0
    offset: int = 0
    # Shared by all the builders of one tree; a builder without one starts its own.
    walk: Optional[VariableTreeWalk] = None
    # How many members deep this variable is: 0 for a symbol.
    depth: int = 0

    def build(self) -> UmasVariable:
        if self.walk is None:
            self.walk = VariableTreeWalk()
        self.walk.index(self.data_type_references)
        variable: UmasVariable = None
        if self.block == -1:
            self.block = self.tag_reference.block

        data_type = self.tag_reference.data_type
        if data_type < 26:  # Start of the custom data types
            variable = UmasElementryVariable(
                self.tag_name,
                data_type,
                self.block,
                self.base_offset,
                self.tag_reference.offset + self.offset,
            )
        else:
            found_data_type = False
            data_type_reference = self.walk.type_by_id(data_type)
            if data_type_reference is not None:
                if data_type_reference.class_identifier == _STRUCT_CLASS_IDENTIFIER:
                    variable = UmasCustomVariable(
                        self.tag_name,
                        data_type,
                        self.block,
                        self.base_offset,
                        self.tag_reference.offset,
                        self._build_members(data_type, data_type_reference),
                    )
                elif data_type_reference.class_identifier == _ARRAY_CLASS_IDENTIFIER:
                    match = _ARRAY_COMPILED.match(data_type_reference.value)
                    if match is None:
                        raise PlcDataTypeNotFoundException(
                            f"Could not read the bounds of array type "
                            f"{data_type_reference.value!r} for tag {self.tag_name}"
                        )
                    data_type = None
                    if hasattr(UmasDataType, match.group("data_type")):
                        data_type = UmasDataType[match.group("data_type")].value
                    else:
                        element_reference = self.walk.type_by_name(
                            match.group("data_type")
                        )
                        if element_reference is not None:
                            data_type = element_reference.data_type
                    if data_type is None:
                        raise NotImplementedError("Unable to read structures of UDT's")

                    variable = UmasArrayVariable(
                        self.tag_reference.value,
                        data_type,
                        self.block,
                        self.base_offset,
                        self.tag_reference.offset + self.offset,
                        int(match.group("start_number")),
                        int(match.group("end_number")),
                    )
                found_data_type = True
            if not found_data_type:
                raise PlcDataTypeNotFoundException(
                    f"Could not find data type {data_type} for tag {self.tag_name}"
                )

        return variable

    def _build_members(
        self, data_type: int, data_type_reference: UmasDatatypeReference
    ) -> Dict[str, UmasVariable]:
        """Lists the members of a struct type. A struct whose definition the download left
        unresolved (see DictionaryLimits) has none listed; neither has a struct whose members
        are already being listed further up the path, nor one nested too deeply. Members
        beyond the tree's budget are left out."""
        children: Dict[str, UmasVariable] = {}
        if self.depth >= MAX_TYPE_NESTING_DEPTH:
            return children
        if data_type in self.walk.expanding:
            self.walk.self_containing = True
            return children
        custom_children: Dict[str, UmasUDTDefinition] = {
            definition.value: definition
            for definition in self.udt_definitions.get(data_type_reference.value, [])
        }
        self.walk.expanding.add(data_type)
        try:
            for kea, child in custom_children.items():
                cost = self.walk.member_cost(kea, child.data_type)
                if cost > self.walk.left:
                    self.walk.exhausted = True
                    break
                self.walk.left -= cost
                children[kea] = UmasVariableBuilder(
                    child.value,
                    child,
                    self.data_type_references,
                    self.udt_definitions,
                    base_offset=self.base_offset,
                    offset=self.tag_reference.offset,
                    block=self.block,
                    walk=self.walk,
                    depth=self.depth + 1,
                ).build()
        finally:
            self.walk.expanding.discard(data_type)
        return children
