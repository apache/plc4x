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
package org.apache.plc4x.java.s7;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.s7.S7ScriptedConnectionHarness.ScriptedS7Transport;
import org.apache.plc4x.java.s7.readwrite.S7ParameterSetupCommunication;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * What the PLC answers to setup communication decides how the connection splits and paces its
 * requests, so values no device offers must not be taken as they come.
 */
class S7SetupCommunicationTest {

    /**
     * A PDU length of 0 used to be accepted, and every read too big for one PDU was then split
     * into one request per byte, sent one after another.
     */
    @Test
    void aPduLengthBelowWhatAnyDeviceOffersFailsTheConnection() {
        ScriptedS7Transport transport = new ScriptedS7Transport();
        PlcConnectionException e = assertThrows(PlcConnectionException.class, () ->
            S7ScriptedConnectionHarness.newConnectedConnection(transport, new S7ParameterSetupCommunication(8, 8, 0)));
        assertTrue(rootMessage(e).contains("PDU length of 0 bytes"), rootMessage(e));
    }

    @Test
    void theSmallestPduLengthDevicesOfferIsAccepted() throws Exception {
        ScriptedS7Transport transport = new ScriptedS7Transport();
        S7CotpConnection connection = S7ScriptedConnectionHarness.newConnectedConnection(transport,
            new S7ParameterSetupCommunication(1, 1, 240));
        assertTrue(connection.isConnected());
        connection.close();
    }

    /**
     * A PLC that offers no parallel jobs used to fail the connection: the request limit cannot be
     * zero. It still answers one request at a time.
     */
    @Test
    void aPlcOfferingNoParallelJobsStillAnswersOneRequestAtATime() throws Exception {
        ScriptedS7Transport transport = new ScriptedS7Transport();
        S7CotpConnection connection = S7ScriptedConnectionHarness.newConnectedConnection(transport,
            new S7ParameterSetupCommunication(0, 0, 240));
        transport.resetCounters();

        byte[] db = new byte[16];
        db[2] = 0x12;
        db[3] = 0x34;
        CompletableFuture<? extends PlcReadResponse> future = connection.readRequestBuilder()
            .addTagAddress("value", "%DB1:2:INT")
            .build()
            .execute();
        List<byte[]> requests = new ArrayList<>();
        S7ScriptedConnectionHarness.answerReadsFromDataBlock(transport, future, db, requests, -1);

        PlcReadResponse response = future.get(5, TimeUnit.SECONDS);
        connection.close();
        assertEquals(PlcResponseCode.OK, response.getResponseCode("value"));
        assertEquals(0x1234, response.getPlcValue("value").getInt());
    }

    private static String rootMessage(Throwable t) {
        StringBuilder messages = new StringBuilder();
        for (Throwable cause = t; cause != null; cause = cause.getCause()) {
            messages.append(cause.getMessage()).append(" / ");
        }
        return messages.toString();
    }
}
