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
import org.apache.plc4x.java.ads.readwrite.AdsSymbolTableEntry;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.values.PlcINT;
import org.apache.plc4x.java.spi.values.PlcList;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.apache.plc4x.java.spi.values.PlcStruct;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.List;
import java.util.Map;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * A range of elements ({@code arr[2..3]}) selected from the last dimension of an array, resolved
 * and then decoded and encoded. The resolved tag named the element type where the decoder and the
 * encoder take the array type, so no such range could be read or written.
 */
class SelectionCodecTest {

    private final Map<String, AdsSymbolTableEntry> symbols = new HashMap<>();
    private final Map<String, AdsDataTypeTableEntry> types = new HashMap<>();

    private ResolvedAdsTag resolve(String address) {
        return new TagResolver(CaseInsensitiveNameTable.of(symbols), CaseInsensitiveNameTable.of(types), true)
            .resolve(SymbolicAdsTag.of(address));
    }

    private byte[] write(String address, PlcValue value) throws Exception {
        ResolvedAdsTag tag = resolve(address);
        WriteBufferByteBased wb = new WriteBufferByteBased(new byte[(int) tag.sizeInBytes()],
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        new ValueEncoder(types).encode(wb, tag, value);
        return wb.getBytes();
    }

    private PlcValue read(String address, byte[] data) throws Exception {
        ResolvedAdsTag tag = resolve(address);
        assertEquals(data.length, tag.sizeInBytes(), "the bytes the range spans");
        ReadBufferByteBased rb = new ReadBufferByteBased(data,
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        return new ValueDecoder(types).decode(rb, tag);
    }

    @Test
    void aRangeOfAnArrayOfAPrimitiveInTheTable() throws Exception {
        types.put("INT", scalar("INT", 2));
        types.put("ARRAY [1..5] OF INT", array("ARRAY [1..5] OF INT", "INT", 10, List.of(dim(1, 5))));
        symbols.put("MAIN.arr", symbol("MAIN.arr", "ARRAY [1..5] OF INT", 0x4040, 0, 10));

        PlcList value = new PlcList(List.of(new PlcINT(2), new PlcINT(3)));
        assertEquals(value, read("MAIN.arr[2..3]", new byte[]{2, 0, 3, 0}));
        assertArrayEquals(new byte[]{2, 0, 3, 0}, write("MAIN.arr[2..3]", value));
        // A range of one element is a list of one.
        assertEquals(new PlcList(List.of(new PlcINT(4))), read("MAIN.arr[4..4]", new byte[]{4, 0}));
        // A bare index is still the element itself.
        assertEquals(new PlcINT(5), read("MAIN.arr[5]", new byte[]{5, 0}));
    }

    /** TwinCAT 2 uploads no primitive type: the element type is known by its name only. */
    @Test
    void aRangeOfAnArrayOfAStringNotInTheTable() throws Exception {
        types.put("ARRAY [0..7] OF STRING(20)",
            array("ARRAY [0..7] OF STRING(20)", "STRING(20)", 168, List.of(dim(0, 8))));
        symbols.put("GVL.PASSWORDS", symbol("GVL.PASSWORDS", "ARRAY [0..7] OF STRING(20)", 0x4040, 0x116, 168));
        byte[] data = new byte[42];
        data[0] = 'A';
        data[21] = 'B';
        data[22] = 'C';

        PlcList value = new PlcList(List.of(new PlcSTRING("A"), new PlcSTRING("BC")));
        assertEquals(value, read("GVL.PASSWORDS[1..2]", data));
        assertEquals(value, read("gvl.passwords[1..2]", data));
        assertArrayEquals(data, write("GVL.PASSWORDS[1..2]", value));
        assertEquals(0x116 + 21, resolve("GVL.PASSWORDS[1..2]").indexOffset());
    }

    @Test
    void aRangeOfAnArrayOfStructs() throws Exception {
        types.put("INT", scalar("INT", 2));
        types.put("ST_PAIR", struct("ST_PAIR", 4, List.of(field("A", "INT", 0, 2), field("B", "INT", 2, 2))));
        types.put("ARRAY [0..3] OF ST_PAIR", array("ARRAY [0..3] OF ST_PAIR", "ST_PAIR", 16, List.of(dim(0, 4))));
        symbols.put("GVL.pairs", symbol("GVL.pairs", "ARRAY [0..3] OF ST_PAIR", 0x4040, 0, 16));

        PlcList value = (PlcList) read("GVL.pairs[2..3]", new byte[]{1, 0, 2, 0, 3, 0, 4, 0});
        assertEquals(2, value.getList().size());
        assertEquals(new PlcINT(2), ((PlcStruct) value.getList().get(0)).getValue("B"));
        assertEquals(new PlcINT(3), ((PlcStruct) value.getList().get(1)).getValue("A"));
    }

    /** The range in the last dimension of a matrix, after an index in the first. */
    @Test
    void aRangeInTheLastDimensionOfAMatrix() throws Exception {
        types.put("INT", scalar("INT", 2));
        types.put("ARRAY [0..1, 0..2] OF INT",
            array("ARRAY [0..1, 0..2] OF INT", "INT", 12, List.of(dim(0, 2), dim(0, 3))));
        symbols.put("MAIN.grid", symbol("MAIN.grid", "ARRAY [0..1, 0..2] OF INT", 0x4040, 0, 12));

        assertEquals(new PlcList(List.of(new PlcINT(4), new PlcINT(5))),
            read("MAIN.grid[1,1..2]", new byte[]{4, 0, 5, 0}));
        assertEquals(2 * 4, resolve("MAIN.grid[1,1..2]").indexOffset());
    }
}
