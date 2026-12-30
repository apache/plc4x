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
import logging
from asyncio import Future
from dataclasses import dataclass, field
from typing import Awaitable, Dict, Tuple

from plc4py.api.exceptions.exceptions import PlcRuntimeException
from plc4py.protocols.umas.readwrite.ModbusPDU import ModbusPDU
from plc4py.protocols.umas.readwrite.ModbusTcpADU import ModbusTcpADU
from plc4py.protocols.umas.readwrite.UmasPDU import UmasPDU, UmasPDUBuilder
from plc4py.protocols.umas.readwrite.UmasPDUItem import UmasPDUItem
from plc4py.spi.generation.ReadBuffer import ReadBufferByteBased
from plc4py.spi.generation.WriteBuffer import WriteBufferByteBased
from plc4py.spi.Plc4xBaseProtocol import Plc4xBaseProtocol
from plc4py.utils.GenericTypes import AtomicInteger, ByteOrder

# The part of the MBAP header a frame's size is read from: transaction identifier (2),
# protocol identifier (2) and length (2). The length counts everything after it.
MBAP_HEADER_BYTES = 6
# The smallest length a frame can carry: the unit identifier and a function code.
MBAP_MINIMUM_LENGTH = 2


@dataclass
class UmasProtocol(Plc4xBaseProtocol):
    unit_identifier: int = 1
    messages: Dict[int, Tuple[int, Future]] = field(default_factory=lambda: {})
    _transaction_generator: AtomicInteger = field(
        default_factory=lambda: AtomicInteger()
    )

    # Bytes received but not yet part of a whole frame: TCP delivers a stream, so one
    # segment may end inside a frame or hold several.
    _received: bytearray = field(default_factory=bytearray)

    def data_received(self, data):
        """Splits the received bytes into Modbus/TCP frames and hands each whole frame on.

        The length field of the MBAP header counts the unit identifier and the PDU, so a
        frame is that length plus the six bytes before it. A frame that has not fully
        arrived stays buffered for the next segment. The length field is 16 bits wide,
        so at most one frame of up to 65541 bytes is ever waited for."""
        self._received.extend(data)
        frames = []
        position = 0
        skipped = 0
        while len(self._received) - position >= MBAP_HEADER_BYTES:
            protocol_identifier = int.from_bytes(
                self._received[position + 2 : position + 4], "big"
            )
            length = int.from_bytes(self._received[position + 4 : position + 6], "big")
            if protocol_identifier != 0 or length < MBAP_MINIMUM_LENGTH:
                # The stream has no start marker: the only way back into step is to
                # try the header one byte further on.
                position += 1
                skipped += 1
                continue
            frame_size = MBAP_HEADER_BYTES + length
            if len(self._received) - position < frame_size:
                break
            frames.append(bytes(self._received[position : position + frame_size]))
            position += frame_size
        del self._received[:position]
        if skipped:
            logging.warning(
                "Skipped %d received bytes which are not a Modbus/TCP header", skipped
            )
        for frame in frames:
            self._frame_received(frame)

    def _frame_received(self, frame: bytes) -> None:
        """Unpack the adu of one whole frame and complete the request it answers"""
        transaction_identifier = int.from_bytes(frame[0:2], "big")
        read_buffer = ReadBufferByteBased(
            bytearray(frame), byte_order=ByteOrder.BIG_ENDIAN
        )
        try:
            adu: ModbusTcpADU = ModbusTcpADU.static_parse(read_buffer)
        except Exception as e:
            message = self.messages.pop(transaction_identifier, None)
            if message is not None and not message[1].done():
                message[1].set_exception(e)
            else:
                logging.warning(
                    "Dropping a frame for transaction %d which does not parse: %s",
                    transaction_identifier,
                    e,
                )
            return
        message = self.messages.pop(adu.transaction_identifier, None)
        if message is None:
            # Most likely the answer to a request which timed out before it came.
            logging.warning(
                "Dropping an answer to transaction %d, which is not waited for",
                adu.transaction_identifier,
            )
            return
        umas_request_function_key, message_future = message
        if message_future.done():
            return
        read_buffer = ReadBufferByteBased(
            bytearray(adu.pdu_array), byte_order=ByteOrder.LITTLE_ENDIAN
        )
        try:
            pdu: ModbusPDU = ModbusPDU.static_parse(
                read_buffer,
                umas_request_function_key=umas_request_function_key,
                byte_length=len(adu.pdu_array) - 1,
            )
        except Exception as e:
            # The request fails with the reason now rather than with a timeout later.
            message_future.set_exception(e)
            return
        if isinstance(pdu, UmasPDU):
            message_future.set_result(pdu.item)
        else:
            message_future.set_exception(
                PlcRuntimeException(
                    f"The device answered transaction {adu.transaction_identifier} "
                    f"with a Modbus error: {pdu}"
                )
            )

    def write_wait_for_response(
        self, umas_pdu_item: UmasPDUItem, transport, message_future
    ) -> int:
        """Writes a request to the wire and records its transaction identifier, so that
        its answer completes message_future. Returns the transaction identifier, which
        the caller passes to forget once it stops waiting."""
        pdu = UmasPDUBuilder(umas_pdu_item).build(umas_pdu_item.umas_function_key, 0)

        write_buffer = WriteBufferByteBased(
            pdu.length_in_bytes(), byte_order=ByteOrder.LITTLE_ENDIAN
        )
        pdu.serialize(write_buffer)

        adu = ModbusTcpADU(
            self._transaction_generator.increment(),
            self.unit_identifier,
            write_buffer.get_bytes().tolist(),
        )

        adu_write_buffer = WriteBufferByteBased(
            adu.length_in_bytes(), ByteOrder.BIG_ENDIAN
        )
        adu.serialize(adu_write_buffer)

        self.messages[adu.transaction_identifier] = (
            pdu.umas_request_function_key,
            message_future,
        )
        transport.write(adu_write_buffer.get_bytes())
        return adu.transaction_identifier

    def forget(self, transaction_identifier: int) -> None:
        """Stops waiting for the answer to a transaction, e.g. once it timed out."""
        self.messages.pop(transaction_identifier, None)

    def connection_lost(self, exc) -> None:
        """Fails the requests still waiting: no answer comes over a lost connection."""
        self._received.clear()
        self.close()
        super().connection_lost(exc)

    def close(self):
        """Fails the requests which didn't receive an answer"""
        for key, (_, message_future) in self.messages.items():
            logging.debug("Removing un-replied message with identifier " + str(key))
            if not message_future.done():
                message_future.set_exception(
                    PlcRuntimeException("The UMAS connection was closed")
                )
        self.messages = {}
