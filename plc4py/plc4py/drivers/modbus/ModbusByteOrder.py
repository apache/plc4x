#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with the work for additional information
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
The register payload layout of the Modbus driver, as plc4j and plc4go lay it out.

Nothing in the protocol announces the layout a device uses, so it is configured for the
whole connection (the default-payload-byte-order option) or for a single tag (a byte-order
in the tag's address). The wire bytes of a value whose big-endian bytes are 1, 2, ...:

+-----------------------------+---------+-------------+--------------------+
| mode                        | 16 bit  | 32 bit      | 64 bit               |
+=============================+=========+=============+====================+
| BIG_ENDIAN                  | 1,2     | 1,2,3,4     | 1,2,3,4,5,6,7,8      |
+-----------------------------+---------+-------------+--------------------+
| LITTLE_ENDIAN               | 2,1     | 4,3,2,1     | 8,7,6,5,4,3,2,1      |
+-----------------------------+---------+-------------+--------------------+
| BIG_ENDIAN_BYTE_SWAP        | 2,1     | 2,1,4,3     | 2,1,4,3,6,5,8,7      |
+-----------------------------+---------+-------------+--------------------+
| LITTLE_ENDIAN_BYTE_SWAP     | 1,2     | 3,4,1,2     | 7,8,5,6,3,4,1,2      |
+-----------------------------+---------+-------------+--------------------+

The two byte-swap modes differ from their plain counterparts only in that the two bytes of
every register are exchanged, so the driver exchanges those bytes on the raw payload once
per direction and treats the rest as plain big- or little-endian (plc4j
ModbusTcpConnection.toPlcValue/fromPlcValue, plc4go ByteOrder). Each layout is its own
inverse, so the same operation works on the read and on the write path. The layouts above
are the ones plc4j's ModbusTcpByteOrderWireTest and plc4go's RegisterCodec_test.go pin.
"""

from plc4py.utils.GenericTypes import ByteOrder


def is_byte_swapped(byte_order: ByteOrder) -> bool:
    """Whether the two bytes of every register of the payload are exchanged."""
    return byte_order in (
        ByteOrder.BIG_ENDIAN_BYTE_SWAP,
        ByteOrder.LITTLE_ENDIAN_BYTE_SWAP,
    )


def to_plain_order(byte_order: ByteOrder) -> ByteOrder:
    """
    The plain big- or little-endian order the codec is told once the register bytes of a
    byte-swap mode have been exchanged: BIG_ENDIAN_BYTE_SWAP is read and written as
    big-endian, LITTLE_ENDIAN_BYTE_SWAP as little-endian (plc4j's bigEndian flag).
    """
    if byte_order in (ByteOrder.LITTLE_ENDIAN, ByteOrder.LITTLE_ENDIAN_BYTE_SWAP):
        return ByteOrder.LITTLE_ENDIAN
    return ByteOrder.BIG_ENDIAN


def byte_swap(payload: bytes) -> bytes:
    """
    Exchanges the two bytes of every register. A trailing odd byte is not part of a whole
    register and stays where it is (plc4j ModbusTcpConnection.byteSwap).
    """
    result = bytearray(payload)
    for i in range(0, len(result) - 1, 2):
        result[i], result[i + 1] = result[i + 1], result[i]
    return bytes(result)


def effective_byte_order(tag, default: ByteOrder) -> ByteOrder:
    """
    The byte order named in the tag's address wins over the connection default (plc4j
    ModbusTcpConnection.getEffectiveByteOrder).
    """
    return tag.byte_order if tag.byte_order is not None else default
