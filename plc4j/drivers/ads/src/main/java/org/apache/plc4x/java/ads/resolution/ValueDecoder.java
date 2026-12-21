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
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.Map;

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
 */
public final class ValueDecoder {

    /**
     * Upper bound for the initial capacity of a list whose element count comes from the
     * (server-supplied) data type table. Prevents a bogus, attacker-controlled array dimension
     * from triggering an eager multi-GB allocation before any element is actually read. The list
     * still grows past this if that many elements really are present on the wire.
     */
    private static final int MAX_INITIAL_CAPACITY = 1024;

    /** The offset of a struct member that has no place in the struct's memory, such as a property. */
    private static final long NOT_STORED_IN_THE_STRUCT = 0xFFFFFFFFL;

    private final Map<String, AdsDataTypeTableEntry> dataTypeTable;

    public ValueDecoder(Map<String, AdsDataTypeTableEntry> dataTypeTable) {
        this.dataTypeTable = dataTypeTable;
    }

    public PlcValue decode(ReadBuffer rb, ResolvedAdsTag tag) throws BufferException {
        // Partial-array result: produce nested PlcLists for the remaining dims, recurse into
        // the element type for the inner-most level.
        if (!tag.remainingArrayInfo().isEmpty()) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown array data type: " + tag.dataTypeName());
            }
            return decodePartialArray(rb, dataType, tag.remainingArrayInfo(), new LinkedHashSet<>());
        }

        // Full-leaf decode based on plcValueType.
        if (tag.plcValueType() == PlcValueType.Struct) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown struct data type: " + tag.dataTypeName());
            }
            return decodeStruct(rb, AdsTypeResolution.underlyingType(dataTypeTable, dataType), new LinkedHashSet<>());
        }
        if (tag.plcValueType() == PlcValueType.List) {
            // Whole array — type table has the dimensions.
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown array data type: " + tag.dataTypeName());
            }
            return decodePartialArray(rb, dataType, dataType.getArrayInfo(), new LinkedHashSet<>());
        }
        // Scalar.
        return DataItem.staticParse(rb, tag.plcValueType(), tag.stringLength());
    }

    /**
     * Decode {@code dims.size()} levels of nested PlcList. The element type is taken from
     * {@code arrayDataType.getSecondaryName()}.
     */
    private PlcValue decodePartialArray(ReadBuffer rb,
                                        AdsDataTypeTableEntry arrayDataType,
                                        List<AdsDataTypeArrayInfo> dims,
                                        Set<String> expanding) throws BufferException {
        if (dims.isEmpty()) {
            return decodeArrayElement(rb, arrayDataType, expanding);
        }
        AdsDataTypeArrayInfo cur = dims.get(0);
        List<AdsDataTypeArrayInfo> rest = dims.subList(1, dims.size());
        long count = cur.getNumElements();
        // numElements is a wire-supplied unsigned 32-bit value (up to 0xFFFFFFFF). Reject counts
        // that don't fit a positive int before the (int) cast - otherwise a large value either
        // overflows to a negative capacity (NegativeArraySizeException) or forces an eager
        // multi-GB allocation (OOM / DoS). The list itself is not pre-sized to the untrusted
        // count: it grows as elements are actually decoded, and dataReader.read() throws once the
        // buffer is exhausted.
        if (count > Integer.MAX_VALUE) {
            throw new BufferException("Array count of " + count + " exceeds the maximum allowed count of " + Integer.MAX_VALUE);
        }
        List<PlcValue> elements = new ArrayList<>((int) Math.min(count, MAX_INITIAL_CAPACITY));
        for (long i = 0; i < count; i++) {
            elements.add(decodePartialArray(rb, arrayDataType, rest, expanding));
        }
        return new PlcList(elements);
    }

    /**
     * Decode a single array element. Element type comes from the array's secondary name.
     */
    private PlcValue decodeArrayElement(ReadBuffer rb,
                                        AdsDataTypeTableEntry arrayDataType,
                                        Set<String> expanding) throws BufferException {
        String elementTypeName = arrayDataType.getSecondaryName();
        AdsDataTypeTableEntry elementType = dataTypeTable.get(elementTypeName);
        if (elementType != null) {
            return decodeEntry(rb, elementType, expanding);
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
            long perElement = arrayDataType.getSize() / totalElements;
            stringLen = elementTypeName.equals("WSTRING") ? (int) (perElement / 2 - 1) : (int) (perElement - 1);
        }
        return decodePrimitive(rb, elementTypeName, stringLen);
    }

    /**
     * Decodes a value of a type described by a data type table entry. An enum, alias or subrange
     * is decoded as the type it names, so a struct alias is decoded as the struct and an enum as
     * its base type.
     */
    private PlcValue decodeEntry(ReadBuffer rb, AdsDataTypeTableEntry type,
                                 Set<String> expanding) throws BufferException {
        type = AdsTypeResolution.underlyingType(dataTypeTable, type);
        if (!type.getArrayInfo().isEmpty()) {
            return decodePartialArray(rb, type, type.getArrayInfo(), expanding);
        }
        if (!type.getChildren().isEmpty() || AdsTypeResolution.isEmptyStruct(type)) {
            return decodeStruct(rb, type, expanding);
        }
        AdsTypeResolution.Leaf leaf = AdsTypeResolution.leafType(dataTypeTable, type);
        if (leaf == null) {
            throw new BufferException("Cannot decode a value of data type '" + type.getMainName()
                + "': it names no type PLC4X knows");
        }
        return DataItem.staticParse(rb, leaf.plcValueType(), leaf.stringLength());
    }

    /** Decodes a value of a primitive type that is not in the data type table, named by its type name. */
    private static PlcValue decodePrimitive(ReadBuffer rb, String typeName, int stringLength) throws BufferException {
        PlcValueType plcType = AdsTypeResolution.primitiveValueType(typeName);
        if (plcType == null) {
            throw new BufferException("Cannot decode a value of data type '" + typeName
                + "': it is neither in the data type table nor a type PLC4X knows");
        }
        return DataItem.staticParse(rb, plcType, stringLength);
    }

    /**
     * Decodes a value of the type a data type table entry describes, such as the type of a
     * subscribed symbol. An enum, alias or subrange is decoded as the type it names.
     */
    public PlcValue decodeValueOf(ReadBuffer rb, AdsDataTypeTableEntry type) throws BufferException {
        return decodeEntry(rb, type, new LinkedHashSet<>());
    }

    /** Visible for tests: decodes a struct from a fresh path. */
    PlcValue decodeStructForTest(ReadBuffer rb, AdsDataTypeTableEntry dataType) throws BufferException {
        return decodeStruct(rb, dataType, new LinkedHashSet<>());
    }

    /**
     * Decodes a struct, refusing to descend into a type already being decoded on the way here.
     *
     * <p>The data type table is uploaded from the device, and a field's type is a name looked up in
     * it - so a struct can have a field of its own type, directly or round a longer loop. Nothing
     * about the table's shape prevents it, and the bound on how deeply the table may nest when it
     * is parsed does not apply: this recursion follows names into a flat map, not nesting.</p>
     *
     * @param expanding the type names already being decoded on this path
     */
    private PlcValue decodeStruct(ReadBuffer rb, AdsDataTypeTableEntry dataType,
                                  Set<String> expanding) throws BufferException {
        String typeName = dataType.getMainName();
        if (!expanding.add(typeName)) {
            throw new BufferException("The data type table describes '" + typeName
                + "' as containing itself, so decoding it does not terminate");
        }
        try {
            return decodeStructFields(rb, dataType, expanding);
        } finally {
            expanding.remove(typeName);
        }
    }

    /**
     * Decodes a struct, each member from its own offset. Members do not have to follow one
     * another: the members of a UNION all start at offset 0, and a member that is a bit
     * ({@code ST_Bits.Bit_3 : BIT}) has its offset counted in bits. Afterwards the buffer stands at
     * the end of the struct, padding included, which is where the next element of an array of
     * them begins.
     */
    private PlcValue decodeStructFields(ReadBuffer rb, AdsDataTypeTableEntry dataType,
                                        Set<String> expanding) throws BufferException {
        Map<String, PlcValue> properties = new LinkedHashMap<>();
        long start = rb.getPositionInBits() / 8;
        long totalSize = dataType.getSize();
        long end = start + totalSize;

        for (AdsDataTypeTableEntry child : dataType.getChildren()) {
            // A member that has no place in the struct's memory, such as a property.
            if (child.getOffset() == NOT_STORED_IN_THE_STRUCT) {
                continue;
            }
            if (child.getFlagBitValues()) {
                long byteOffset = child.getOffset() / 8;
                int bit = (int) (child.getOffset() % 8);
                if (byteOffset >= totalSize) {
                    continue;
                }
                seek(rb, start + byteOffset);
                int containing = rb.readBits(8)[0] & 0xFF;
                properties.put(child.getMainName(), new PlcBOOL((containing & (1 << bit)) != 0));
                continue;
            }
            // A member that would lie outside the struct says the table is not to be trusted.
            if (child.getOffset() + child.getSize() > totalSize) {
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
                value = decodePrimitive(rb, childTypeName, stringLen);
            } else {
                value = decodeEntry(rb, childType, expanding);
            }
            properties.put(child.getMainName(), value);
            end = Math.max(end, rb.getPositionInBits() / 8);
        }

        // Leave the cursor at the end of the struct, trailing padding included.
        seek(rb, end);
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

    /** Suppress unused-import warning in environments where WithOption isn't needed. */
    @SuppressWarnings("unused")
    private static final WithOption[] UNUSED_KEEP_IMPORT = new WithOption[0];
}
