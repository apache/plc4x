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
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcSubscriptionEvent;
import org.apache.plc4x.java.api.messages.PlcSubscriptionResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.TimeUnit;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * A subscription to a symbolic address resolves it as a read does: an element or a range of an
 * array is watched where it lies and delivered as a read returns it, and without the tables the
 * address is refused at once, as a read refuses it.
 */
class AdsSymbolicSubscriptionTest {

    /** Where the device keeps MAIN.arr, ARRAY [1..4] OF INT. */
    private static final int ARR = 0x80;

    private static void declareArray(FakeAdsDevice device) {
        device.dataTypes = FakeAdsDevice.withAppInfo(List.of(
            scalar("INT", 2),
            array("ARRAY [1..4] OF INT", "INT", 8, List.of(dim(1, 4)))));
        device.symbols = FakeAdsDevice.withAppInfoSymbol(List.of(
            symbol("MAIN.arr", "ARRAY [1..4] OF INT", FakeAdsDevice.MEMORY_GROUP, ARR, 8)));
        for (int i = 0; i < 4; i++) {
            ByteBuffer.wrap(device.memory, ARR + 2 * i, 2).order(ByteOrder.LITTLE_ENDIAN).putShort((short) (10 * (i + 1)));
        }
    }

    private static List<String> watched(FakeAdsDevice device) {
        return device.requests.stream()
            .filter(AdsAddDeviceNotificationRequest.class::isInstance)
            .map(AdsAddDeviceNotificationRequest.class::cast)
            .map(r -> Long.toHexString(r.getIndexGroup()) + "/" + Long.toHexString(r.getIndexOffset())
                + ":" + r.getLength())
            .toList();
    }

    @Test
    void anElementAndARangeOfAnArrayAreWatchedAndDelivered() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareArray(device);
            connection.connect();
            device.requests.clear();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("element", "MAIN.arr[2]")
                .addChangeOfStateTagAddress("range", "MAIN.arr[2..3]")
                .addChangeOfStateTagAddress("lowerCase", "main.ARR[4]")
                .addChangeOfStateTagAddress("whole", "MAIN.arr")
                .build().execute().get(5, TimeUnit.SECONDS);
            for (String tagName : response.getTagNames()) {
                assertEquals(PlcResponseCode.OK, response.getResponseCode(tagName), tagName);
            }
            assertEquals(List.of("4040/82:2", "4040/82:4", "4040/86:2", "4040/80:8"), watched(device));

            Map<String, PlcValue> values = new ConcurrentHashMap<>();
            for (String tagName : response.getTagNames()) {
                response.getSubscriptionHandle(tagName).register((PlcSubscriptionEvent event) ->
                    event.getTagNames().forEach(name -> {
                        assertEquals(PlcResponseCode.OK, event.getResponseCode(name), name);
                        values.put(name, event.getPlcValue(name));
                    }));
            }
            device.notifyValues();
            AdsTableReloadTest.settle(values::size, 4);

            assertEquals(20, values.get("element").getInteger());
            assertEquals(List.of(20, 30), integers(values.get("range")));
            assertEquals(40, values.get("lowerCase").getInteger());
            assertEquals(List.of(10, 20, 30, 40), integers(values.get("whole")));
        }
    }

    @Test
    void anAddressOutsideTheArrayIsRefusedAsARead() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareArray(device);
            connection.connect();
            device.requests.clear();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("outside", "MAIN.arr[5]")
                .addChangeOfStateTagAddress("member", "MAIN.arr.missing")
                .addChangeOfStateTagAddress("element", "MAIN.arr[1]")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.INVALID_ADDRESS, response.getResponseCode("outside"));
            assertEquals(PlcResponseCode.INVALID_ADDRESS, response.getResponseCode("member"));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("element"));
            assertEquals(List.of("4040/80:2"), watched(device));
        }
    }

    /**
     * Without the tables a symbolic address cannot be resolved, and nothing says what type its
     * value has: it is refused at once, without a request to the device, as a read refuses it. A
     * direct address in the same request is watched.
     */
    @Test
    void withoutTablesASymbolicAddressIsRefusedAtOnce() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(
                 AdsTableReloadTest.URL + "&load-symbol-and-data-type-tables=false");
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            connection.connect();
            device.requests.clear();

            PlcSubscriptionResponse single = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("counter", "MAIN.counter")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.INVALID_ADDRESS, single.getResponseCode("counter"));

            PlcSubscriptionResponse several = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("global", ".ISAYAC")
                .addChangeOfStateTagAddress("element", "MAIN.arr[1]")
                .addChangeOfStateTagAddress("direct", "0x4040/0:INT")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.INVALID_ADDRESS, several.getResponseCode("global"));
            assertEquals(PlcResponseCode.INVALID_ADDRESS, several.getResponseCode("element"));
            assertEquals(PlcResponseCode.OK, several.getResponseCode("direct"));

            assertEquals(List.of(), device.requests.stream().filter(AdsReadWriteRequest.class::isInstance).toList(),
                "no symbol was looked up on the device");
            assertEquals(List.of("4040/0:2"), watched(device));
        }
    }

    private static List<Integer> integers(PlcValue list) {
        return list.getList().stream().map(PlcValue::getInteger).toList();
    }
}
