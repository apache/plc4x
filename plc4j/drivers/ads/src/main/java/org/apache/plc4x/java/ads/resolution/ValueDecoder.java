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

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeArrayInfo;
import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.DataItem;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.values.PlcBOOL;
import org.apache.plc4x.java.spi.values.PlcList;
import org.apache.plc4x.java.spi.values.PlcStruct;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Decodes ADS read responses into {@link PlcValue}s, driven by the shape baked into a
 * {@link ResolvedAdsTag} plus the data type table.
 *
 * <p>Read shape rules:
 * <ul>
 *   <li>{@code remainingArrayInfo} non-empty → produce nested {@link PlcList}, then recurse
 *   into the element type from the data type table.</li>
 *   <li>Leaf is a struct (children non-empty) → read each member from its own offset.</li>
 *   <li>An enum, alias or subrange → decoded as the type it names.</li>
 *   <li>Otherwise → scalar via {@code DataItem.staticParse}.</li>
 * </ul>
 *
 * <p>The data type table is uploaded from the device, and decoding follows the names in it: a
 * struct member names its type, an array its element type. Nothing about the table's shape keeps
 * those names from leading back to a struct already being decoded, from nesting without end, or
 * from describing far more than the data holds - members that overlap, as those of a UNION do, are
 * each read from the same bytes, and an element that occupies no bytes takes none. The bounds
 * below make every such table end in a {@link BufferException} instead of a stack overflow or an
 * allocation without end. They are the bounds the Go driver applies.</p>
 */
public final class ValueDecoder {

    /**
     * Upper bound for the initial capacity of a list whose element count comes from the
     * (server-supplied) data type table. Prevents a bogus array dimension from triggering an eager
     * multi-GB allocation before any element is actually read. The list still grows past this if
     * that many elements really are present on the wire.
     */
    private static final int MAX_INITIAL_CAPACITY = 1024;

    /** The offset of a struct member that has no place in the struct's memory, such as a property. */
    private static final long NOT_STORED_IN_THE_STRUCT = 0xFFFFFFFFL;

    /**
     * How deeply a value may nest, counting each struct and each array dimension on the way to it:
     * far beyond the handful of levels real programs nest their types, and far below what
     * overflows a thread's stack. Each level takes several stack frames, so the bound is lower
     * than the 1024 levels the Go driver allows: 1024 levels need more than a thread's default
     * stack of 1 MiB, and decoding runs on whatever thread completes the request.
     */
    static final int MAX_DECODE_DEPTH = 256;

    /**
     * The memory one decode may take, as the costs below estimate it, in bytes per byte of data.
     * Real data stays within it: a byte array costs about 130 per byte, a struct of BIT members
     * about 1170, a UNION of a DWORD and its 32 bits about 1330.
     */
    static final long DECODE_BUDGET_PER_BYTE = 3072;

    /** The part of the budget that does not depend on the data, for small values out of little data. */
    static final long DECODE_BUDGET_WITHOUT_DATA = 64 * 1024;

    /**
     * What a decoded value is estimated to take: a value and its place in the list or struct
     * holding it, the map of a struct, and the copy of every byte a value is read from - including
     * bytes another, overlapping member read before. Passing over a member that is not decoded
     * costs a value, so that a struct of nothing else does not make the decoder loop for free.
     */
    static final long COST_PER_VALUE = 128;
    static final long COST_PER_STRUCT = 512;
    static final long COST_PER_BYTE_READ = 2;

    /**
     * How many values one decode may produce that read no bytes at all: structs without members,
     * arrays without elements, and what is made of only those. They take memory without data to
     * account it against; a program declares a few of them, not more.
     */
    static final int VALUES_READING_NOTHING = 1024;

    /**
     * How often one decode may read each byte of the data, counting the reads of members that
     * overlap. A UNION of a DWORD and its 32 bits reads each byte 9 times; strings that overlap
     * copy the bytes they are read from, so reading the same bytes again and again holds memory
     * the estimated costs do not see.
     */
    static final long READS_PER_BYTE = 64;

    private final Map<String, AdsDataTypeTableEntry> dataTypeTable;
    /** The enums, aliases and subranges this decoder followed, so each chain is walked once. */
    private final Map<AdsDataTypeTableEntry, AdsDataTypeTableEntry> resolved = new IdentityHashMap<>();

    public ValueDecoder(Map<String, AdsDataTypeTableEntry> dataTypeTable) {
        this.dataTypeTable = dataTypeTable;
    }

    /** Decodes a value out of the rest of the buffer. */
    public PlcValue decode(ReadBuffer rb, ResolvedAdsTag tag) throws BufferException {
        return decode(rb, tag, Long.MAX_VALUE);
    }

    /**
     * Decodes a value out of at most {@code maxBytes} of the buffer: one item's slot in an answer
     * that holds several. The budget is that of the slot, not of the items after it.
     */
    public PlcValue decode(ReadBuffer rb, ResolvedAdsTag tag, long maxBytes) throws BufferException {
        Decoding d = new Decoding(rb, maxBytes);
        // Partial-array result: produce nested PlcLists for the remaining dims, recurse into
        // the element type for the inner-most level.
        if (!tag.remainingArrayInfo().isEmpty()) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null || dataType.getArrayInfo().isEmpty()) {
                // A direct address's selection (0x4040/0[0..3]:INT): the type it names is that
                // of each element, which need not be in the table at all.
                return decodeDimensions(d, tag.dataTypeName(), tag.remainingArrayInfo(),
                    () -> dataType != null ? decodeEntry(d, rb, dataType)
                        : decodePrimitive(d, rb, tag.dataTypeName(), tag.stringLength()));
            }
            return decodeDimensions(d, rb, dataType, tag.remainingArrayInfo());
        }

        // Full-leaf decode based on plcValueType.
        if (tag.plcValueType() == PlcValueType.Struct) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown struct data type: " + tag.dataTypeName());
            }
            // Decoded as the type it stands for: a direct address may name an enum or an alias
            // of the table, which is no struct.
            return decodeEntry(d, rb, dataType);
        }
        if (tag.plcValueType() == PlcValueType.List) {
            // Whole array — type table has the dimensions.
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown array data type: " + tag.dataTypeName());
            }
            return decodeDimensions(d, rb, dataType, dataType.getArrayInfo());
        }
        // Scalar.
        return decodeLeaf(d, rb, tag.dataTypeName(), tag.plcValueType(), tag.stringLength());
    }

    /**
     * Decode {@code dims.size()} levels of nested PlcList, or a single element when there are no
     * dimensions left. The element type is taken from {@code arrayDataType.getSecondaryName()}.
     */
    private PlcValue decodeDimensions(Decoding d, ReadBuffer rb, AdsDataTypeTableEntry arrayDataType,
                                      List<AdsDataTypeArrayInfo> dims) throws BufferException {
        return decodeDimensions(d, arrayDataType.getMainName(), dims, () -> decodeArrayElement(d, rb, arrayDataType));
    }

    /**
     * Decode {@code dims.size()} levels of nested PlcList whose innermost values {@code element}
     * decodes, one call per element.
     */
    private PlcValue decodeDimensions(Decoding d, String typeName, List<AdsDataTypeArrayInfo> dims,
                                      ValueReader element) throws BufferException {
        if (dims.isEmpty()) {
            return element.read();
        }
        return decodeValue(d, COST_PER_VALUE, typeName, () -> {
            AdsDataTypeArrayInfo cur = dims.get(0);
            List<AdsDataTypeArrayInfo> rest = dims.subList(1, dims.size());
            long count = cur.getNumElements();
            // Every element is charged at least a value's cost or counts as one that reads
            // nothing, so an array with more elements than both have left cannot be decoded;
            // saying so up front spares the loop. The list is not pre-sized to the untrusted count.
            if (count > d.budget / COST_PER_VALUE + d.readingNothingLeft) {
                throw new BufferException("The data type table describes " + count + " elements of '"
                    + typeName + "', more than the data holds");
            }
            List<PlcValue> elements = new ArrayList<>((int) Math.min(count, MAX_INITIAL_CAPACITY));
            for (long i = 0; i < count; i++) {
                elements.add(decodeDimensions(d, typeName, rest, element));
            }
            return new PlcList(elements);
        });
    }

    /**
     * Decode a single array element. Element type comes from the array's secondary name.
     */
    private PlcValue decodeArrayElement(Decoding d, ReadBuffer rb,
                                        AdsDataTypeTableEntry arrayDataType) throws BufferException {
        String elementTypeName = arrayDataType.getSecondaryName();
        AdsDataTypeTableEntry elementType = dataTypeTable.get(elementTypeName);
        if (elementType != null) {
            return decodeEntry(d, rb, elementType);
        }
        // Primitive element NOT in the table — take type from secondary name (e.g. INT, BOOL,
        // STRING(80)). This is the common TC3 case for arrays of primitives.
        int stringLen = TagResolver.extractStringLength(elementTypeName);
        if (stringLen == 0 && (elementTypeName.equals("STRING") || elementTypeName.equals("WSTRING"))) {
            // Derive from total array bytes — only possible if we know element count.
            long totalElements = 1;
            for (AdsDataTypeArrayInfo dim : arrayDataType.getArrayInfo()) {
                totalElements *= dim.getNumElements();
            }
            if (totalElements == 0) {
                throw new BufferException("The dimensions of '" + arrayDataType.getMainName() + "' hold no elements");
            }
            long perElement = arrayDataType.getSize() / totalElements;
            stringLen = elementTypeName.equals("WSTRING") ? (int) (perElement / 2 - 1) : (int) (perElement - 1);
        }
        return decodePrimitive(d, rb, elementTypeName, stringLen);
    }

    /**
     * Decodes a value of a type described by a data type table entry. An enum, alias or subrange
     * is decoded as the type it names, so a struct alias is decoded as the struct and an enum as
     * its base type.
     */
    private PlcValue decodeEntry(Decoding d, ReadBuffer rb, AdsDataTypeTableEntry type) throws BufferException {
        type = AdsTypeResolution.underlyingType(dataTypeTable, type, resolved);
        if (!type.getArrayInfo().isEmpty()) {
            return decodeDimensions(d, rb, type, type.getArrayInfo());
        }
        if (!type.getChildren().isEmpty() || AdsTypeResolution.isEmptyStruct(type)) {
            return decodeStruct(d, rb, type);
        }
        AdsTypeResolution.Leaf leaf = AdsTypeResolution.leafOf(type);
        if (leaf == null) {
            throw new BufferException("Cannot decode a value of data type '" + type.getMainName()
                + "': it names no type PLC4X knows");
        }
        return decodeLeaf(d, rb, type.getMainName(), leaf.plcValueType(), leaf.stringLength());
    }

    /** Decodes a value of a primitive type that is not in the data type table, named by its type name. */
    private PlcValue decodePrimitive(Decoding d, ReadBuffer rb, String typeName, int stringLength) throws BufferException {
        PlcValueType plcType = AdsTypeResolution.primitiveValueType(typeName);
        if (plcType == null) {
            throw new BufferException("Cannot decode a value of data type '" + typeName
                + "': it is neither in the data type table nor a type PLC4X knows");
        }
        return decodeLeaf(d, rb, typeName, plcType, stringLength);
    }

    /** Decodes a single value and charges every byte it was read from. */
    private PlcValue decodeLeaf(Decoding d, ReadBuffer rb, String typeName, PlcValueType plcType,
                                int stringLength) throws BufferException {
        AdsTypeResolution.checkStringLength(plcType, stringLength);
        return decodeValue(d, COST_PER_VALUE, typeName, () -> {
            int start = rb.getPositionInBits();
            PlcValue value = DataItem.staticParse(rb, plcType, stringLength);
            d.read((rb.getPositionInBits() - start) / 8);
            return value;
        });
    }

    /**
     * Decodes a value of the type a data type table entry describes. An enum, alias or subrange is
     * decoded as the type it names.
     */
    public PlcValue decodeValueOf(ReadBuffer rb, AdsDataTypeTableEntry type) throws BufferException {
        return decodeEntry(new Decoding(rb, Long.MAX_VALUE), rb, type);
    }

    /** Visible for tests: decodes a struct from a fresh path. */
    PlcValue decodeStructForTest(ReadBuffer rb, AdsDataTypeTableEntry dataType) throws BufferException {
        return decodeStruct(new Decoding(rb, Long.MAX_VALUE), rb, dataType);
    }

    /**
     * Decodes one value: checks the nesting and charges what it cost. A value that read no bytes -
     * nothing inside it did - is not charged against the budget, which grows with the data, but
     * against the few such values a decode may have.
     */
    private PlcValue decodeValue(Decoding d, long cost, String typeName, ValueReader reader) throws BufferException {
        if (d.depth >= MAX_DECODE_DEPTH) {
            throw new BufferException("The data type table nests '" + typeName + "' deeper than "
                + MAX_DECODE_DEPTH + " levels");
        }
        d.depth++;
        try {
            long bytesReadBefore = d.bytesRead;
            PlcValue value = reader.read();
            d.account(cost, d.bytesRead == bytesReadBefore);
            return value;
        } finally {
            d.depth--;
        }
    }

    /**
     * Decodes a struct, refusing to descend into a type already being decoded on the way here.
     *
     * <p>The data type table is uploaded from the device, and a field's type is a name looked up in
     * it - so a struct can have a field of its own type, directly or round a longer loop. Nothing
     * about the table's shape prevents it, and the bound on how deeply the table may nest when it
     * is parsed does not apply: this recursion follows names into a flat map, not nesting.</p>
     */
    private PlcValue decodeStruct(Decoding d, ReadBuffer rb, AdsDataTypeTableEntry dataType) throws BufferException {
        String typeName = dataType.getMainName();
        if (!d.expanding.add(typeName)) {
            throw new BufferException("The data type table describes '" + typeName
                + "' as containing itself, so decoding it does not terminate");
        }
        try {
            return decodeValue(d, COST_PER_STRUCT, typeName, () -> decodeStructFields(d, rb, dataType));
        } finally {
            d.expanding.remove(typeName);
        }
    }

    /**
     * Decodes a struct, each member from its own offset. Members do not have to follow one
     * another: the members of a UNION all start at offset 0, and a member that is a bit
     * ({@code ST_Bits.Bit_3 : BIT}) has its offset counted in bits. Afterwards the buffer stands at
     * the end of the struct, padding included, which is where the next element of an array of
     * them begins.
     */
    private PlcValue decodeStructFields(Decoding d, ReadBuffer rb, AdsDataTypeTableEntry dataType) throws BufferException {
        Map<String, PlcValue> properties = new LinkedHashMap<>();
        long bytesReadBefore = d.bytesRead;
        long start = rb.getPositionInBits() / 8;
        long totalSize = dataType.getSize();
        long end = start + totalSize;

        for (AdsDataTypeTableEntry child : dataType.getChildren()) {
            // A member that has no place in the struct's memory, such as a property, or that
            // would lie outside the struct, which says the table is not to be trusted: passed
            // over, at a cost.
            if (child.getOffset() == NOT_STORED_IN_THE_STRUCT
                || (child.getFlagBitValues() ? child.getOffset() / 8 >= totalSize
                    : child.getOffset() + child.getSize() > totalSize)) {
                d.account(COST_PER_VALUE, false);
                continue;
            }
            if (child.getFlagBitValues()) {
                long byteOffset = child.getOffset() / 8;
                int bit = (int) (child.getOffset() % 8);
                seek(rb, start + byteOffset);
                int containing = rb.readBits(8)[0] & 0xFF;
                d.read(1);
                d.account(COST_PER_VALUE, false);
                properties.put(child.getMainName(), new PlcBOOL((containing & (1 << bit)) != 0));
                continue;
            }
            seek(rb, start + child.getOffset());

            String childTypeName = child.getSecondaryName();
            AdsDataTypeTableEntry childType = dataTypeTable.get(childTypeName);
            PlcValue value;
            if (childType == null) {
                // Primitive field whose type isn't in the table.
                int stringLen = TagResolver.extractStringLength(childTypeName);
                if (stringLen == 0) {
                    if (childTypeName.equals("STRING")) stringLen = (int) (child.getSize() - 1);
                    else if (childTypeName.equals("WSTRING")) stringLen = (int) (child.getSize() / 2 - 1);
                }
                value = decodePrimitive(d, rb, childTypeName, stringLen);
            } else {
                value = decodeEntry(d, rb, childType);
            }
            properties.put(child.getMainName(), value);
            end = Math.max(end, rb.getPositionInBits() / 8);
        }

        // Leave the cursor at the end of the struct, trailing padding included.
        seek(rb, end);
        // A struct none of whose members was read, such as one of only properties, still takes
        // its bytes: it counts as read from them, not as a value that occupies none.
        if (d.bytesRead == bytesReadBefore && end > start) {
            d.read(end - start);
        }
        return new PlcStruct(properties);
    }

    /** Moves the buffer to a byte position, failing like a read would when the data ends before it. */
    private static void seek(ReadBuffer rb, long bytePosition) throws BufferException {
        if (bytePosition > Integer.MAX_VALUE / 8) {
            throw new BufferException("Position " + bytePosition + " is beyond what a read buffer can hold");
        }
        try {
            rb.setPositionInBits((int) (bytePosition * 8));
        } catch (IllegalArgumentException e) {
            throw new BufferException("The data ends before byte " + bytePosition, e);
        }
    }

    /** Decodes one value; the lambdas of {@link #decodeValue} implement it. */
    @FunctionalInterface
    private interface ValueReader {
        PlcValue read() throws BufferException;
    }

    /** What one decode keeps track of on its way through the data type table. */
    private static final class Decoding {
        /** The structs being decoded on the way to the current value: one among them contains itself. */
        private final Set<String> expanding = new HashSet<>();
        private int depth;
        /** What is left of the memory this decode may take, as the costs estimate it. */
        private long budget;
        /** The bytes values were read from, a byte as often as it was read. */
        private long bytesRead;
        /** How many more values may read nothing at all. */
        private int readingNothingLeft = VALUES_READING_NOTHING;
        /** How many bytes values may be read from in all. */
        private final long maxBytesRead;

        private Decoding(ReadBuffer rb, long maxBytes) {
            // A read buffer holds at most 2^28 bytes, so this does not overflow.
            long data = Math.min(Math.max(rb.getRemainingBits(), 0) / 8, maxBytes);
            this.budget = data * DECODE_BUDGET_PER_BYTE + DECODE_BUDGET_WITHOUT_DATA;
            this.maxBytesRead = data * READS_PER_BYTE;
        }

        private void account(long cost, boolean readNothing) throws BufferException {
            if (readNothing) {
                if (readingNothingLeft == 0) {
                    throw new BufferException("The data type table describes more than "
                        + VALUES_READING_NOTHING + " values that occupy no bytes");
                }
                readingNothingLeft--;
                return;
            }
            if (cost > budget) {
                throw new BufferException("The data type table describes more values than the data holds");
            }
            budget -= cost;
        }

        private void read(long bytes) throws BufferException {
            bytesRead += bytes;
            if (bytesRead > maxBytesRead) {
                throw new BufferException("The data type table describes values that read the data more than "
                    + READS_PER_BYTE + " times over");
            }
            account(bytes * COST_PER_BYTE_READ, false);
        }
    }

    /** Suppress unused-import warning in environments where WithOption isn't needed. */
    @SuppressWarnings("unused")
    private static final WithOption[] UNUSED_KEEP_IMPORT = new WithOption[0];
}
