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
package org.apache.plc4x.java.ads;

import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * An AMS router that cannot deliver a request, e.g. to a target port nobody listens on, answers it
 * with the request's invoke id and an AMS error code instead of an ADS response (GH-2758). That
 * code is what tells a user what is wrong, so it has to reach them.
 */
class AdsAmsErrorTest {

    @ParameterizedTest
    @CsvSource({
        "6, AMS error TARGET_PORT_NOT_FOUND (0x6)",
        "1048575, AMS error code PLC4X does not know",
    })
    void anAmsErrorAnswerReportsItsCode(long errorCode, String expectedMessage) throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection("ads:test://localhost"
            + "?target-ams-net-id=192.0.2.1.1.1&target-ams-port=852"
            + "&source-ams-net-id=192.0.2.2.1.1&source-ams-port=65534"
            + "&load-symbol-and-data-type-tables=false&allow-unsupported-transport=true")) {
            connection.connect();
            TestTransportInstance transport = (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance();

            CompletableFuture<?> ping = connection.ping();
            // The ping is a ReadDeviceInfo request: the AMS/TCP header and the AMS header, no data.
            ByteBuffer request = ByteBuffer.wrap(transport.waitForWrittenData(38, 5000)).order(ByteOrder.LITTLE_ENDIAN);
            ByteBuffer answer = ByteBuffer.allocate(38).order(ByteOrder.LITTLE_ENDIAN);
            answer.putShort((short) 0).putInt(32);
            answer.put(request.array(), 14, 8);    // target: the request's source net id and port
            answer.put(request.array(), 6, 8);     // source: the request's target net id and port
            answer.putShort(request.getShort(22)); // the request's command id
            answer.putShort((short) 0x0005);       // state flags: ADS command, response
            answer.putInt(0);                      // no data
            answer.putInt((int) errorCode);
            answer.putInt(request.getInt(34));     // the request's invoke id
            transport.injectTestData(answer.array());

            ExecutionException failure = assertThrows(ExecutionException.class, () -> ping.get(5, TimeUnit.SECONDS));
            String message = String.valueOf(failure.getCause().getMessage());
            assertTrue(message.contains(expectedMessage), message);
        }
    }
}
