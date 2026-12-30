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

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.resolution.ResolvedAdsTag;
import org.apache.plc4x.java.ads.resolution.ValueEncoder;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.values.PlcINT;
import org.junit.jupiter.api.Test;

import java.util.Collections;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The size a value is written with comes from the device's symbol or data type table: it is
 * checked against what one AMS/TCP frame holds before the buffer is allocated.
 */
class AdsWriteSizeTest {

    private static ResolvedAdsTag intTag(long size) {
        return new ResolvedAdsTag(0x4040, 0, size, "INT", PlcValueType.INT, 0, Collections.emptyList());
    }

    @Test
    void aValueLargerThanAFrameIsNotAllocated() {
        BufferException e = assertThrows(BufferException.class, () ->
            AdsTcpConnection.serializeValue(Collections.emptyMap(), intTag(ValueEncoder.MAX_VALUE_SIZE + 1L), new PlcINT(1)));
        assertTrue(e.getMessage().contains("does not fit in one AMS/TCP frame"), e.getMessage());
        assertThrows(BufferException.class, () ->
            AdsTcpConnection.serializeValue(Collections.emptyMap(), intTag(-1), new PlcINT(1)));
    }

    @Test
    void aValueOfItsDeclaredSizeIsWritten() throws Exception {
        byte[] bytes = AdsTcpConnection.serializeValue(Collections.emptyMap(), intTag(2), new PlcINT(0x0102));

        assertArrayEquals(new byte[]{0x02, 0x01}, bytes);
    }

    @Test
    void aStringTypeIsSynthesizedOnlyForALengthAValueCanHold() {
        Optional<AdsDataTypeTableEntry> string = AdsTcpConnection.synthesizePrimitiveEntry("STRING(80)");
        Optional<AdsDataTypeTableEntry> wide = AdsTcpConnection.synthesizePrimitiveEntry("WSTRING(10)");
        Optional<AdsDataTypeTableEntry> empty = AdsTcpConnection.synthesizePrimitiveEntry("STRING(0)");

        assertEquals(81, string.orElseThrow().getSize());
        assertEquals(22, wide.orElseThrow().getSize());
        assertEquals(1, empty.orElseThrow().getSize());
        assertEquals(4, AdsTcpConnection.synthesizePrimitiveEntry("DINT").orElseThrow().getSize());
        // Malformed or too long: no type, and no exception either.
        assertTrue(AdsTcpConnection.synthesizePrimitiveEntry("STRING(").isEmpty());
        assertTrue(AdsTcpConnection.synthesizePrimitiveEntry("STRING(x)").isEmpty());
        assertTrue(AdsTcpConnection.synthesizePrimitiveEntry("STRING(2147483647)").isEmpty());
        assertTrue(AdsTcpConnection.synthesizePrimitiveEntry("WSTRING(1073741824)").isEmpty());
        assertTrue(AdsTcpConnection.synthesizePrimitiveEntry("ST_Unknown").isEmpty());
    }

    /**
     * GH-2903: the type of a direct address is an identifier, so "int" names INT. TwinCAT 3 keeps
     * the declared spelling of a type and TwinCAT 2 upper cases it, so no one spelling would
     * work on both otherwise.
     */
    @Test
    void aPrimitiveTypeIsSynthesizedWhateverTheCaseOfItsName() {
        assertEquals(2, AdsTcpConnection.synthesizePrimitiveEntry("int").orElseThrow().getSize());
        assertEquals("INT", AdsTcpConnection.synthesizePrimitiveEntry("Int").orElseThrow().getMainName());
        assertEquals(81, AdsTcpConnection.synthesizePrimitiveEntry("string(80)").orElseThrow().getSize());
    }
}
