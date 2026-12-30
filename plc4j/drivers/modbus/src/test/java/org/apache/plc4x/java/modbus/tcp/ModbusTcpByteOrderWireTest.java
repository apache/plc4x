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
import org.apache.plc4x.java.api.messages.PlcWriteResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.Arguments;
import org.junit.jupiter.params.provider.MethodSource;

import java.util.Arrays;
import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.*;

/**
 * Pins down the register layout of every byte-order value for 32- and 64-bit integers and floats,
 * on the read and on the write path, as the table on the Modbus protocol page describes it
 * (plc4go: RegisterCodec_test.go). The 32-bit value has the bytes 1, 2, 3, 4, the 64-bit value the
 * bytes 1 to 8, most significant first.
 */
class ModbusTcpByteOrderWireTest {

    private static final int INT_32 = 0x01020304;
    private static final long INT_64 = 0x0102030405060708L;

    private FakeModbusTcpServer server;

    @AfterEach
    void tearDown() throws Exception {
        if (server != null) {
            server.close();
        }
    }

    static Stream<Arguments> layouts() {
        return Stream.of(
            Arguments.of("BIG_ENDIAN", bytes(1, 2, 3, 4), bytes(1, 2, 3, 4, 5, 6, 7, 8)),
            Arguments.of("LITTLE_ENDIAN", bytes(4, 3, 2, 1), bytes(8, 7, 6, 5, 4, 3, 2, 1)),
            Arguments.of("BIG_ENDIAN_BYTE_SWAP", bytes(2, 1, 4, 3), bytes(2, 1, 4, 3, 6, 5, 8, 7)),
            Arguments.of("LITTLE_ENDIAN_BYTE_SWAP", bytes(3, 4, 1, 2), bytes(7, 8, 5, 6, 3, 4, 1, 2)));
    }

    @ParameterizedTest(name = "{0}")
    @MethodSource("layouts")
    void readsEachLayout(String byteOrder, byte[] wire32, byte[] wire64) throws Exception {
        assertEquals(INT_32, read("DINT", byteOrder, wire32).getInteger("value"));
        assertEquals(Float.intBitsToFloat(INT_32), read("REAL", byteOrder, wire32).getFloat("value"));
        assertEquals(INT_64, read("LINT", byteOrder, wire64).getLong("value"));
        assertEquals(Double.longBitsToDouble(INT_64), read("LREAL", byteOrder, wire64).getDouble("value"));
    }

    @ParameterizedTest(name = "{0}")
    @MethodSource("layouts")
    void writesEachLayout(String byteOrder, byte[] wire32, byte[] wire64) throws Exception {
        assertArrayEquals(wire32, written("DINT", byteOrder, INT_32));
        assertArrayEquals(wire32, written("REAL", byteOrder, Float.intBitsToFloat(INT_32)));
        assertArrayEquals(wire64, written("LINT", byteOrder, INT_64));
        assertArrayEquals(wire64, written("LREAL", byteOrder, Double.longBitsToDouble(INT_64)));
    }

    /**
     * Reads one value of the given type from holding register 1, answered with the given registers.
     */
    private PlcReadResponse read(String dataType, String byteOrder, byte[] registers) throws Exception {
        byte[] answer = new byte[2 + registers.length];
        answer[0] = 0x03;
        answer[1] = (byte) registers.length;
        System.arraycopy(registers, 0, answer, 2, registers.length);
        restartServer(request -> List.of(request.answer(request.unitId(), answer)));
        try (PlcConnection connection = server.connect(1)) {
            PlcReadResponse response = connection.readRequestBuilder()
                .addTagAddress("value", address(dataType, byteOrder))
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("value"));
            return response;
        }
    }

    /**
     * Writes one value of the given type to holding register 1 and returns the register bytes of
     * the FC 0x10 request (function code, address, quantity and byte count cut off).
     */
    private byte[] written(String dataType, String byteOrder, Object value) throws Exception {
        // FC 0x10 is acknowledged with its address and quantity.
        restartServer(request -> List.of(request.answer(request.unitId(), Arrays.copyOf(request.pdu(), 5))));
        try (PlcConnection connection = server.connect(1)) {
            PlcWriteResponse response = connection.writeRequestBuilder()
                .addTagAddress("value", address(dataType, byteOrder), value)
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("value"));
        }
        byte[] pdu = server.requests.getFirst().pdu();
        assertEquals(0x10, pdu[0] & 0xFF);
        return Arrays.copyOfRange(pdu, 6, pdu.length);
    }

    private void restartServer(java.util.function.Function<FakeModbusTcpServer.Request, List<byte[]>> responder) throws Exception {
        if (server != null) {
            server.close();
        }
        server = new FakeModbusTcpServer(responder);
    }

    private static String address(String dataType, String byteOrder) {
        return "holding-register:1:" + dataType + "{byte-order: '" + byteOrder + "'}";
    }

    private static byte[] bytes(int... values) {
        byte[] result = new byte[values.length];
        for (int i = 0; i < values.length; i++) {
            result[i] = (byte) values[i];
        }
        return result;
    }
}
