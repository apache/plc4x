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

import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.messages.PlcWriteResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.values.PlcINT;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.TimeUnit;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * A direct address names the type of what lies there: with a selection the type of each element
 * (0x4040/0x80[0..3]:INT), which no table needs to hold, and it may name a type of the device's
 * table that is no struct, such as an enum.
 */
class AdsDirectAddressTest {

    private static final int INTS = 0x80;
    private static final int STRINGS = 0xa0;

    private static void putInts(FakeAdsDevice device) {
        for (int i = 0; i < 4; i++) {
            ByteBuffer.wrap(device.memory, INTS + 2 * i, 2).order(ByteOrder.LITTLE_ENDIAN).putShort((short) (10 * (i + 1)));
        }
        byte[] first = "ONE".getBytes(StandardCharsets.US_ASCII);
        byte[] second = "TWO".getBytes(StandardCharsets.US_ASCII);
        System.arraycopy(first, 0, device.memory, STRINGS, first.length);
        System.arraycopy(second, 0, device.memory, STRINGS + 6, second.length);
    }

    private static short intAt(FakeAdsDevice device, int offset) {
        return ByteBuffer.wrap(device.memory, offset, 2).order(ByteOrder.LITTLE_ENDIAN).getShort();
    }

    private static List<Integer> integers(PlcValue list) {
        return list.getList().stream().map(PlcValue::getInteger).toList();
    }

    @Test
    void aSelectionIsReadAndWrittenWithoutTables() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(
                 AdsTableReloadTest.URL + "&load-symbol-and-data-type-tables=false");
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            putInts(device);
            connection.connect();
            assertSelectionIsReadAndWritten(connection, device);
        }
    }

    /** With the tables loaded, and INT in them, as a TwinCAT 3 device uploads it. */
    @Test
    void aSelectionIsReadAndWrittenWithTables() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            device.dataTypes = FakeAdsDevice.withAppInfo(List.of(scalar("INT", 2)));
            device.symbols = FakeAdsDevice.withAppInfoSymbol(List.of());
            putInts(device);
            connection.connect();
            assertSelectionIsReadAndWritten(connection, device);
        }
    }

    private static void assertSelectionIsReadAndWritten(PlcConnection connection, FakeAdsDevice device) throws Exception {
        PlcReadResponse single = connection.readRequestBuilder()
            .addTagAddress("ints", "0x4040/0x80[0..3]:INT")
            .build().execute().get(5, TimeUnit.SECONDS);
        assertEquals(PlcResponseCode.OK, single.getResponseCode("ints"));
        assertEquals(List.of(10, 20, 30, 40), integers(single.getPlcValue("ints")));

        PlcReadResponse several = connection.readRequestBuilder()
            .addTagAddress("ints", "0x4040/0x80[1..2]:INT")
            .addTagAddress("strings", "0x4040/0xa0[0..1]:STRING(5)")
            .build().execute().get(5, TimeUnit.SECONDS);
        assertEquals(PlcResponseCode.OK, several.getResponseCode("ints"));
        assertEquals(List.of(20, 30), integers(several.getPlcValue("ints")));
        assertEquals(PlcResponseCode.OK, several.getResponseCode("strings"));
        assertEquals(List.of("ONE", "TWO"),
            several.getPlcValue("strings").getList().stream().map(PlcValue::getString).toList());

        PlcWriteResponse write = connection.writeRequestBuilder()
            .addTagAddress("ints", "0x4040/0x80[1..2]:INT", (short) -2, (short) -3)
            .build().execute().get(5, TimeUnit.SECONDS);
        assertEquals(PlcResponseCode.OK, write.getResponseCode("ints"));
        assertEquals(List.of(10, -2, -3, 40),
            List.of((int) intAt(device, INTS), (int) intAt(device, INTS + 2), (int) intAt(device, INTS + 4),
                (int) intAt(device, INTS + 6)));
    }

    /** An enum of the device's table, named by a direct address, is its base type's value. */
    @Test
    void anEnumOfTheTableIsReadAndWritten() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            device.dataTypes = FakeAdsDevice.withAppInfo(List.of(
                scalar("INT", 2),
                entry("E_MODE", "INT", 2, 0, AdsDatatypeId.ADST_INT16, false, List.of(), List.of())));
            device.symbols = FakeAdsDevice.withAppInfoSymbol(List.of());
            putInts(device);
            connection.connect();

            PlcReadResponse read = connection.readRequestBuilder()
                .addTagAddress("mode", "0x4040/0x82:E_MODE")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, read.getResponseCode("mode"));
            assertEquals(20, read.getPlcValue("mode").getInteger());

            PlcWriteResponse write = connection.writeRequestBuilder()
                .addTagAddress("mode", "0x4040/0x82:E_MODE", new PlcINT((short) 7))
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, write.getResponseCode("mode"));
            assertEquals(7, intAt(device, INTS + 2));
        }
    }
}
