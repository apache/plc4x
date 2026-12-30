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
import org.apache.plc4x.java.api.messages.PlcBrowseItem;
import org.apache.plc4x.java.api.messages.PlcBrowseResponse;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.function.IntSupplier;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * The connection loads the symbol and data type tables when it connects, and again when the device
 * reports that its program changed: once per change, into tables that replace the old ones, and
 * without subscribing to the versions again.
 */
class AdsTableReloadTest {

    static final String URL = "ads:test://localhost"
        + "?target-ams-net-id=192.0.2.1.1.1&target-ams-port=851"
        + "&source-ams-net-id=192.0.2.2.1.1&source-ams-port=65534"
        + "&allow-unsupported-transport=true";

    /** A device with one INT symbol of the given name. */
    static void declare(FakeAdsDevice device, String symbolName) {
        device.dataTypes = FakeAdsDevice.withAppInfo(List.of(scalar("INT", 2)));
        device.symbols = FakeAdsDevice.withAppInfoSymbol(List.of(symbol(symbolName, "INT", 0x4040, 0, 2)));
    }

    /** Waits until a count reaches a value, then a little longer, so that more would have shown. */
    static void settle(IntSupplier count, int expected) throws InterruptedException {
        long deadline = System.currentTimeMillis() + 5000;
        while (count.getAsInt() < expected && System.currentTimeMillis() < deadline) {
            Thread.sleep(10);
        }
        Thread.sleep(300);
    }

    private static List<String> symbolNames(PlcConnection connection) throws Exception {
        PlcBrowseResponse response = connection.browseRequestBuilder().addQuery("all", "*").build()
            .execute().get(5, TimeUnit.SECONDS);
        return response.getValues("all").stream().map(PlcBrowseItem::getName).toList();
    }

    @Test
    void aChangeLoadsTheTablesOnceAndReplacesThem() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declare(device, "MAIN.before");
            connection.connect();
            assertEquals(1, device.dataTypeUploads.get());
            assertEquals(2, device.notificationsAdded.get());

            declare(device, "MAIN.after");
            device.onlineVersion = 2;
            device.notifyVersions();
            settle(device.dataTypeUploads::get, 2);
            // The same versions again: the tables already belong to them.
            device.notifyVersions();
            settle(device.dataTypeUploads::get, 3);

            assertEquals(2, device.dataTypeUploads.get());
            assertEquals(2, device.notificationsAdded.get(), "the versions are subscribed to once per connection");
            List<String> names = symbolNames(connection);
            assertTrue(names.contains("MAIN.after"), names.toString());
            assertFalse(names.contains("MAIN.before"), names.toString());

            // A download changes the symbol version.
            device.symbolVersion = 2;
            device.notifyVersions();
            settle(device.dataTypeUploads::get, 3);
            assertEquals(3, device.dataTypeUploads.get());
        }
    }

    @Test
    void aDeviceThatChangesWhileItsTablesAreLoadedIsLoadedABoundedNumberOfTimes() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declare(device, "MAIN.value");
            connection.connect();
            device.beforeDataTypeUpload = () -> {
                device.onlineVersion++;
                try {
                    device.notifyVersions();
                } catch (Exception e) {
                    throw new IllegalStateException(e);
                }
            };

            device.onlineVersion = 2;
            device.notifyVersions();
            settle(device.dataTypeUploads::get, 1 + AdsTcpConnection.MAX_RELOAD_ROUNDS);

            assertEquals(1 + AdsTcpConnection.MAX_RELOAD_ROUNDS, device.dataTypeUploads.get());
        }
    }

    @Test
    void aFailedReloadIsTriedAgainOnTheNextReport() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declare(device, "MAIN.before");
            connection.connect();

            device.failTableUploads = true;
            declare(device, "MAIN.after");
            device.onlineVersion = 2;
            device.notifyVersions();
            Thread.sleep(300);
            assertTrue(symbolNames(connection).contains("MAIN.before"));

            device.failTableUploads = false;
            device.notifyVersions();
            settle(device.dataTypeUploads::get, 2);

            assertEquals(2, device.dataTypeUploads.get());
            assertTrue(symbolNames(connection).contains("MAIN.after"));
        }
    }
}
