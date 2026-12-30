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
package org.apache.plc4x.java.ads.resolution;

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.values.PlcBOOL;
import org.apache.plc4x.java.spi.values.PlcINT;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.apache.plc4x.java.spi.values.PlcStruct;
import org.junit.jupiter.api.Test;

import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * The sizes, offsets and string lengths a value is written by come from the data type table the
 * device uploads: they are checked before anything is allocated for them.
 */
class EncoderBoundsTest {

    private final Map<String, AdsDataTypeTableEntry> table = new HashMap<>();

    private void add(AdsDataTypeTableEntry entry) {
        table.put(entry.getMainName(), entry);
    }

    private static WriteBufferByteBased buffer(int size) {
        return new WriteBufferByteBased(new byte[size],
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
    }

    private static ResolvedAdsTag structTag(String typeName, long size) {
        return new ResolvedAdsTag(0, 0, size, typeName, PlcValueType.Struct, 0, Collections.emptyList());
    }

    private static PlcStruct value(Map<String, PlcValue> members) {
        return new PlcStruct(new LinkedHashMap<>(members));
    }

    @Test
    void aMemberOutsideItsStructIsAnError() {
        add(scalar("INT", 2));
        add(struct("ST_Bad", 4, List.of(field("a", "INT", 0, 2), field("b", "INT", 4, 2))));

        BufferException e = assertThrows(BufferException.class, () -> new ValueEncoder(table)
            .encode(buffer(4), structTag("ST_Bad", 4), value(Map.of("a", new PlcINT(1), "b", new PlcINT(2)))));
        assertTrue(e.getMessage().contains("'b' lies outside"), e.getMessage());
    }

    @Test
    void paddingToAMemberFarInsideAHugeStructIsRefusedBeforeItIsAllocated() {
        // A struct the device declares to be 64 MiB, with its only member at the end of it.
        long size = 64L << 20;
        add(scalar("INT", 2));
        add(struct("ST_Huge", size, List.of(field("last", "INT", size - 2, 2))));

        BufferException e = assertThrows(BufferException.class, () -> new ValueEncoder(table)
            .encode(buffer(16), structTag("ST_Huge", 16), value(Map.of("last", new PlcINT(1)))));
        assertTrue(e.getMessage().contains("Padding of " + (size - 2) + " bytes does not fit"), e.getMessage());
    }

    @Test
    void trailingPaddingBeyondTheBufferIsRefused() {
        add(scalar("INT", 2));
        add(struct("ST_Tail", 64L << 20, List.of(field("first", "INT", 0, 2))));

        BufferException e = assertThrows(BufferException.class, () -> new ValueEncoder(table)
            .encode(buffer(16), structTag("ST_Tail", 16), value(Map.of("first", new PlcINT(1)))));
        assertTrue(e.getMessage().contains("does not fit"), e.getMessage());
    }

    @Test
    void aBitMembersOffsetIsCountedInBitsAndAPropertyIsSkipped() throws Exception {
        // Bit 7 of a one-byte struct lies inside it, though 7 bytes would not.
        add(scalar("INT", 2));
        add(struct("ST_Flags", 1, List.of(bitField("on", 0), bitField("last", 7),
            field("prop", "INT", 0xFFFFFFFFL, 2))));
        WriteBufferByteBased wb = buffer(1);

        new ValueEncoder(table).encode(wb, structTag("ST_Flags", 1),
            value(Map.of("on", new PlcBOOL(true), "last", new PlcBOOL(false))));

        assertEquals(1, wb.getPositionInBits() / 8);
    }

    @Test
    void aBitMemberBeyondItsStructIsAnError() {
        add(struct("ST_Flags", 1, List.of(bitField("beyond", 8))));

        assertThrows(BufferException.class, () -> new ValueEncoder(table)
            .encode(buffer(1), structTag("ST_Flags", 1), value(Map.of("beyond", new PlcBOOL(true)))));
    }

    @Test
    void aStringLongerThanAValueCanHoldIsNotAType() {
        assertEquals(PlcValueType.STRING, AdsTypeResolution.primitiveValueType("STRING(" + AdsTypeResolution.MAX_STRING_LENGTH + ")"));
        assertNull(AdsTypeResolution.primitiveValueType("STRING(" + (AdsTypeResolution.MAX_STRING_LENGTH + 1) + ")"));
        assertNull(AdsTypeResolution.primitiveValueType("WSTRING(2147483647)"));
        assertNull(AdsTypeResolution.primitiveValueType("STRING(99999999999999999999)"));
        assertNull(AdsTypeResolution.primitiveValueType("STRING()"));
        assertNull(AdsTypeResolution.primitiveValueType("STRING(12"));
        assertEquals(80, TagResolver.extractStringLength("STRING(80)"));
        assertEquals(-1, TagResolver.extractStringLength("WSTRING(2147483647)"));
        assertEquals(0, TagResolver.extractStringLength("STRING(x)"));
        assertEquals(0, TagResolver.extractStringLength("STRING("));
        assertEquals(0, TagResolver.extractStringLength("DINT"));
    }

    @Test
    void aStringTypeWhoseSizeIsLongerThanAValueCanHoldIsNotAType() {
        AdsDataTypeTableEntry huge = entry("T_Huge", "", 0xFFFF_FFFFL, 0, AdsDatatypeId.ADST_STRING, false,
            Collections.emptyList(), Collections.emptyList());
        AdsDataTypeTableEntry wide = entry("T_Wide", "", 0xFFFF_FFFFL, 0, AdsDatatypeId.ADST_WSTRING, false,
            Collections.emptyList(), Collections.emptyList());

        assertNull(AdsTypeResolution.leafType(table, huge));
        assertNull(AdsTypeResolution.leafType(table, wide));
    }

    @Test
    void aStringMemberWhoseLengthInBitsWouldOverflowIsNotRead() {
        // (2^29 + 1) * 8 overflows an int to 8 bits: the member would be read as one character.
        add(struct("ST_Text", 4, List.of(field("text", "STRING(536870913)", 0, 4))));

        assertThrows(BufferException.class, () -> new ValueDecoder(table)
            .decode(new ReadBufferByteBased(new byte[]{'A', 0, 0, 0}), structTag("ST_Text", 4)));
    }

    @Test
    void aStringOfALengthNoValueCanHoldIsNotWritten() {
        ResolvedAdsTag tag = new ResolvedAdsTag(0, 0, 16, "STRING(536870913)", PlcValueType.STRING, -1,
            Collections.emptyList());

        BufferException e = assertThrows(BufferException.class,
            () -> new ValueEncoder(table).encode(buffer(16), tag, new PlcSTRING("A")));
        assertTrue(e.getMessage().contains("between 0 and " + AdsTypeResolution.MAX_STRING_LENGTH), e.getMessage());
    }

    @Test
    void aBareStringMemberTakesItsLengthFromItsSize() throws Exception {
        add(struct("ST_Bare", 8, List.of(field("text", "STRING", 0, 8))));
        WriteBufferByteBased wb = buffer(8);

        new ValueEncoder(table).encode(wb, structTag("ST_Bare", 8), value(Map.of("text", new PlcSTRING("abc"))));

        assertEquals('c', wb.getBytes()[2]);
        assertEquals(0, wb.getBytes()[7]);
    }

    @Test
    void anAliasChainLongerThanTheBoundNamesNoType() {
        int aliases = 1000;
        add(scalar("INT", 2));
        for (int i = 0; i < aliases; i++) {
            add(entry("A_" + i, i == aliases - 1 ? "INT" : "A_" + (i + 1), 2, 0,
                org.apache.plc4x.java.ads.readwrite.AdsDatatypeId.ADST_VOID, false,
                Collections.emptyList(), Collections.emptyList()));
        }
        add(struct("ST_Alias", 2, List.of(field("a", "A_0", 0, 2))));

        BufferException e = assertThrows(BufferException.class, () -> new ValueEncoder(table)
            .encode(buffer(2), structTag("ST_Alias", 2), value(Map.of("a", new PlcINT(1)))));
        assertTrue(e.getMessage().contains("names no type"), e.getMessage());
    }

    @Test
    void aShortAliasChainEncodes() throws Exception {
        add(scalar("INT", 2));
        add(entry("A_0", "A_1", 2, 0, org.apache.plc4x.java.ads.readwrite.AdsDatatypeId.ADST_VOID, false,
            Collections.emptyList(), Collections.emptyList()));
        add(entry("A_1", "INT", 2, 0, org.apache.plc4x.java.ads.readwrite.AdsDatatypeId.ADST_VOID, false,
            Collections.emptyList(), Collections.emptyList()));
        add(struct("ST_Alias", 4, List.of(field("a", "A_0", 0, 2), field("b", "A_0", 2, 2))));
        WriteBufferByteBased wb = buffer(4);

        new ValueEncoder(table).encode(wb, structTag("ST_Alias", 4),
            value(Map.of("a", new PlcINT(1), "b", new PlcINT(2))));

        assertArrayEquals(new byte[]{1, 0, 2, 0}, wb.getBytes());
    }
}
