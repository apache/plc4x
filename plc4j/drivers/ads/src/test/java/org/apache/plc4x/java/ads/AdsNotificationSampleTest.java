/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.ads;

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
import org.apache.plc4x.java.ads.resolution.AdsTableFixtures;
import org.apache.plc4x.java.ads.resolution.ResolvedAdsTag;
import org.apache.plc4x.java.ads.resolution.TagResolver;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.drivers.messages.items.PlcResponseItem;
import org.junit.jupiter.api.Test;

import java.util.Collections;
import java.util.HashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;

/**
 * The decoding of a single notification sample: a value is decoded as a read decodes it, and a
 * value that cannot be decoded fails only its own tag.
 */
class AdsNotificationSampleTest {

    private final Map<String, AdsDataTypeTableEntry> dataTypeTable = new HashMap<>();

    @Test
    void enumSampleIsDecodedAsItsBaseType() {
        AdsDataTypeTableEntry intType = entry("INT", "", 2, AdsDatatypeId.ADST_INT16);
        AdsDataTypeTableEntry enumType = entry("E_Mode", "INT", 2, AdsDatatypeId.ADST_INT16);
        dataTypeTable.put(intType.getMainName(), intType);
        dataTypeTable.put(enumType.getMainName(), enumType);
        // Resolved as a subscription resolves it.
        ResolvedAdsTag tag = new TagResolver(
            Map.of("MAIN.mode", AdsTableFixtures.symbol("MAIN.mode", "E_Mode", 0x4040, 0, 2)), dataTypeTable)
            .resolve(new SymbolicAdsTag("MAIN.mode", null, Collections.emptyList()));

        PlcResponseItem<PlcValue> item = AdsTcpConnection.decodeSample(dataTypeTable, "mode", tag,
            new byte[]{0x64, 0x00});

        assertEquals(PlcResponseCode.OK, item.getResponseCode());
        assertEquals(100, item.getValue().getInteger());
    }

    @Test
    void sampleThatCannotBeDecodedFailsOnlyItsTag() {
        // A struct the data type table no longer holds, as after the tables were loaded again.
        ResolvedAdsTag tag = new ResolvedAdsTag(0x4040, 0, 3, "ST_Gone", PlcValueType.Struct, 0,
            Collections.emptyList());

        PlcResponseItem<PlcValue> item = AdsTcpConnection.decodeSample(dataTypeTable, "block", tag,
            new byte[]{1, 2, 3});

        assertEquals(PlcResponseCode.INTERNAL_ERROR, item.getResponseCode());
        assertNull(item.getValue());
    }

    private static AdsDataTypeTableEntry entry(String mainName, String secondaryName, long size,
                                               AdsDatatypeId dataType) {
        return new AdsDataTypeTableEntry(0L, 1L, 0L, 0L, size, 0L,
            dataType,
            false, false, false, false, false, false, false, false, false, false, false, false,
            false, false, false, false, false, false, false, false, false, false, false,
            0, 0,
            mainName, secondaryName, "",
            Collections.emptyList(), Collections.emptyList(), new byte[0],
            null, null, null, new byte[0]);
    }
}
