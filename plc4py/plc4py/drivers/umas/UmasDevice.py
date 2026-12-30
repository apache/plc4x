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
import asyncio
import logging
from asyncio import AbstractEventLoop, Transport
from dataclasses import dataclass, field
from logging import raiseExceptions
from typing import Any, Awaitable, Callable, Dict, List, Set, Tuple, cast

from plc4py.drivers.umas.UmasVariables import UmasCustomVariable, UmasArrayVariable
from plc4py.api.exceptions.exceptions import (
    PlcDataTypeNotFoundException,
    PlcFieldParseException,
    PlcRuntimeException,
)
from plc4py.api.messages.PlcRequest import (
    PlcBrowseRequest,
    PlcReadRequest,
    PlcWriteRequest,
)
from plc4py.api.messages.PlcResponse import (
    PlcBrowseResponse,
    PlcReadResponse,
    PlcWriteResponse,
)
from plc4py.api.value.PlcValue import PlcResponseCode, PlcValue
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasTag import UmasTag, UmasTagBuilder
from plc4py.drivers.umas.UmasVariables import (
    MAX_VARIABLE_TREE_COST,
    MAX_WRITE_PAYLOAD_BYTES,
    UmasVariable,
    UmasVariableBuilder,
    UmasElementryVariable,
    VariableTreeWalk,
)
from plc4py.protocols.umas.readwrite import (
    UmasPDUReadUnlocatedVariableResponse,
)
from plc4py.protocols.umas.readwrite.DataItem import DataItem
from plc4py.protocols.umas.readwrite.PlcMemoryBlockIdent import (
    PlcMemoryBlockIdent,
)
from plc4py.protocols.umas.readwrite.UmasDatatypeReference import (
    UmasDatatypeReference,
)
from plc4py.protocols.umas.readwrite.UmasInitCommsRequest import (
    UmasInitCommsRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasInitCommsResponse import (
    UmasInitCommsResponse,
)
from plc4py.protocols.umas.readwrite.UmasMemoryBlockBasicInfo import (
    UmasMemoryBlockBasicInfo,
)
from plc4py.protocols.umas.readwrite.UmasPDUPlcIdentRequest import (
    UmasPDUPlcIdentRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUPlcIdentResponse import (
    UmasPDUPlcIdentResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUPlcStatusRequest import (
    UmasPDUPlcStatusRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUPlcStatusResponse import (
    UmasPDUPlcStatusResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadDatatypeNamesResponse import (
    UmasPDUReadDatatypeNamesResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadMemoryBlockRequest import (
    UmasPDUReadMemoryBlockRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadMemoryBlockResponse import (
    UmasPDUReadMemoryBlockResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadUmasUDTDefinitionResponse import (
    UmasPDUReadUmasUDTDefinitionResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadUnlocatedVariableNamesRequest import (
    UmasPDUReadUnlocatedVariableNamesRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadUnlocatedVariableNamesResponse import (
    UmasPDUReadUnlocatedVariableNamesResponse,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadVariableRequest import (
    UmasPDUReadVariableRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUReadVariableResponse import (
    UmasPDUReadVariableResponse,
)
from plc4py.protocols.umas.readwrite.UmasUDTDefinition import UmasUDTDefinition
from plc4py.protocols.umas.readwrite.UmasUnlocatedVariableReference import (
    UmasUnlocatedVariableReference,
)
from plc4py.protocols.umas.readwrite.VariableReadRequestReference import (
    VariableReadRequestReference,
)
from plc4py.spi.generation.ReadBuffer import ReadBufferByteBased
from plc4py.spi.messages.utils.ResponseItem import (
    ResponseItem,
    PlcBrowseItem,
    ArrayInfo,
)
from plc4py.utils.GenericTypes import ByteOrder
from plc4py.protocols.umas.readwrite.UmasPDUWriteVariableRequest import (
    UmasPDUWriteVariableRequestBuilder,
)
from plc4py.protocols.umas.readwrite.UmasPDUWriteVariableResponse import (
    UmasPDUWriteVariableResponse,
)
from plc4py.protocols.umas.readwrite.VariableWriteRequestReference import (
    VariableWriteRequestReference,
)
from plc4py.spi.values.PlcValues import PlcNull
from plc4py.protocols.umas.readwrite.UmasDataType import UmasDataType


@dataclass(frozen=True)
class DictionaryLimits:
    """Bounds of one data dictionary download.

    The device decides how many pages the datatype dictionary and the symbol table take (each
    page names the offset of the next one), how many of the declared types are structs whose
    definition takes one more request each, and how much each answer holds. Without a bound
    it decides how many requests the download sends and how much of what they return it
    keeps. Invariant: one download sends at most type_definitions type definition requests,
    keeps at most type_definition_bytes of definitions holding at most type_members struct
    members, keeps at most table_bytes of each of the two tables and never requests a page of
    a table twice. A new download replaces what an earlier one kept.

    A project declares its own types in the hundreds to low thousands, each with tens of
    members, so the bounds leave it a lot of room. The type bounds are those of the plc4go and
    plc4j UMAS drivers; these read each table in a single request, so the table bound is the
    type definition byte bound applied to each table. The types beyond the bounds are left
    unresolved, which costs browsing the members of those types; a read or write of one of
    their members fails as one of an unknown member does.
    """

    type_definitions: int = 8192
    type_definition_bytes: int = 16 << 20
    type_members: int = 1 << 18
    table_bytes: int = 16 << 20


# What a struct type's class identifier is in the datatype dictionary.
_STRUCT_CLASS_IDENTIFIER = 2

_logger = logging.getLogger(__name__)

# What a read or write variables request carries besides its variable references: the
# Modbus function code, the pairing key, the UMAS function key, the project CRC (4 bytes)
# and the variable count. The frame size the device declares counts from the function code
# on: the echo request of the handshake carries frame size - 3 bytes of payload.
VARIABLE_REQUEST_HEADER_BYTES = 8
# The variable count of a read or write variables request is one byte.
MAX_VARIABLES_PER_REQUEST = 0xFF
# The reference of a whole array in a write request: data size index, block, base offset,
# offset and array length.
ARRAY_WRITE_REFERENCE_BYTES = 9
# The MBAP length field is 16 bits wide and counts the unit identifier before the PDU.
MAX_PDU_BYTES = 0xFFFF - 1


@dataclass
class UmasDevice:
    _configuration: UmasConfiguration
    project_crc: int = -1
    max_frame_size: int = -1
    memory_blocks: List[PlcMemoryBlockIdent] = field(default_factory=lambda: [])
    hardware_id: int = -1
    index: int = -1
    dictionary_limits: DictionaryLimits = field(default_factory=DictionaryLimits)
    variables: Dict[str, UmasVariable] = field(default_factory=dict)
    # What one variable tree may spend on listing members, see MAX_VARIABLE_TREE_COST.
    max_variable_tree_cost: int = MAX_VARIABLE_TREE_COST
    # The project CRC the variables were downloaded for; -1 while none are.
    _dictionary_crc: int = -1
    # Held while the project info is checked and the dictionary downloaded, so that
    # requests running at the same time download it once.
    _dictionary_lock: asyncio.Lock = field(default_factory=asyncio.Lock)

    async def connect(self, transport: Transport):
        # Create future to be returned when a value is returned
        loop = asyncio.get_running_loop()
        await self._send_plc_ident(transport, loop)
        await self._send_init_comms(transport, loop)

    async def _update_plc_project_info(self, transport, loop):
        async with self._dictionary_lock:
            await self._send_project_info(transport, loop)
            if self.project_crc != -1 and self.project_crc == self._dictionary_crc:
                return
            # The variables count as downloaded only once all of the dictionary is in, so
            # a download that failed is tried again by the next request.
            self._dictionary_crc = -1
            self.variables = await self._download_data_dictionary(transport, loop)
            self._dictionary_crc = self.project_crc

    async def _download_data_dictionary(
        self, transport, loop
    ) -> Dict[str, UmasVariable]:
        limits = self.dictionary_limits
        await self._send_read_memory_block(transport, loop)

        data_types: List[UmasDatatypeReference] = []
        for records in await self._download_table(
            "datatype dictionary",
            lambda offset: self._send_unlocated_variable_datatype_request(
                transport, loop, offset
            ),
        ):
            data_types.extend(records)

        data_type_children: Dict[str, List[UmasUDTDefinition]] = {}
        type_definitions = 0
        type_definition_bytes = 0
        type_members = 0
        for data_type in data_types:
            if data_type.class_identifier != _STRUCT_CLASS_IDENTIFIER:
                continue
            if type_definitions >= limits.type_definitions:
                self._warn_types_unresolved(
                    data_type.value, f"more than {limits.type_definitions} structs"
                )
                break
            type_definitions += 1
            records, block_length = (
                await self._send_unlocated_variable_datatype_format_request(
                    transport, loop, data_type.data_type, data_type.value
                )
            )
            if block_length > limits.type_definition_bytes - type_definition_bytes:
                self._warn_types_unresolved(
                    data_type.value,
                    f"more than {limits.type_definition_bytes} bytes of definitions",
                )
                break
            if len(records) > limits.type_members - type_members:
                self._warn_types_unresolved(
                    data_type.value,
                    f"more than {limits.type_members} struct members",
                )
                break
            type_definition_bytes += block_length
            type_members += len(records)
            data_type_children[data_type.value] = records

        tags: Dict[str, UmasUnlocatedVariableReference] = {}
        for tag_chunk in await self._download_table(
            "symbol table",
            lambda offset: self._send_unlocated_variable_request(
                transport, loop, offset
            ),
        ):
            tags.update(tag_chunk)
        return self._generate_variable_tree(tags, data_types, data_type_children)

    async def _download_table(
        self,
        table_name: str,
        request_page: Callable[[int], Awaitable[Tuple[int, Any, int]]],
    ) -> List[Any]:
        """Requests the pages of a table, starting at offset 0, until a page names 0 as the
        next one. Returns the records of each page as request_page parsed them.

        A page whose offset was requested before ends the table (its offsets are 8 or 16 bits,
        so that alone bounds the requests), and so does a page that would take the table past
        the byte limit, which it leaves out; both with a warning.
        """
        limit = self.dictionary_limits.table_bytes
        pages: List[Any] = []
        table_bytes = 0
        requested: Set[int] = set()
        offset = 0x0000
        while True:
            requested.add(offset)
            next_offset, records, block_length = await request_page(offset)
            if block_length > limit - table_bytes:
                _logger.warning(
                    "The %s takes more than %d bytes: keeping only its first %d pages",
                    table_name,
                    limit,
                    len(pages),
                )
                break
            table_bytes += block_length
            pages.append(records)
            if next_offset == 0x0000:
                break
            if next_offset in requested:
                _logger.warning(
                    "The %s names offset %d as its next page, which was requested before: "
                    "keeping the %d pages read",
                    table_name,
                    next_offset,
                    len(pages),
                )
                break
            offset = next_offset
        return pages

    def _warn_types_unresolved(self, type_name: str, reason: str) -> None:
        _logger.warning(
            "The data dictionary declares %s: leaving %s and the types after it "
            "unresolved, they are listed without their members",
            reason,
            type_name,
        )

    def _generate_variable_tree(
        self,
        tags: Dict[str, UmasUnlocatedVariableReference],
        data_types: List[UmasDatatypeReference],
        data_type_children: Dict[str, List[UmasUDTDefinition]],
    ) -> Dict[str, UmasVariable]:
        walk = VariableTreeWalk(left=self.max_variable_tree_cost)
        return_dict = {}
        unbuilt: List[str] = []
        for kea, tag in tags.items():
            try:
                temp_variable = UmasVariableBuilder(
                    kea, tag, data_types, data_type_children, base_offset=0, walk=walk
                ).build()
            except (PlcDataTypeNotFoundException, NotImplementedError) as e:
                # One symbol whose type the dictionary does not describe (or describes
                # in a way the driver does not read) costs that symbol, not the whole
                # dictionary: failing the download would repeat it on every request.
                unbuilt.append(kea)
                _logger.debug("Leaving out symbol %s: %s", kea, e)
                continue
            if temp_variable is not None:
                return_dict[kea] = temp_variable
        if unbuilt:
            _logger.warning(
                "Left out %d symbols whose type could not be resolved, the first one %s",
                len(unbuilt),
                unbuilt[0],
            )
        if walk.exhausted:
            _logger.warning(
                "The variable tree lists only the first members, those of at most "
                "%d bytes: members beyond them can't be browsed, read or written by name",
                self.max_variable_tree_cost,
            )
        if walk.self_containing:
            _logger.warning(
                "The data dictionary has a struct which contains itself: it is listed "
                "without its members where it does"
            )
        return return_dict

    async def _exchange(
        self, transport: Transport, request_pdu, what: str, timed: bool = True
    ) -> Any:
        """Sends one request and returns the answer's item. A request the device does not
        answer within the configured request timeout fails, and its answer is no longer
        waited for, so a device that stops answering fails the requests one by one instead
        of holding them (and the dictionary lock) forever.

        The requests of the connect handshake pass timed=False: a device may take its time
        to answer the first ones, UmasConnection.create bounds the whole handshake."""
        message_future = asyncio.get_running_loop().create_future()
        protocol = transport.protocol
        transaction_identifier = protocol.write_wait_for_response(
            request_pdu,
            transport,
            message_future,
        )
        timeout_ms = self._configuration.request_timeout_ms
        try:
            if not timed:
                return await message_future
            return await asyncio.wait_for(message_future, timeout_ms / 1000)
        except asyncio.TimeoutError:
            raise PlcRuntimeException(
                f"The device did not answer the {what} request within {timeout_ms} ms"
            ) from None
        finally:
            protocol.forget(transaction_identifier)

    async def _send_plc_ident(self, transport: Transport, loop: AbstractEventLoop):
        request_pdu = UmasPDUPlcIdentRequestBuilder().build(0, -1)

        ident_result: UmasPDUPlcIdentResponse = await self._exchange(
            transport, request_pdu, "PLC ident", timed=False
        )
        self.memory_blocks = ident_result.memory_idents

    async def _send_init_comms(self, transport: Transport, loop: AbstractEventLoop):
        request_pdu = UmasInitCommsRequestBuilder(0).build(0, -1)

        init_result: UmasInitCommsResponse = await self._exchange(
            transport, request_pdu, "init comms", timed=False
        )
        self.max_frame_size = init_result.max_frame_size

    async def _send_project_info(self, transport: Transport, loop: AbstractEventLoop):
        request_pdu = UmasPDUPlcStatusRequestBuilder().build(0, -1)

        project_info_result: UmasPDUPlcStatusResponse = await self._exchange(
            transport, request_pdu, "project status"
        )
        if project_info_result.number_of_blocks > 3:
            self.project_crc = (
                project_info_result.blocks[3] + project_info_result.blocks[4]
            )

    async def _send_read_memory_block(
        self, transport: Transport, loop: AbstractEventLoop
    ):
        request_pdu = UmasPDUReadMemoryBlockRequestBuilder(
            range=0,
            block_number=0x30,
            offset=0,
            number_of_bytes=0x21,
            unknown_object1=0,
        ).build(pairing_key=0, byte_length=0)

        memory_block_result: UmasPDUReadMemoryBlockResponse = await self._exchange(
            transport, request_pdu, "memory block read"
        )
        read_buffer = ReadBufferByteBased(
            bytearray(memory_block_result.block),
            ByteOrder.LITTLE_ENDIAN,
        )
        basic_info = UmasMemoryBlockBasicInfo.static_parse_builder(
            read_buffer, 0x30, 0x00
        ).build()
        self.hardware_id = basic_info.hardware_id
        self.index = basic_info.index

    async def _send_unlocated_variable_datatype_request(
        self,
        transport: Transport,
        loop: AbstractEventLoop,
        offset: int = 0x0000,
    ):
        request_pdu = UmasPDUReadUnlocatedVariableNamesRequestBuilder(
            record_type=0xDD03,
            block_no=offset,
            index=self.index,
            offset=0x0000,
            hardware_id=self.hardware_id,
        ).build(0, 0)

        data_type_response: UmasPDUReadUnlocatedVariableResponse = await self._exchange(
            transport, request_pdu, "datatype dictionary page"
        )
        read_buffer = ReadBufferByteBased(
            bytearray(data_type_response.block), ByteOrder.LITTLE_ENDIAN
        )
        basic_info = UmasPDUReadDatatypeNamesResponse.static_parse(read_buffer)
        return basic_info.range, basic_info.records, len(data_type_response.block)

    async def _send_unlocated_variable_datatype_format_request(
        self,
        transport: Transport,
        loop: AbstractEventLoop,
        index: int,
        data_type_name: str,
    ):
        request_pdu = UmasPDUReadUnlocatedVariableNamesRequestBuilder(
            record_type=0xDD02,
            block_no=index,
            index=self.index,
            offset=0x0000,
            hardware_id=self.hardware_id,
        ).build(0, 0)

        data_type_response: UmasPDUReadUnlocatedVariableResponse = await self._exchange(
            transport, request_pdu, "type definition"
        )
        read_buffer = ReadBufferByteBased(
            bytearray(data_type_response.block), ByteOrder.LITTLE_ENDIAN
        )
        basic_info = UmasPDUReadUmasUDTDefinitionResponse.static_parse(read_buffer)
        return basic_info.records, len(data_type_response.block)

    async def _send_unlocated_variable_request(
        self,
        transport: Transport,
        loop: AbstractEventLoop,
        offset: int = 0x0000,
    ):
        request_pdu = UmasPDUReadUnlocatedVariableNamesRequestBuilder(
            record_type=0xDD02,
            block_no=0xFFFF,
            index=self.index,
            offset=offset,
            hardware_id=self.hardware_id,
        ).build(0, 0)

        variable_name_response: UmasPDUReadUnlocatedVariableResponse = (
            await self._exchange(transport, request_pdu, "symbol table page")
        )
        read_buffer = ReadBufferByteBased(
            bytearray(variable_name_response.block), ByteOrder.LITTLE_ENDIAN
        )
        variable_list = UmasPDUReadUnlocatedVariableNamesResponse.static_parse(
            read_buffer
        )
        tags: Dict[str, UmasUnlocatedVariableReference] = {}
        for variable in variable_list.records:
            tags[variable.value] = variable
        return variable_list.next_address, tags, len(variable_name_response.block)

    async def _send_read_variable_request(
        self,
        transport: Transport,
        loop: AbstractEventLoop,
        request,
        sorted_tags,
    ):
        sorted_variable_list: List[VariableReadRequestReference] = [
            variable_reference[1] for variable_reference in sorted_tags
        ]
        request_pdu = UmasPDUReadVariableRequestBuilder(
            crc=self.project_crc,
            variable_count=len(sorted_variable_list),
            variables=sorted_variable_list,
        ).build(0, 0)

        variable_name_response: UmasPDUReadVariableResponse = await self._exchange(
            transport, request_pdu, "variable read"
        )
        read_buffer = ReadBufferByteBased(
            bytearray(variable_name_response.block), ByteOrder.LITTLE_ENDIAN
        )
        values: Dict[str, ResponseItem[PlcValue]] = {}
        for key, tag in sorted_tags:
            request_tag = request.tags[key]
            if tag.is_array:
                quantity = tag.array_length
            else:
                quantity = 1

            if request_tag.data_type == None:
                data_type = UmasDataType(self.variables[request_tag.tag_name].data_type)
            else:
                data_type = UmasDataType[request_tag.data_type]

            value = DataItem.static_parse(read_buffer, data_type, request_tag.quantity)
            response_item = ResponseItem(
                PlcResponseCode.OK,
                value,
            )

            values[key] = response_item

        response = PlcReadResponse(PlcResponseCode.OK, values)
        return response

    async def _send_write_variable_request(
        self,
        transport: Transport,
        loop: AbstractEventLoop,
        request,
        sorted_tags,
    ):
        sorted_variable_list: List[VariableWriteRequestReference] = [
            variable_reference[1] for variable_reference in sorted_tags
        ]
        request_pdu = UmasPDUWriteVariableRequestBuilder(
            crc=self.project_crc,
            variable_count=len(sorted_variable_list),
            variables=sorted_variable_list,
        ).build(0, 0)

        variable_name_response: UmasPDUWriteVariableResponse = await self._exchange(
            transport, request_pdu, "variable write"
        )

        values: Dict[str, ResponseItem[PlcValue]] = {}
        for key, tag in sorted_tags:
            if variable_name_response.umas_request_function_key != 254:
                response_item = ResponseItem(
                    PlcResponseCode.OK,
                    PlcNull(None),
                )
            else:
                response_item = ResponseItem(
                    PlcResponseCode.REMOTE_ERROR,
                    PlcNull(None),
                )

            values[key] = response_item

        response = PlcReadResponse(PlcResponseCode.OK, values)
        return response

    def _get_internal_words(self, tag) -> UmasElementryVariable:
        system_word_block = 0x002B
        area = tag[1:3].upper()
        if area == "SW":
            area_offset = 80
            word_number = (int(tag[3:]) * 2) + area_offset
            data_type = UmasDataType.INT.value
            base_offset = word_number // 0x100
            offset = word_number % 0x100
            return UmasElementryVariable(
                tag, data_type, system_word_block, base_offset, offset
            )

        area = tag[1:2].upper()
        if area == "S":
            area_offset = 50
            word_number = (int(tag[3:]) * 2) + area_offset
            data_type = UmasDataType.BOOL.value
            base_offset = word_number // 0x100
            offset = word_number % 0x100
            return UmasElementryVariable(
                tag, data_type, system_word_block, base_offset, offset
            )
        else:
            raise PlcFieldParseException("Unable to read non system addresses")

    def _frame_limit(self) -> int:
        """The most bytes one request may take from the Modbus function code on: the frame
        size the device declared when connecting, or what the MBAP length field can
        announce before it did."""
        if self.max_frame_size > 0:
            return min(self.max_frame_size, MAX_PDU_BYTES)
        return MAX_PDU_BYTES

    def _split_into_requests(
        self, references: List[Tuple[str, Any]]
    ) -> List[List[Tuple[str, Any]]]:
        """Splits variable references into requests which each fit the frame size with
        their header and hold at most 255 variables. A reference that does not fit a
        frame on its own still goes into a request of its own."""
        limit = self._frame_limit()
        requests: List[List[Tuple[str, Any]]] = [[]]
        request_bytes = VARIABLE_REQUEST_HEADER_BYTES
        for key, reference in references:
            reference_bytes = reference.length_in_bytes()
            current = requests[-1]
            if current and (
                request_bytes + reference_bytes > limit
                or len(current) >= MAX_VARIABLES_PER_REQUEST
            ):
                requests.append([])
                request_bytes = VARIABLE_REQUEST_HEADER_BYTES
            requests[-1].append((key, reference))
            request_bytes += reference_bytes
        return [
            sorted(
                request,
                key=lambda x: (x[1].block * 100000) + x[1].base_offset + x[1].offset,
            )
            for request in requests
        ]

    def _variable_of(self, umas_tag: UmasTag) -> UmasVariable:
        base_tag_name = umas_tag.tag_name.split(".")[0]
        if base_tag_name[:1] != "%":
            return self.variables[base_tag_name]
        return self._get_internal_words(base_tag_name)

    def _sort_tags_based_on_memory_address(self, request):
        references: List[Tuple[str, VariableReadRequestReference]] = []
        for kea, tag in request.tags.items():
            umas_tag = cast(UmasTag, tag)
            variable = self._variable_of(umas_tag)
            references.append(
                (kea, variable.get_read_variable_reference(umas_tag.tag_name))
            )
        return self._split_into_requests(references)

    def _max_write_payload_bytes(self) -> int:
        """What one variable of a write request may carry: the frame size less the
        request header and the reference of a whole array."""
        return max(
            0,
            min(
                self._frame_limit()
                - VARIABLE_REQUEST_HEADER_BYTES
                - ARRAY_WRITE_REFERENCE_BYTES,
                MAX_WRITE_PAYLOAD_BYTES,
            ),
        )

    def _sort_write_tags_based_on_memory_address(self, request):
        references: List[Tuple[str, VariableWriteRequestReference]] = []
        for kea, tag in request.tags.items():
            umas_tag = cast(UmasTag, tag)
            variable = self._variable_of(umas_tag)
            references.append(
                (
                    kea,
                    variable.get_write_variable_reference(
                        umas_tag.tag_name,
                        request.values[kea],
                        self._max_write_payload_bytes(),
                    ),
                )
            )
        return self._split_into_requests(references)

    async def read(
        self, request: PlcReadRequest, transport: Transport
    ) -> PlcReadResponse:
        """
        Reads one field from the Umas Device
        """
        loop = asyncio.get_running_loop()
        await self._update_plc_project_info(transport, loop)
        sorted_tag_list = self._sort_tags_based_on_memory_address(request)
        response = PlcReadResponse(PlcResponseCode.OK, {})
        for sorted_tags in sorted_tag_list:
            response_chunk = await self._send_read_variable_request(
                transport, loop, request, sorted_tags
            )
            response.code = response_chunk.response_code
            response.tags = {**response.tags, **response_chunk.tags}
        return response

    async def write(
        self, request: PlcWriteRequest, transport: Transport
    ) -> PlcWriteResponse:
        """
        Writes one field from the UMAS Device
        """
        loop = asyncio.get_running_loop()
        await self._update_plc_project_info(transport, loop)
        sorted_tag_list = self._sort_write_tags_based_on_memory_address(request)
        response = PlcWriteResponse(PlcResponseCode.OK, {})
        for sorted_tags in sorted_tag_list:
            response_chunk = await self._send_write_variable_request(
                transport, loop, request, sorted_tags
            )
            response.code = response_chunk.response_code
            response.tags = {**response.tags, **response_chunk.tags}
        return response

    def generate_browse_tree(self, tag) -> PlcBrowseItem[UmasTag]:
        builder = UmasTagBuilder()
        if isinstance(tag, UmasElementryVariable):
            plc_tag = builder.create(
                tag.variable_name
                + ":"
                + str(UmasDataType(tag.data_type).data_type_conversion)
            )

            return PlcBrowseItem[UmasTag](
                plc_tag, tag.variable_name, True, True, False, False, False
            )

        elif isinstance(tag, UmasCustomVariable):
            plc_tag = builder.create(tag.variable_name)
            children: Dict[str, "PlcBrowseItem"] = {}
            for tag_name, child in tag.children.items():
                children[tag_name] = self.generate_browse_tree(child)
            return PlcBrowseItem[UmasTag](
                plc_tag,
                tag.variable_name,
                True,
                True,
                False,
                False,
                False,
                [],
                children,
            )
        elif isinstance(tag, UmasArrayVariable):
            plc_tag = builder.create(
                tag.variable_name
                + ":"
                + str(UmasDataType(tag.data_type).data_type_conversion)
                + "["
                + str(tag.end_index)
                + "]"
            )

            return PlcBrowseItem[UmasTag](
                plc_tag,
                tag.variable_name,
                True,
                True,
                False,
                False,
                True,
                [
                    ArrayInfo(
                        tag.end_index - tag.start_index + 1,
                        tag.start_index,
                        tag.end_index,
                    )
                ],
            )
        else:
            raise PlcRuntimeException(
                f"Variable of type {type(tag).__name__} is not supported"
            )

    async def browse(
        self, request: PlcBrowseRequest, transport: Transport
    ) -> PlcBrowseResponse:
        """
        Returns all the tags from the tag dictionary
        """
        loop = asyncio.get_running_loop()
        await self._update_plc_project_info(transport, loop)
        response_items = {}

        for key, query in request.queries.items():
            response_items[key] = []
            for tag in self.variables.values():
                response_items[key].append(self.generate_browse_tree(tag))
        return PlcBrowseResponse(PlcResponseCode.OK, response_items)
