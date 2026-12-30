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

import org.apache.plc4x.java.ads.readwrite.AdsAddDeviceNotificationRequest;
import org.apache.plc4x.java.ads.readwrite.AdsReadWriteRequest;
import org.apache.plc4x.java.ads.readwrite.ReservedIndexGroups;
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcBrowseItem;
import org.apache.plc4x.java.api.messages.PlcBrowseResponse;
import org.apache.plc4x.java.api.messages.PlcReadRequest;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.messages.PlcSubscriptionEvent;
import org.apache.plc4x.java.api.messages.PlcSubscriptionResponse;
import org.apache.plc4x.java.api.messages.PlcWriteResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.TimeUnit;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * TwinCAT 2 names a global variable with a leading dot and no list name ({@code .ISAYAC}), where
 * TwinCAT 3 names the list ({@code GVL.counter}). Such an address was refused as invalid before a
 * request was sent. These tests connect to a device that answers with the tables a TwinCAT 2
 * runtime uploaded ({@link TwinCat2Tables}) and read, write, subscribe to and browse its globals.
 */
class AdsTwinCat2GlobalsTest {

    /** Where the device keeps the elements of .CURRENTPASSWORDS, ARRAY [0..7] OF STRING(20). */
    private static final int PASSWORDS = 0x116;
    private static final int PASSWORD_SIZE = 21;

    private static void declareRecordedTables(FakeAdsDevice device) {
        device.majorVersion = 2;
        device.recordedTableSizes = TwinCat2Tables.SIZES;
        device.recordedDataTypeTable = TwinCat2Tables.DATA_TYPES;
        device.recordedSymbolTable = TwinCat2Tables.SYMBOLS;
    }

    private static void putInt16(FakeAdsDevice device, int offset, int value) {
        ByteBuffer.wrap(device.memory, offset, 2).order(ByteOrder.LITTLE_ENDIAN).putShort((short) value);
    }

    private static void putString(FakeAdsDevice device, int offset, String value) {
        byte[] bytes = value.getBytes(StandardCharsets.US_ASCII);
        System.arraycopy(bytes, 0, device.memory, offset, bytes.length);
        device.memory[offset + bytes.length] = 0;
    }

    private static String stringAt(FakeAdsDevice device, int offset) {
        int end = offset;
        while (device.memory[end] != 0) {
            end++;
        }
        return new String(device.memory, offset, end - offset, StandardCharsets.US_ASCII);
    }

    @Test
    void readsGlobalsByTheirLeadingDot() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareRecordedTables(device);
            putInt16(device, 0x3e, -1234);
            ByteBuffer.wrap(device.memory, 0x40, 4).order(ByteOrder.LITTLE_ENDIAN).putFloat(1.5f);
            device.memory[0x3c] = 1;
            putString(device, 0xbf, "OPERATOR");
            putString(device, PASSWORDS + PASSWORD_SIZE, "FIRST");
            putString(device, PASSWORDS + 2 * PASSWORD_SIZE, "SECOND");
            connection.connect();

            // One tag: a read of its own.
            PlcReadResponse single = connection.readRequestBuilder()
                .addTagAddress("int", ".ISAYAC")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, single.getResponseCode("int"));
            assertEquals(-1234, (int) single.getShort("int"));

            // Several: one sum read.
            PlcReadResponse response = connection.readRequestBuilder()
                .addTagAddress("int", ".ISAYAC")
                .addTagAddress("real", ".RSAYAC")
                .addTagAddress("bool", ".BBOOL7001")
                .addTagAddress("string", ".CURRENTUSERNAME")
                .addTagAddress("element", ".CURRENTPASSWORDS[1]")
                .addTagAddress("range", ".CURRENTPASSWORDS[1..2]")
                .addTagAddress("whole", ".CURRENTPASSWORDS")
                // Lower and mixed case, which the upper-cased tables do not hold.
                .addTagAddress("lowerCase", ".iSayac")
                .addTagAddress("lowerCaseElement", ".currentPasswords[2]")
                .build().execute().get(5, TimeUnit.SECONDS);
            for (String tagName : response.getTagNames()) {
                assertEquals(PlcResponseCode.OK, response.getResponseCode(tagName), tagName);
            }
            assertEquals(-1234, (int) response.getShort("int"));
            assertEquals(1.5f, response.getFloat("real"));
            assertTrue(response.getBoolean("bool"));
            assertEquals("OPERATOR", response.getString("string"));
            assertEquals("FIRST", response.getString("element"));
            assertEquals(List.of("FIRST", "SECOND"), strings(response.getPlcValue("range").getList()));
            List<String> whole = strings(response.getPlcValue("whole").getList());
            assertEquals(8, whole.size());
            assertEquals(List.of("", "FIRST", "SECOND"), whole.subList(0, 3));
            assertEquals(-1234, (int) response.getShort("lowerCase"));
            assertEquals("SECOND", response.getString("lowerCaseElement"));
        }
    }

    @Test
    void writesGlobalsByTheirLeadingDot() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareRecordedTables(device);
            connection.connect();

            PlcWriteResponse int16 = connection.writeRequestBuilder()
                .addTagAddress("int", ".ISAYAC", (short) 4711)
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, int16.getResponseCode("int"));
            assertEquals(4711, ByteBuffer.wrap(device.memory, 0x3e, 2).order(ByteOrder.LITTLE_ENDIAN).getShort());

            PlcWriteResponse element = connection.writeRequestBuilder()
                .addTagAddress("element", ".CURRENTPASSWORDS[3]", "THIRD")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, element.getResponseCode("element"));
            assertEquals("THIRD", stringAt(device, PASSWORDS + 3 * PASSWORD_SIZE));
            // Its neighbours are left as they were.
            assertEquals(0, device.memory[PASSWORDS + 2 * PASSWORD_SIZE]);
            assertEquals(0, device.memory[PASSWORDS + 4 * PASSWORD_SIZE]);
        }
    }

    /** A range of elements, written on its own (a write) and with another tag (a sum write). */
    @Test
    void writesARangeOfElementsOfAGlobal() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareRecordedTables(device);
            connection.connect();

            PlcWriteResponse single = connection.writeRequestBuilder()
                .addTagAddress("range", ".CURRENTPASSWORDS[1..2]", "FIRST", "SECOND")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, single.getResponseCode("range"));

            PlcWriteResponse several = connection.writeRequestBuilder()
                .addTagAddress("range", ".CURRENTPASSWORDS[5..6]", "FIFTH", "SIXTH")
                .addTagAddress("int", ".ISAYAC", (short) -7)
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, several.getResponseCode("range"));
            assertEquals(PlcResponseCode.OK, several.getResponseCode("int"));
            assertTrue(device.requests.stream().anyMatch(r -> r instanceof AdsReadWriteRequest rw
                && rw.getIndexGroup() == ReservedIndexGroups.ADSIGRP_MULTIPLE_WRITE.getValue()));

            List<String> passwords = new ArrayList<>();
            for (int i = 0; i < 8; i++) {
                passwords.add(stringAt(device, PASSWORDS + i * PASSWORD_SIZE));
            }
            assertEquals(List.of("", "FIRST", "SECOND", "", "", "FIFTH", "SIXTH", ""), passwords);
            assertEquals(-7, ByteBuffer.wrap(device.memory, 0x3e, 2).order(ByteOrder.LITTLE_ENDIAN).getShort());

            // What was written reads back the same.
            PlcReadResponse read = connection.readRequestBuilder()
                .addTagAddress("range", ".CURRENTPASSWORDS[5..6]")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(List.of("FIFTH", "SIXTH"), strings(read.getPlcValue("range").getList()));
        }
    }

    @Test
    void subscribesToGlobalsByTheirLeadingDot() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareRecordedTables(device);
            connection.connect();
            device.requests.clear();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("int", ".ISAYAC")
                .addChangeOfStateTagAddress("string", ".CURRENTUSERNAME")
                .addChangeOfStateTagAddress("lowerCase", ".rSayac")
                .addChangeOfStateTagAddress("element", ".CURRENTPASSWORDS[1]")
                .addChangeOfStateTagAddress("range", ".currentPasswords[1..2]")
                .build().execute().get(5, TimeUnit.SECONDS);
            for (String tagName : response.getTagNames()) {
                assertEquals(PlcResponseCode.OK, response.getResponseCode(tagName), tagName);
            }
            List<String> watched = device.requests.stream()
                .filter(AdsAddDeviceNotificationRequest.class::isInstance)
                .map(AdsAddDeviceNotificationRequest.class::cast)
                .map(r -> Long.toHexString(r.getIndexGroup()) + "/" + Long.toHexString(r.getIndexOffset())
                    + ":" + r.getLength())
                .toList();
            assertEquals(List.of("4040/3e:2", "4040/bf:41", "4040/40:4", "4040/12b:21", "4040/12b:42"), watched);

            putString(device, PASSWORDS + PASSWORD_SIZE, "FIRST");
            putString(device, PASSWORDS + 2 * PASSWORD_SIZE, "SECOND");
            Map<String, PlcValue> values = new ConcurrentHashMap<>();
            for (String tagName : List.of("element", "range")) {
                response.getSubscriptionHandle(tagName).register((PlcSubscriptionEvent event) ->
                    event.getTagNames().forEach(name -> values.put(name, event.getPlcValue(name))));
            }
            device.notifyValues();
            AdsTableReloadTest.settle(values::size, 2);
            assertEquals("FIRST", values.get("element").getString());
            assertEquals(List.of("FIRST", "SECOND"), strings(values.get("range").getList()));
        }
    }

    /**
     * Every address a browse lists - globals, members of the program's function block, the array -
     * is one the driver reads again.
     */
    @Test
    void everyBrowsedAddressCanBeRead() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareRecordedTables(device);
            connection.connect();

            PlcBrowseResponse browse = connection.browseRequestBuilder().addQuery("all", "*").build()
                .execute().get(5, TimeUnit.SECONDS);
            List<String> addresses = new ArrayList<>();
            collectAddresses(browse.getValues("all"), addresses);
            assertTrue(addresses.containsAll(List.of(".ISAYAC", ".CURRENTPASSWORDS", "MAIN.TN_SAYAC.Q")),
                addresses.toString());
            assertTrue(browse.getValues("all").stream().anyMatch(item -> item.getName().equals(".ISAYAC")));

            PlcReadRequest.Builder builder = connection.readRequestBuilder();
            for (String address : addresses) {
                builder.addTagAddress(address, address);
            }
            PlcReadResponse response = builder.build().execute().get(5, TimeUnit.SECONDS);
            for (String address : addresses) {
                assertEquals(PlcResponseCode.OK, response.getResponseCode(address), address);
            }
        }
    }

    private static void collectAddresses(Collection<PlcBrowseItem> items, List<String> addresses) {
        for (PlcBrowseItem item : items) {
            addresses.add(item.getTag().getAddressString());
            collectAddresses(item.getChildren().values(), addresses);
        }
    }

    /** A global struct or function block instance: its members follow the leading dot. */
    @Test
    void readsAndSubscribesToMembersOfAGlobalStruct() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            device.majorVersion = 2;
            device.dataTypes = List.of(struct("ST_PAIR", 4,
                List.of(field("A", "INT16", 0, 2), field("B", "INT16", 2, 2))));
            device.symbols = List.of(symbol(".PAIR", "ST_PAIR", 0x4040, 0x20, 4));
            putInt16(device, 0x22, 321);
            connection.connect();

            PlcReadResponse read = connection.readRequestBuilder()
                .addTagAddress("member", ".PAIR.B")
                .addTagAddress("lowerCase", ".pair.b")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, read.getResponseCode("member"));
            assertEquals(321, (int) read.getShort("member"));
            assertEquals(321, (int) read.getShort("lowerCase"));

            device.requests.clear();
            PlcSubscriptionResponse subscription = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("member", ".PAIR.B")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, subscription.getResponseCode("member"));
            AdsAddDeviceNotificationRequest add = device.requests.stream()
                .filter(AdsAddDeviceNotificationRequest.class::isInstance)
                .map(AdsAddDeviceNotificationRequest.class::cast)
                .findFirst().orElseThrow();
            assertEquals(0x22, add.getIndexOffset());
            assertEquals(2, add.getLength());
        }
    }

    /**
     * Without the tables nothing says where a global lies or what type it has: it is refused at
     * once, as a read refuses it, and no name is looked up on the device.
     */
    @Test
    void withoutTablesAGlobalIsRefusedAtOnce() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(
                 AdsTableReloadTest.URL + "&load-symbol-and-data-type-tables=false");
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            device.majorVersion = 2;
            connection.connect();

            PlcSubscriptionResponse subscription = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("int", ".ISAYAC")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.INVALID_ADDRESS, subscription.getResponseCode("int"));
            PlcReadResponse read = connection.readRequestBuilder()
                .addTagAddress("int", ".ISAYAC")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.INVALID_ADDRESS, read.getResponseCode("int"));
            assertTrue(device.requests.stream().noneMatch(AdsReadWriteRequest.class::isInstance));
        }
    }

    private static List<String> strings(List<? extends PlcValue> values) {
        return values.stream().map(PlcValue::getString).toList();
    }
}
