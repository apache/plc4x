/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.modbus.tcp;

import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;

/**
 * GH-2837: a 32-bit value whose least significant register comes first, each register big endian
 * inside ("CDAB"), is what LITTLE_ENDIAN_BYTE_SWAP reads. The registers are the ones from the
 * report: 55121 (0xD751) then 21 (0x0015), which make 21 * 65536 + 55121 = 1431377.
 */
class ModbusTcpRegisterOrderTest {

    /** FC 0x03 answer: byte count 4, then the registers 0xD751 and 0x0015. */
    private static final byte[] TWO_REGISTERS = {0x03, 0x04, (byte) 0xD7, 0x51, 0x00, 0x15};

    private FakeModbusTcpServer server;

    @AfterEach
    void tearDown() throws Exception {
        if (server != null) {
            server.close();
        }
    }

    private long readUdint(String address) throws Exception {
        try (PlcConnection connection = server.connect(1)) {
            PlcReadResponse response = connection.readRequestBuilder()
                .addTagAddress("energy", address)
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("energy"));
            return response.getLong("energy");
        }
    }

    @Test
    void leastSignificantRegisterFirstIsReadWithLittleEndianByteSwap() throws Exception {
        server = new FakeModbusTcpServer(request -> List.of(request.answer(request.unitId(), TWO_REGISTERS)));
        assertEquals(1431377L, readUdint("holding-register:29:UDINT{byte-order: 'LITTLE_ENDIAN_BYTE_SWAP'}"));
    }

    @Test
    void littleEndianAlsoReversesTheBytesInsideEachRegister() throws Exception {
        // LITTLE_ENDIAN reads the four bytes in reverse: 0x15 0x00 0x51 0xD7.
        server = new FakeModbusTcpServer(request -> List.of(request.answer(request.unitId(), TWO_REGISTERS)));
        assertEquals(0x150051D7L, readUdint("holding-register:29:UDINT{byte-order: 'LITTLE_ENDIAN'}"));
    }
}
