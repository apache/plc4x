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
import math
from asyncio import Transport
from dataclasses import dataclass, field
from typing import Dict, List, Optional

from bitarray import bitarray

from plc4py.api.exceptions.exceptions import PlcRuntimeException
from plc4py.api.messages.PlcRequest import PlcReadRequest, PlcWriteRequest
from plc4py.api.messages.PlcResponse import PlcReadResponse, PlcWriteResponse
from plc4py.api.value.PlcValue import PlcResponseCode, PlcValue
from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusTag import (
    EXTENDED_REGISTER_REFERENCE_TYPE,
    ModbusTagCoil,
    ModbusTagDiscreteInput,
    ModbusTagExtendedRegister,
    ModbusTagHoldingRegister,
    ModbusTagInputRegister,
    split_extended_register,
)
from plc4py.drivers.modbus import ModbusRegisterCodec
from plc4py.drivers.modbus.ModbusReadOptimizer import ModbusReadOptimizer
from plc4py.drivers.modbus.ModbusByteOrder import (
    byte_swap,
    effective_byte_order,
    is_byte_swapped,
    to_plain_order,
)
from plc4py.protocols.modbus.readwrite.DataItem import DataItem
from plc4py.protocols.modbus.readwrite.ModbusPDUError import ModbusPDUError
from plc4py.protocols.modbus.readwrite.ModbusPDUReadCoilsRequest import (
    ModbusPDUReadCoilsRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadDiscreteInputsRequest import (
    ModbusPDUReadDiscreteInputsRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadHoldingRegistersRequest import (
    ModbusPDUReadHoldingRegistersRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadInputRegistersRequest import (
    ModbusPDUReadInputRegistersRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadFileRecordRequest import (
    ModbusPDUReadFileRecordRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadFileRecordRequestItem import (
    ModbusPDUReadFileRecordRequestItem,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUReadFileRecordResponse import (
    ModbusPDUReadFileRecordResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.spi.generation.ReadBuffer import ReadBuffer, ReadBufferByteBased
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.spi.messages.utils.ResponseItem import ResponseItem
from plc4py.spi.values.PlcValues import PlcList, PlcNull, PlcBOOL
from plc4py.utils.GenericTypes import AtomicInteger, ByteOrder

from plc4py.protocols.modbus.readwrite.ModbusPDUWriteMultipleCoilsRequest import (
    ModbusPDUWriteMultipleCoilsRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteSingleCoilRequest import (
    ModbusPDUWriteSingleCoilRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteSingleCoilResponse import (
    ModbusPDUWriteSingleCoilResponse,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteMultipleHoldingRegistersRequest import (
    ModbusPDUWriteMultipleHoldingRegistersRequestBuilder,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteSingleRegisterRequest import (
    ModbusPDUWriteSingleRegisterRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteFileRecordRequest import (
    ModbusPDUWriteFileRecordRequest,
)
from plc4py.protocols.modbus.readwrite.ModbusPDUWriteFileRecordRequestItem import (
    ModbusPDUWriteFileRecordRequestItem,
)

from plc4py.drivers.modbus.ModbusTag import ModbusTag
from plc4py.protocols.modbus.readwrite.ModbusDataType import ModbusDataType


@dataclass
class ModbusDevice:
    _configuration: ModbusConfiguration
    tags: Dict[str, PlcValue] = field(default_factory=lambda: {})
    _transaction_generator: AtomicInteger = field(
        default_factory=lambda: AtomicInteger()
    )

    async def read(
        self, request: PlcReadRequest, transport: Transport
    ) -> PlcReadResponse:
        """
        Reads the request's tags from the Modbus Device, merging the tags of one
        area and unit-id into the fewest block reads, as plc4j and plc4go do.
        Each block's answer is split back into the payload an unoptimized read
        of the tag on its own would have been, and decoded by the same decode.
        """
        if len(request.tags) == 0:
            raise PlcRuntimeException("No tags have been specified to read")

        for tag in request.tags.values():
            if isinstance(tag, (ModbusTagCoil, ModbusTagDiscreteInput)) and (
                tag.data_type.value != ModbusDataType.BOOL.value
            ):
                area = "coil" if isinstance(tag, ModbusTagCoil) else "digital input"
                raise NotImplementedError(
                    f"Only BOOL data types can be used with the {area} register area"
                )

        optimizer = ModbusReadOptimizer(
            self._configuration.options.max_coils_per_request,
            self._configuration.options.max_registers_per_request,
            self._configuration.byte_order,
        )
        blocks = optimizer.optimize_reads(request.tags)

        loop = asyncio.get_running_loop()
        results: Dict[str, ResponseItem] = {}

        for block in blocks:
            merged_tag = block.merged_tag
            logging.debug(
                f"Reading {merged_tag} for {list(block.original_tags)} from Modbus Device"
            )

            pdu = self._read_pdu(merged_tag)
            adu = ModbusTcpADU(
                False,
                self._transaction_generator.increment(),
                merged_tag.unit_id or self._configuration.unit_identifier,
                pdu,
            )
            write_buffer = WriteBufferByteBased(
                adu.length_in_bytes(), ByteOrder.BIG_ENDIAN
            )
            adu.serialize(write_buffer)

            message_future = loop.create_future()
            transport.protocol.write_wait_for_response(
                write_buffer.get_bytes(),
                transport,
                adu.transaction_identifier,
                message_future,
            )
            await message_future
            result = message_future.result()

            if isinstance(result, ModbusPDUError):
                for name in block.original_tags:
                    results[name] = ResponseItem(
                        PlcResponseCode.ACCESS_DENIED, PlcNull(result.exception_code)
                    )
                continue

            if isinstance(result, ModbusPDUReadFileRecordResponse):
                # The block was sent as one item per file it touched, and the
                # response carries one item per request item, so the value is
                # the registers of all of them in order. plc4j only looks at
                # the first item, which silently drops everything behind a
                # file boundary - plc4go concatenates, and so do we.
                block_payload = b"".join(bytes(item.data) for item in result.items)
            else:
                block_payload = bytes(result.value)
            for name, tag in block.original_tags.items():
                payload = ModbusReadOptimizer.tag_payload(
                    tag, merged_tag, block_payload
                )
                if payload is None:
                    results[name] = ResponseItem(
                        PlcResponseCode.INTERNAL_ERROR,
                        PlcNull(
                            "the device answered with fewer elements than the read requested"
                        ),
                    )
                    continue
                results[name] = self._decode_read(tag, payload)

        return PlcReadResponse(PlcResponseCode.OK, results)

    @staticmethod
    def _read_pdu(tag: ModbusTag):
        # No data type check here: the tag may be the merged tag of a block
        # read, whose data type is the area's unit and is never decoded - the
        # original tags were validated before the blocks were built.
        if isinstance(tag, ModbusTagCoil):
            return ModbusPDUReadCoilsRequest(tag.address, tag.quantity)
        if isinstance(tag, ModbusTagDiscreteInput):
            return ModbusPDUReadDiscreteInputsRequest(tag.address, tag.quantity)
        if isinstance(tag, ModbusTagInputRegister):
            return ModbusPDUReadInputRegistersRequest(tag.address, tag.register_count)
        if isinstance(tag, ModbusTagHoldingRegister):
            return ModbusPDUReadHoldingRegistersRequest(tag.address, tag.register_count)
        if isinstance(tag, ModbusTagExtendedRegister):
            # The extended register area is read with FC 0x14, which addresses it as a set
            # of files rather than flat, so the block turns into one item per file it
            # touches (plc4j ModbusTcpConnection.getReadRequestPdu, plc4go
            # blockRequestPdu).
            items = [
                ModbusPDUReadFileRecordRequestItem(
                    EXTENDED_REGISTER_REFERENCE_TYPE,
                    file_number,
                    record_number,
                    length_words,
                )
                for file_number, record_number, length_words in split_extended_register(
                    tag.address, tag.register_count
                )
            ]
            return ModbusPDUReadFileRecordRequest(items)
        raise NotImplementedError(
            "Modbus tag type not implemented " + str(tag.__class__)
        )

    def _decode_read(self, tag: ModbusTag, payload: bytes) -> ResponseItem:
        """
        Decodes one tag's payload the way an unoptimized read of it would: the
        byte order named in the tag's address wins over the connection default,
        and the two byte-swap modes are undone on the raw payload first, as
        plc4j and plc4go do.
        """
        byte_order = effective_byte_order(tag, self._configuration.byte_order)
        payload = bytearray(payload)
        if is_byte_swapped(byte_order):
            payload = bytearray(byte_swap(payload))
        buffer_byte_order = to_plain_order(byte_order)

        if isinstance(tag, ModbusTagCoil) or isinstance(tag, ModbusTagDiscreteInput):
            # As we need to do some funky stuff with the ordering of bits when reading bits
            # We aren't using the DataItem code for it

            # Normalize the array so we can just read the bits in one by one
            a = bitarray()
            a.frombytes(payload)
            a.bytereverse()
            read_buffer = ReadBufferByteBased(bytearray(a), buffer_byte_order)

            # If it's an array we need to wrap it in a PlcList
            quantity = tag.quantity
            if quantity == 1:
                returned_value = PlcBOOL(read_buffer.read_bit(""))
            else:
                returned_array = []
                for _ in range(quantity):
                    returned_array.append(PlcBOOL(read_buffer.read_bit("")))
                returned_value = PlcList(returned_array)
        else:
            read_buffer = ReadBufferByteBased(payload, buffer_byte_order)
            returned_value = ModbusRegisterCodec.parse(
                read_buffer,
                tag.data_type,
                tag.quantity,
                # A lone sub-register value sits in the low part of its register, so the flag
                # must agree with the buffer's endianness: under little-endian the value is in
                # the first byte of the register, as plc4j reads it.
                buffer_byte_order is ByteOrder.BIG_ENDIAN,
                # The Python tag has no notion of a string length yet, so 1 is passed - the value it
                # has for every data type that is not a string, leaving all other types unchanged.
                1,
            )

        return ResponseItem(PlcResponseCode.OK, returned_value)

    async def write(
        self, request: PlcWriteRequest, transport: Transport
    ) -> PlcWriteResponse:
        """
        Writes one field from the Modbus Device
        """
        if len(request.tags) > 1:
            raise NotImplementedError(
                "The Modbus driver only supports writing single tags at once"
            )
        if len(request.tags) == 0:
            raise PlcRuntimeException("No tags have been specified to write")
        tag = request.tags[request.tag_names[0]]
        logging.debug(f"Writing tag {str(tag)} from Modbus Device")

        # Create future to be returned when a value is returned
        loop = asyncio.get_running_loop()
        message_future = loop.create_future()
        values = request.values[request.tag_names[0]]
        byte_order = effective_byte_order(tag, self._configuration.byte_order)
        if isinstance(tag, ModbusTagCoil) and self._is_single_coil_write(tag, values):
            # single-coil-write: function code 0x05, for devices without 0x0F
            single = values.value[0] if isinstance(values, PlcList) else values
            pdu = ModbusPDUWriteSingleCoilRequest(
                tag.address, 0xFF00 if single.get_bool() else 0x0000
            )
        elif isinstance(tag, ModbusTagCoil):
            values = self._serialize_data_items(tag, values, byte_order)
            # The coil payload is register bytes too, so the byte-swap exchange applies
            # to it like to the holding register payload, as plc4j and plc4go do it.
            if is_byte_swapped(byte_order):
                values = list(byte_swap(bytes(values)))
            pdu = ModbusPDUWriteMultipleCoilsRequest(tag.address, tag.quantity, values)
        elif isinstance(tag, ModbusTagDiscreteInput):
            raise PlcRuntimeException(
                "Modbus doesn't support writing to discrete inputs"
            )
        elif isinstance(tag, ModbusTagInputRegister):
            raise PlcRuntimeException(
                "Modbus doesn't support writing to input registers"
            )
        elif isinstance(tag, ModbusTagHoldingRegister):
            values = self._serialize_data_items(tag, values, byte_order)
            if is_byte_swapped(byte_order):
                values = list(byte_swap(bytes(values)))
            quantity = tag.register_count
            if len(values) == 2:
                # One register's worth of payload goes out as write single register (0x06),
                # with the payload's two bytes as its value, as plc4j's getWriteRequestPdu
                # and plc4go's writer do - the split is on the serialized length, so two
                # packed sub-registers (e.g. two bits) still make one 0x06 request.
                pdu = ModbusPDUWriteSingleRegisterRequest(
                    tag.address, (values[0] << 8) | values[1]
                )
            elif len(values) != quantity * 2:
                raise PlcRuntimeException(
                    "Number of requested values ("
                    + str(len(values) // 2)
                    + ") doesn't match number of requested addresses ("
                    + str(quantity)
                    + ")"
                )
            else:
                pdu = ModbusPDUWriteMultipleHoldingRegistersRequestBuilder(
                    tag.address, quantity, values
                ).build()
        elif isinstance(tag, ModbusTagExtendedRegister):
            # The extended register area is written with FC 0x15, which addresses it as a
            # set of files rather than flat, so the payload is cut up along the file
            # boundaries it crosses (plc4j ModbusTcpConnection.getWriteRequestPdu,
            # plc4go writer).
            values = self._serialize_data_items(tag, values, byte_order)
            # The file-record payload is register bytes, so the byte-swap exchange applies
            # to it like to the holding register payload, as plc4j and plc4go do it.
            if is_byte_swapped(byte_order):
                values = list(byte_swap(bytes(values)))
            quantity = tag.register_count
            if len(values) != quantity * 2:
                # A payload that isn't exactly that many whole registers - an odd-length
                # string, say - would go out as a frame no conforming device accepts, so
                # it is refused here, as plc4go refuses it. (plc4j performs no check at
                # all; the generated item serializer would even truncate the length
                # field to the whole registers.)
                raise PlcRuntimeException(
                    "Number of requested values ("
                    + str(len(values) // 2)
                    + ") doesn't match number of requested addresses ("
                    + str(quantity)
                    + ")"
                )
            items = []
            offset = 0
            for file_number, record_number, length_words in split_extended_register(
                tag.address, quantity
            ):
                end = offset + length_words * 2
                items.append(
                    ModbusPDUWriteFileRecordRequestItem(
                        EXTENDED_REGISTER_REFERENCE_TYPE,
                        file_number,
                        record_number,
                        values[offset:end],
                    )
                )
                offset = end
            pdu = ModbusPDUWriteFileRecordRequest(items)
        else:
            raise NotImplementedError(
                "Modbus tag type not implemented " + str(tag.__class__)
            )

        adu = ModbusTcpADU(
            False,
            self._transaction_generator.increment(),
            self._configuration.unit_identifier,
            pdu,
        )
        write_buffer = WriteBufferByteBased(adu.length_in_bytes(), ByteOrder.BIG_ENDIAN)
        adu.serialize(write_buffer)

        protocol = transport.protocol
        protocol.write_wait_for_response(
            write_buffer.get_bytes(),
            transport,
            adu.transaction_identifier,
            message_future,
        )

        await message_future
        result = message_future.result()
        if isinstance(result, ModbusPDUError):
            response_item = ResponseItem(PlcResponseCode.INVALID_ADDRESS, None)
        elif isinstance(pdu, ModbusPDUWriteSingleCoilRequest) and (
            not isinstance(result, ModbusPDUWriteSingleCoilResponse)
            or result.address != pdu.address
            or result.value != pdu.value
        ):
            # Write single coil echoes address and value; anything else means the device did
            # something other than what was asked for, as plc4j and plc4go report it.
            # plc4j echo-checks only the single coil response - every other non-error
            # answer is OK, a write single register response that does not echo included;
            # the shared fixtures confirm it (an FC 0x06 request answered with an FC 0x10
            # response is still OK), and plc4py follows plc4j where the two diverge.
            response_item = ResponseItem(PlcResponseCode.REMOTE_ERROR, None)
        else:
            response_item = ResponseItem(PlcResponseCode.OK, None)
        write_response = PlcWriteResponse(
            PlcResponseCode.OK, {request.tag_names[0]: response_item}
        )
        return write_response

    def _is_single_coil_write(self, tag: ModbusTagCoil, values: PlcValue) -> bool:
        """
        A write of one coil uses write single coil (0x05) when single-coil-write is set, as in
        plc4j and plc4go; a write of several coils still uses write multiple coils (0x0F).
        """
        if not self._configuration.options.single_coil_write or tag.quantity != 1:
            return False
        return not isinstance(values, PlcList) or len(values.value) == 1

    def _serialize_data_items(
        self,
        tag: ModbusTag,
        values: PlcValue,
        byte_order: Optional[ByteOrder] = None,
    ) -> List[int]:
        # The codec writes plain big- or little-endian; the byte-swap exchange of the
        # register payload happens on the result in write().
        order = byte_order if byte_order is not None else self._configuration.byte_order
        buffer_byte_order = to_plain_order(order)
        if (
            isinstance(tag, ModbusTagCoil)
            and (tag.data_type == ModbusDataType.BOOL)
            and not isinstance(values, PlcList)
        ):
            # Booleans are writen different depending on what registers they are being written to
            length = tag.quantity
            write_buffer = WriteBufferByteBased(length, buffer_byte_order)
            write_buffer.write_unsigned_short(int(0x0000), 7, "int0x0000")
            # Simple Field (value)
            value: bool = values.get_bool()
            write_buffer.write_bit((value), "value")
        elif (
            isinstance(tag, ModbusTagCoil)
            and (tag.data_type == ModbusDataType.BOOL)
            and isinstance(values, PlcList)
        ):
            length = math.ceil(tag.quantity / 8)
            write_buffer = WriteBufferByteBased(length, buffer_byte_order)
            for i in range(length):
                if i == length - 1:
                    # A quantity that is a whole multiple of 8 still fills a last whole
                    # byte; plc4j pads none there and writes every coil.
                    sub_length = tag.quantity % 8 or 8
                else:
                    sub_length = 8
                sub_array = values.value[i * 8 : i * 8 + sub_length]
                sub_array.reverse()
                for j in range(8 - sub_length):
                    write_buffer.write_bit(False, "value")
                for item in sub_array:
                    # Simple Field (value)
                    value: bool = item.get_bool()
                    write_buffer.write_bit(value, "value")
        else:
            # Padding and packing of sub-register values is the codec's job, so it also decides
            # how many bytes the request occupies. A string's declared length sizes its
            # elements; 1 leaves every other data type unchanged.
            length = ModbusRegisterCodec.length_in_bytes(
                tag.data_type, tag.quantity, tag.string_length
            )
            write_buffer = WriteBufferByteBased(length, buffer_byte_order)
            ModbusRegisterCodec.serialize(
                write_buffer,
                values,
                tag.data_type,
                tag.quantity,
                buffer_byte_order is ByteOrder.BIG_ENDIAN,
                tag.string_length,
                buffer_byte_order,
            )
        return list(write_buffer.get_bytes().tobytes())
