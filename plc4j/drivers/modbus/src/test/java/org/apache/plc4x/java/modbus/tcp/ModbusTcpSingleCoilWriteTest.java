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
import org.apache.plc4x.java.api.messages.PlcWriteResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.util.Arrays;
import java.util.List;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;

/**
 * GH-2878: with the single-coil-write option a write of exactly one coil goes out as FC 0x05
 * (write single coil), for devices that do not implement FC 0x0F. Without it, and for a write of
 * several coils, FC 0x0F is used as before.
 */
class ModbusTcpSingleCoilWriteTest {

    private FakeModbusTcpServer server;

    @AfterEach
    void tearDown() throws Exception {
        if (server != null) {
            server.close();
        }
    }

    /**
     * Answers FC 0x05 with the echo of the request and FC 0x0F with its address and quantity, as a
     * device that executed the write does.
     */
    private static List<byte[]> acknowledge(FakeModbusTcpServer.Request request) {
        byte[] pdu = request.functionCode() == 0x0F ? Arrays.copyOf(request.pdu(), 5) : request.pdu();
        return List.of(request.answer(request.unitId(), pdu));
    }

    private PlcWriteResponse write(PlcConnection connection, String address, Object... values) throws Exception {
        return connection.writeRequestBuilder()
            .addTagAddress("value", address, values)
            .build().execute().get(5, TimeUnit.SECONDS);
    }

    @Test
    void oneCoilIsWrittenWithFc0FByDefault() throws Exception {
        server = new FakeModbusTcpServer(ModbusTcpSingleCoilWriteTest::acknowledge);
        try (PlcConnection connection = server.connect(1)) {
            PlcWriteResponse response = write(connection, "coil:3", true);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("value"));
            assertArrayEquals(new byte[]{0x0F, 0x00, 0x02, 0x00, 0x01, 0x01, 0x01},
                server.requests.getFirst().pdu());
        }
    }

    @Test
    void oneCoilIsWrittenWithFc05WhenTheOptionIsSet() throws Exception {
        server = new FakeModbusTcpServer(ModbusTcpSingleCoilWriteTest::acknowledge);
        try (PlcConnection connection = server.connect("single-coil-write=true")) {
            assertEquals(PlcResponseCode.OK, write(connection, "coil:3", true).getResponseCode("value"));
            assertEquals(PlcResponseCode.OK, write(connection, "coil:4", false).getResponseCode("value"));
            assertArrayEquals(new byte[]{0x05, 0x00, 0x02, (byte) 0xFF, 0x00}, server.requests.get(0).pdu());
            assertArrayEquals(new byte[]{0x05, 0x00, 0x03, 0x00, 0x00}, server.requests.get(1).pdu());
        }
    }

    @Test
    void severalCoilsAreStillWrittenWithFc0FWhenTheOptionIsSet() throws Exception {
        server = new FakeModbusTcpServer(ModbusTcpSingleCoilWriteTest::acknowledge);
        try (PlcConnection connection = server.connect("single-coil-write=true")) {
            PlcWriteResponse response = write(connection, "coil:3[0..2]", true, false, true);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("value"));
            assertEquals(0x0F, server.requests.getFirst().functionCode());
        }
    }

    @Test
    void fc05EchoOfAnotherValueIsReportedAsRemoteError() throws Exception {
        // The device echoes OFF for a request to switch the coil ON.
        server = new FakeModbusTcpServer(request -> List.of(request.answer(request.unitId(),
            new byte[]{0x05, request.pdu()[1], request.pdu()[2], 0x00, 0x00})));
        try (PlcConnection connection = server.connect("single-coil-write=true")) {
            PlcWriteResponse response = write(connection, "coil:3", true);
            assertEquals(PlcResponseCode.REMOTE_ERROR, response.getResponseCode("value"));
        }
    }

    @Test
    void fc05AnswerToAnFc0FRequestIsReportedAsRemoteError() throws Exception {
        // Without the option the request is FC 0x0F; an FC 0x05 answer does not acknowledge it.
        server = new FakeModbusTcpServer(request -> List.of(request.answer(request.unitId(),
            new byte[]{0x05, 0x00, 0x02, (byte) 0xFF, 0x00})));
        try (PlcConnection connection = server.connect(1)) {
            PlcWriteResponse response = write(connection, "coil:3", true);
            assertEquals(PlcResponseCode.REMOTE_ERROR, response.getResponseCode("value"));
        }
    }
}
