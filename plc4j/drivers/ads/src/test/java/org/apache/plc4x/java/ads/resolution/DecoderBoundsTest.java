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
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * The data type table is uploaded from the device, and the decoder follows the names in it. These
 * tests give it tables whose shape makes an unguarded decoder recurse or loop without end, sized so
 * that a decoder without the bounds still finishes - with a value it should not have produced.
 */
class DecoderBoundsTest {

    private final Map<String, AdsDataTypeTableEntry> table = new HashMap<>();

    private void add(AdsDataTypeTableEntry entry) {
        table.put(entry.getMainName(), entry);
    }

    private static ResolvedAdsTag structTag(String typeName, long size) {
        return new ResolvedAdsTag(0, 0, size, typeName, PlcValueType.Struct, 0, Collections.emptyList());
    }

    private static ResolvedAdsTag listTag(String typeName, long size) {
        return new ResolvedAdsTag(0, 0, size, typeName, PlcValueType.List, 0, Collections.emptyList());
    }

    /**
     * Decodes on a thread with a stack of 1 MiB, the smallest default stack of the platforms Java
     * runs on, so a decoder that recursed without end would stop at a stack overflow - which fails
     * the test - and one that nests to its bound is shown to fit.
     */
    private PlcValue decode(ResolvedAdsTag tag, byte[] data, long maxBytes) throws Throwable {
        AtomicReference<Object> result = new AtomicReference<>();
        Thread thread = new Thread(null, () -> {
            try {
                result.set(new ValueDecoder(table).decode(new ReadBufferByteBased(data), tag, maxBytes));
            } catch (Throwable t) {
                result.set(t);
            }
        }, "bounded-decode", 1024 * 1024);
        thread.start();
        thread.join(30_000);
        assertFalse(thread.isAlive(), "the decode did not end");
        if (result.get() instanceof StackOverflowError e) {
            fail("the decode overflowed the stack", e);
        }
        if (result.get() instanceof Throwable t) {
            throw t;
        }
        return (PlcValue) result.get();
    }

    private PlcValue decode(ResolvedAdsTag tag, byte[] data) throws Throwable {
        return decode(tag, data, Long.MAX_VALUE);
    }

    @Test
    void aStructContainingItselfThroughAnArrayIsAnError() {
        add(struct("ST_A", 4, List.of(field("b", "ARR_B", 0, 4))));
        add(array("ARR_B", "ST_A", 4, List.of(dim(0, 1))));

        BufferException e = assertThrows(BufferException.class, () -> decode(structTag("ST_A", 4), new byte[4]));
        assertTrue(e.getMessage().contains("ST_A"), e.getMessage());
    }

    @Test
    void theSameStructTwiceSideBySideIsNotOneContainingItself() throws Throwable {
        add(scalar("INT", 2));
        add(struct("ST_Inner", 2, List.of(field("v", "INT", 0, 2))));
        add(struct("ST_Outer", 4, List.of(field("a", "ST_Inner", 0, 2), field("b", "ST_Inner", 2, 2))));

        PlcValue value = decode(structTag("ST_Outer", 4), new byte[]{1, 0, 2, 0});

        assertEquals(1, value.getValue("a").getValue("v").getInteger());
        assertEquals(2, value.getValue("b").getValue("v").getInteger());
    }

    @Test
    void nestingDeeperThanTheBoundIsAnError() {
        // Distinct struct types, each holding the next. The data is plenty, so it is the nesting
        // that ends the decode.
        int levels = ValueDecoder.MAX_DECODE_DEPTH + 100;
        add(scalar("USINT", 1));
        for (int i = 0; i < levels; i++) {
            String member = i == levels - 1 ? "USINT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 1, List.of(field("m", member, 0, 1))));
        }

        BufferException e = assertThrows(BufferException.class, () -> decode(structTag("ST_0", 1), new byte[4096]));
        assertTrue(e.getMessage().contains("deeper than " + ValueDecoder.MAX_DECODE_DEPTH), e.getMessage());
    }

    @Test
    void nestingWithinTheBoundDecodes() throws Throwable {
        int levels = ValueDecoder.MAX_DECODE_DEPTH - 1;
        add(scalar("USINT", 1));
        for (int i = 0; i < levels; i++) {
            String member = i == levels - 1 ? "USINT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 1, List.of(field("m", member, 0, 1))));
        }

        byte[] data = new byte[1024];
        data[0] = 42;

        PlcValue value = decode(structTag("ST_0", 1), data);
        for (int i = 0; i < levels; i++) {
            value = value.getValue("m");
        }
        assertEquals(42, value.getInteger());
    }

    @Test
    void anArrayOfEmptyDimensionsIsAnError() {
        // Elements of an empty inner dimension consume no bytes, so the outer dimension alone
        // decides how often the loop runs.
        add(array("ARR", "DINT", 0, List.of(dim(0, 1500), dim(0, 0))));

        BufferException e = assertThrows(BufferException.class, () -> decode(listTag("ARR", 0), new byte[0]));
        assertTrue(e.getMessage().contains("occupy no bytes"), e.getMessage());
    }

    @Test
    void anArrayOfEmptyStructsIsAnErrorWhateverDataThereIs() {
        // Values that read nothing do not get more allowance from more data.
        add(emptyStruct("ST_Empty"));
        add(array("ARR", "ST_Empty", 0, List.of(dim(0, 2000))));

        BufferException e = assertThrows(BufferException.class,
            () -> decode(listTag("ARR", 0), new byte[1024 * 1024]));
        assertTrue(e.getMessage().contains("occupy no bytes"), e.getMessage());
    }

    @Test
    void aCountBeyondWhatTheDataHoldsIsRefusedBeforeTheLoop() {
        add(array("ARR", "DINT", 0, List.of(dim(0, 0xFFFFFFFFL))));

        BufferException e = assertThrows(BufferException.class, () -> decode(listTag("ARR", 0), new byte[16]));
        assertTrue(e.getMessage().contains("more than the data holds"), e.getMessage());
    }

    @Test
    void overlappingMembersFanningOutAreAnError() {
        // Each type holds the next one twice at the same offset, as a UNION may: the values double
        // with every type, over a single byte.
        int types = 16;
        add(scalar("USINT", 1));
        for (int i = 0; i < types; i++) {
            String member = i == types - 1 ? "USINT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 1, List.of(field("a", member, 0, 1), field("b", member, 0, 1))));
        }

        // Whichever bound it reaches first: the values' costs or the reads of the one byte.
        assertThrows(BufferException.class, () -> decode(structTag("ST_0", 1), new byte[1]));
    }

    @Test
    void overlappingStringsAreChargedForTheBytesTheyRead() {
        // Every member copies the kilobyte it is read from: thousands of them take megabytes.
        List<AdsDataTypeTableEntry> members = new ArrayList<>();
        for (int i = 0; i < 4000; i++) {
            members.add(field("s" + i, "STRING(1023)", 0, 1024));
        }
        add(struct("ST_Strings", 1024, members));

        assertThrows(BufferException.class, () -> decode(structTag("ST_Strings", 1024), new byte[1024]));
    }

    @Test
    void manyMembersNotStoredInTheStructAreAnError() {
        // Properties have no place in the struct's memory; passing over them is charged, so a
        // struct of thousands of them in an array does not make the decoder loop for free.
        List<AdsDataTypeTableEntry> members = new ArrayList<>();
        for (int i = 0; i < 10_000; i++) {
            members.add(field("p" + i, "INT", 0xFFFFFFFFL, 2));
        }
        add(struct("ST_Props", 0, members));
        add(array("ARR", "ST_Props", 0, List.of(dim(0, 1000))));

        assertThrows(BufferException.class, () -> decode(listTag("ARR", 0), new byte[0]));
    }

    @Test
    void anItemOfAMultiItemReadDecodesOutOfItsOwnSlot() throws Throwable {
        // A byte that overlapping members read over and over: more often than one byte of data
        // pays for, though the items after it hold plenty.
        int types = 6;
        add(scalar("USINT", 1));
        for (int i = 0; i < types; i++) {
            String member = i == types - 1 ? "USINT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 1, List.of(field("a", member, 0, 1), field("b", member, 0, 1),
                field("c", member, 0, 1), field("d", member, 0, 1))));
        }
        byte[] data = new byte[64 * 1024];

        assertNotNull(decode(structTag("ST_0", 1), data));
        assertThrows(BufferException.class, () -> decode(structTag("ST_0", 1), data, 1));
    }

    @Test
    void aLargeArrayOfRealDataDecodes() throws Throwable {
        add(array("ARR", "BYTE", 100_000, List.of(dim(0, 100_000))));
        byte[] data = new byte[100_000];
        data[99_999] = 7;

        PlcValue value = decode(listTag("ARR", 100_000), data);

        assertEquals(100_000, value.getList().size());
        assertEquals(7, value.getList().get(99_999).getInteger());
    }

    @Test
    void anArrayOfUnionsOfAByteAndItsBitsDecodes() throws Throwable {
        // More values than bytes, which the budget allows for.
        List<AdsDataTypeTableEntry> bits = new ArrayList<>();
        for (int i = 0; i < 8; i++) {
            bits.add(bitField("Bit_" + i, i));
        }
        add(struct("ST_Bits", 1, bits));
        add(scalar("BYTE", 1));
        add(struct("U_Byte", 1, List.of(field("value", "BYTE", 0, 1), field("bits", "ST_Bits", 0, 1))));
        add(array("ARR", "U_Byte", 1000, List.of(dim(0, 1000))));
        byte[] data = new byte[1000];
        data[999] = 0b0000_0100;

        PlcValue value = decode(listTag("ARR", 1000), data);

        PlcValue last = value.getList().get(999);
        assertEquals(4, last.getValue("value").getInteger());
        assertTrue(last.getValue("bits").getValue("Bit_2").getBoolean());
        assertFalse(last.getValue("bits").getValue("Bit_3").getBoolean());
    }

    @Test
    void aBitOutsideTheStructIsPassedOver() throws Throwable {
        add(struct("ST_Bits", 1, List.of(bitField("inside", 0), bitField("outside", 8))));

        PlcValue value = decode(structTag("ST_Bits", 1), new byte[]{1});

        assertTrue(value.getValue("inside").getBoolean());
        assertNull(value.getValue("outside"));
    }

    @Test
    void anEntryWithItsOwnTypeIdDecodesThroughTheTable() throws Throwable {
        add(entry("E_Mode", "INT", 2, 0, AdsDatatypeId.ADST_INT16, false, Collections.emptyList(), Collections.emptyList()));
        add(struct("ST_Mode", 2, List.of(field("mode", "E_Mode", 0, 2))));

        PlcValue value = decode(structTag("ST_Mode", 2), new byte[]{5, 0});

        assertEquals(5, value.getValue("mode").getInteger());
    }

    @Test
    void overlappingStringsReadingTheDataOverAndOverAreAnError() {
        // Each member copies the same kilobyte: few enough members for the estimated costs, but
        // the copies are memory those costs do not see.
        List<AdsDataTypeTableEntry> members = new ArrayList<>();
        for (int i = 0; i < 100; i++) {
            members.add(field("s" + i, "STRING(1023)", 0, 1024));
        }
        add(struct("ST_Strings", 1024, members));

        BufferException e = assertThrows(BufferException.class,
            () -> decode(structTag("ST_Strings", 1024), new byte[1024]));
        assertTrue(e.getMessage().contains("more than " + ValueDecoder.READS_PER_BYTE + " times"), e.getMessage());
    }

    @Test
    void anAliasChainLongerThanTheBoundNamesNoType() {
        // Walked for every element, a chain as long as the table allows would take hours.
        int aliases = 1000;
        add(scalar("USINT", 1));
        for (int i = 0; i < aliases; i++) {
            add(entry("A_" + i, i == aliases - 1 ? "USINT" : "A_" + (i + 1), 1, 0, AdsDatatypeId.ADST_VOID, false,
                Collections.emptyList(), Collections.emptyList()));
        }
        add(array("ARR", "A_0", 10, List.of(dim(0, 10))));

        BufferException e = assertThrows(BufferException.class, () -> decode(listTag("ARR", 10), new byte[10]));
        assertTrue(e.getMessage().contains("names no type"), e.getMessage());
    }

    @Test
    void aShortAliasChainDecodes() throws Throwable {
        int aliases = 10;
        add(scalar("USINT", 1));
        for (int i = 0; i < aliases; i++) {
            add(entry("A_" + i, i == aliases - 1 ? "USINT" : "A_" + (i + 1), 1, 0, AdsDatatypeId.ADST_VOID, false,
                Collections.emptyList(), Collections.emptyList()));
        }
        add(array("ARR", "A_0", 3, List.of(dim(0, 3))));

        PlcValue value = decode(listTag("ARR", 3), new byte[]{1, 2, 3});

        assertEquals(3, value.getList().get(2).getInteger());
    }

    @Test
    void anArrayOfStructsOfOnlyPropertiesDecodes() throws Throwable {
        // Such a struct reads none of its members, but takes its bytes.
        add(scalar("INT", 2));
        add(struct("FB_Props", 4, List.of(field("p", "INT", 0xFFFFFFFFL, 2))));
        add(array("ARR", "FB_Props", 8000, List.of(dim(0, 2000))));

        PlcValue value = decode(listTag("ARR", 8000), new byte[8000]);

        assertEquals(2000, value.getList().size());
    }

    @Test
    void dimensionsWhoseProductWrapsToZeroAreAnError() {
        List<org.apache.plc4x.java.ads.readwrite.AdsDataTypeArrayInfo> dims = new ArrayList<>();
        for (int i = 0; i < 64; i++) {
            dims.add(dim(0, 2));
        }
        add(array("ARR", "STRING", 64, dims));

        assertThrows(BufferException.class, () -> decode(listTag("ARR", 64), new byte[64]));
    }
}
