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


@dataclass
class UmasProtocol(Plc4xBaseProtocol):
    unit_identifier: int = 1
    messages: Dict[int, Tuple[int, Future]] = field(default_factory=lambda: {})
    _transaction_generator: AtomicInteger = field(
        default_factory=lambda: AtomicInteger()
    )

    def data_received(self, data):
        """Unpack the adu and return the pdu"""
        read_buffer = ReadBufferByteBased(
            bytearray(data), byte_order=ByteOrder.BIG_ENDIAN
        )
        adu: ModbusTcpADU = ModbusTcpADU.static_parse(read_buffer)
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
