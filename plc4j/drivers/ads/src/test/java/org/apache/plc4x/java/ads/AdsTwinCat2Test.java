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
import org.apache.plc4x.java.ads.readwrite.AdsDataType;
import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcSubscriptionResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.concurrent.TimeUnit;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * GH-1424: a TwinCAT 2 device (major version 2 in its device info) has no online change counter,
 * names its primitive types as TcAdsDef.h does (INT16 for INT) and uploads only its complex data
 * types. The connection loads its tables, resolves its symbols and watches its symbol version.
 */
class AdsTwinCat2Test {

    /** A TwinCAT 2 device with one INT16 symbol and one struct, the only type it uploads. */
    private static void declareTwinCat2(FakeAdsDevice device, String symbolName) {
        device.majorVersion = 2;
        device.dataTypes = List.of(struct("ST_PAIR", 4,
            List.of(field("A", "INT16", 0, 2), field("B", "INT16", 2, 2))));
        device.symbols = List.of(
            symbol(symbolName, "INT16", 0x4040, 0, 2),
            symbol("MAIN.PAIR", "ST_PAIR", 0x4040, 2, 4));
    }

    @Test
    void connectsAndResolvesSymbolsWithoutAnOnlineChangeCounter() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareTwinCat2(device, "MAIN.COUNTER");
            connection.connect();
            assertTrue(connection.isConnected());
            assertEquals(1, device.dataTypeUploads.get());
            // The symbol version only: there is no online change counter to watch.
            AdsTableReloadTest.settle(device.notificationsAdded::get, 1);
            assertEquals(1, device.notificationsAdded.get());

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("counter", "MAIN.COUNTER")
                .addChangeOfStateTagAddress("member", "MAIN.PAIR.B")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("counter"));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("member"));
            AdsSubscriptionHandle member = (AdsSubscriptionHandle) response.getSubscriptionHandle("member");
            assertEquals(2, member.getAdsDataType().getSize());
        }
    }

    @Test
    void aDownloadLoadsTheTablesAgain() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL);
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            declareTwinCat2(device, "MAIN.BEFORE");
            connection.connect();

            declareTwinCat2(device, "MAIN.AFTER");
            device.symbolVersion = 2;
            device.notifyVersions();
            AdsTableReloadTest.settle(device.dataTypeUploads::get, 2);
            assertEquals(2, device.dataTypeUploads.get());

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("after", "MAIN.AFTER")
                .build().execute().get(5, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, response.getResponseCode("after"));
        }
    }

    /**
     * The entry made for a primitive the device did not upload carries the ADS type id of that
     * primitive, not the PLC4X number of its {@link AdsDataType}, which is no type id at all for
     * most of them (INT16 is 0x0F, ADST_INT16 is 2).
     */
    @Test
    void theEntryOfAPrimitiveCarriesItsAdsTypeId() {
        for (AdsDataType type : AdsDataType.values()) {
            AdsDataTypeTableEntry entry = AdsTcpConnection.synthesizePrimitiveEntry(type.name()).orElseThrow();
            assertNotNull(entry.getDataType(), type.name());
        }
        assertEquals(AdsDatatypeId.ADST_BIT, typeIdOf("BOOL"));
        assertEquals(AdsDatatypeId.ADST_INT16, typeIdOf("INT16"));
        assertEquals(AdsDatatypeId.ADST_UINT16, typeIdOf("WORD"));
        assertEquals(AdsDatatypeId.ADST_INT32, typeIdOf("DINT"));
        assertEquals(AdsDatatypeId.ADST_UINT32, typeIdOf("DT"));
        assertEquals(AdsDatatypeId.ADST_UINT64, typeIdOf("ULINT"));
        assertEquals(AdsDatatypeId.ADST_REAL32, typeIdOf("REAL"));
        assertEquals(AdsDatatypeId.ADST_REAL64, typeIdOf("LREAL"));
        assertEquals(AdsDatatypeId.ADST_STRING, typeIdOf("STRING(80)"));
        assertEquals(AdsDatatypeId.ADST_WSTRING, typeIdOf("WSTRING(80)"));
    }

    private static AdsDatatypeId typeIdOf(String typeName) {
        return AdsTcpConnection.synthesizePrimitiveEntry(typeName).orElseThrow().getDataType();
    }
}
