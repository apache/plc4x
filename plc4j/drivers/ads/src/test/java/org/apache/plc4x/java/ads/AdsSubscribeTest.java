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

import org.apache.plc4x.java.ads.model.AdsSubscriptionHandle;
import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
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
 * Each tag of a subscription request is answered with its own notification handle: a tag that
 * cannot be subscribed to fails on its own and does not shift the tags after it.
 */
class AdsSubscribeTest {

    @Test
    void aTagThatCannotBeResolvedFailsOnlyItself() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL
                 + "&load-symbol-and-data-type-tables=false");
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            connection.connect();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("first", "0x4040/0:INT")
                .addChangeOfStateTagAddress("missing", "MAIN.missing")
                .addChangeOfStateTagAddress("last", "0x4040/8:DINT")
                .build().execute().get(5, TimeUnit.SECONDS);

            assertEquals(List.of("first", "missing", "last"), List.copyOf(response.getTagNames()));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("first"));
            assertEquals(PlcResponseCode.INVALID_ADDRESS, response.getResponseCode("missing"));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("last"));
            AdsSubscriptionHandle first = (AdsSubscriptionHandle) response.getSubscriptionHandle("first");
            AdsSubscriptionHandle last = (AdsSubscriptionHandle) response.getSubscriptionHandle("last");
            assertEquals("first", first.getTagName());
            assertEquals("last", last.getTagName());
            assertEquals("DINT", last.getAdsDataType().getMainName());
            assertEquals(2, device.notificationsAdded.get());
        }
    }

    /**
     * A direct address is watched and delivered as it is read: a selection as a list of its
     * elements, a type of the table that is no struct (an enum) as its value. A type that is
     * neither a primitive nor in the table fails only its own tag, before anything is sent.
     */
    @Test
    void directAddressesAreDeliveredAsTheyAreRead() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            device.dataTypes = FakeAdsDevice.withAppInfo(List.of(
                scalar("INT", 2),
                entry("E_MODE", "INT", 2, 0, AdsDatatypeId.ADST_INT16, false, List.of(), List.of())));
            device.symbols = FakeAdsDevice.withAppInfoSymbol(List.of());
            for (int i = 0; i < 4; i++) {
                ByteBuffer.wrap(device.memory, 0x80 + 2 * i, 2).order(ByteOrder.LITTLE_ENDIAN).putShort((short) (i + 1));
            }
            connection.connect();
            int added = device.notificationsAdded.get();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("ints", "0x4040/0x80[0..3]:INT")
                .addChangeOfStateTagAddress("mode", "0x4040/0x82:E_MODE")
                .addChangeOfStateTagAddress("unknown", "0x4040/0x80:ST_NOWHERE")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("ints"));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("mode"));
            assertEquals(PlcResponseCode.INTERNAL_ERROR, response.getResponseCode("unknown"));
            assertEquals(added + 2, device.notificationsAdded.get());

            Map<String, PlcValue> values = new ConcurrentHashMap<>();
            for (String tagName : List.of("ints", "mode")) {
                response.getSubscriptionHandle(tagName).register((PlcSubscriptionEvent event) ->
                    event.getTagNames().forEach(name -> {
                        assertEquals(PlcResponseCode.OK, event.getResponseCode(name), name);
                        values.put(name, event.getPlcValue(name));
                    }));
            }
            device.notifyValues();
            AdsTableReloadTest.settle(values::size, 2);
            assertEquals(List.of(1, 2, 3, 4), values.get("ints").getList().stream().map(PlcValue::getInteger).toList());
            assertEquals(2, values.get("mode").getInteger());
        }
    }
}
