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
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.api.WriteBuffer;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.values.PlcList;
import org.apache.plc4x.java.spi.values.PlcStruct;

import java.util.IdentityHashMap;
import java.util.List;
import java.util.Map;

/**
 * Mirror of {@link ValueDecoder}: walks a {@link PlcValue} guided by a
 * {@link ResolvedAdsTag} (and the data type table) and emits bytes in the layout the PLC
 * expects.
 *
 * <p>The sizes, offsets and string lengths the encoder pads to come from the data type table the
 * device uploads. Each is checked before anything is allocated for it: a member has to lie within
 * its struct, padding within the buffer, and a string's length within what a value can hold.</p>
 */
public final class ValueEncoder {

    /** The most a value may take: one AMS/TCP frame. */
    public static final int MAX_VALUE_SIZE = AdsTypeResolution.MAX_VALUE_SIZE;

    /** The offset of a struct member that has no place in the struct's memory, such as a property. */
    private static final long NOT_STORED_IN_THE_STRUCT = 0xFFFFFFFFL;

    private final Map<String, AdsDataTypeTableEntry> dataTypeTable;
    /** The enums, aliases and subranges this encoder followed, so each chain is walked once. */
    private final Map<AdsDataTypeTableEntry, AdsDataTypeTableEntry> resolved = new IdentityHashMap<>();

    public ValueEncoder(Map<String, AdsDataTypeTableEntry> dataTypeTable) {
        this.dataTypeTable = dataTypeTable;
    }

    public void encode(WriteBuffer wb, ResolvedAdsTag tag, PlcValue value) throws BufferException {
        // Partial-array write: caller supplied a nested PlcList for remaining dims.
        if (!tag.remainingArrayInfo().isEmpty()) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (!(value instanceof PlcList list)) {
                throw new PlcRuntimeException("Expected PlcList for array tag " + tag.dataTypeName());
            }
            if (dataType == null || dataType.getArrayInfo().isEmpty()) {
                // A direct address's selection (0x4040/0[0..3]:INT): the type it names is that
                // of each element, which need not be in the table at all.
                encodeDimensions(wb, tag.remainingArrayInfo(), list, element -> {
                    if (dataType != null) {
                        encodeEntry(wb, dataType, element, "element");
                    } else {
                        encodePrimitive(wb, element, tag.dataTypeName(), tag.stringLength());
                    }
                });
                return;
            }
            encodePartialArray(wb, dataType, tag.remainingArrayInfo(), list);
            return;
        }
        if (tag.plcValueType() == PlcValueType.Struct) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown struct data type: " + tag.dataTypeName());
            }
            // Encoded as the type it stands for: a direct address may name an enum or an alias
            // of the table, which is no struct.
            encodeEntry(wb, dataType, value, "tag " + tag.dataTypeName());
            return;
        }
        if (tag.plcValueType() == PlcValueType.List) {
            AdsDataTypeTableEntry dataType = dataTypeTable.get(tag.dataTypeName());
            if (dataType == null) {
                throw new BufferException("Unknown array data type: " + tag.dataTypeName());
            }
            if (!(value instanceof PlcList list)) {
                throw new PlcRuntimeException("Expected PlcList for array tag " + tag.dataTypeName());
            }
            encodePartialArray(wb, dataType, dataType.getArrayInfo(), list);
            return;
        }
        AdsTypeResolution.checkStringLength(tag.plcValueType(), tag.stringLength());
        DataItem.staticSerialize(wb, value, tag.plcValueType(), tag.stringLength());
    }

    private void encodePartialArray(WriteBuffer wb,
                                    AdsDataTypeTableEntry arrayDataType,
                                    List<AdsDataTypeArrayInfo> dims,
                                    PlcList list) throws BufferException {
        encodeDimensions(wb, dims, list, v -> encodeLeafElement(wb, arrayDataType, v));
    }

    /**
     * Encodes {@code dims.size()} levels of nested PlcList, handing each innermost value - one
     * element, whatever its type - to {@code element}. A list given for an element is that
     * element's value, as the decoder reads an element that is itself an array: spreading it over
     * the elements wrote the inner array's values as elements of the outer one.
     */
    private void encodeDimensions(WriteBuffer wb, List<AdsDataTypeArrayInfo> dims, PlcList list,
                                  ElementWriter element) throws BufferException {
        if (dims.isEmpty()) {
            // No dimension left to spread it over, as the decoder reads it: one element.
            element.write(list);
            return;
        }
        AdsDataTypeArrayInfo cur = dims.get(0);
        long expected = cur.getNumElements();
        if (list.getList().size() != expected) {
            throw new PlcRuntimeException("PlcList size mismatch for array dimension: expected "
                + expected + ", got " + list.getList().size());
        }
        List<AdsDataTypeArrayInfo> rest = dims.subList(1, dims.size());
        for (PlcValue v : list.getList()) {
            if (rest.isEmpty()) {
                element.write(v);
            } else {
                if (!(v instanceof PlcList inner)) {
                    throw new PlcRuntimeException("Expected nested PlcList for multi-dim array");
                }
                encodeDimensions(wb, rest, inner, element);
            }
        }
    }

    /** Encodes one element of an array. */
    @FunctionalInterface
    private interface ElementWriter {
        void write(PlcValue element) throws BufferException;
    }

    /** Encode a single element of {@code arrayDataType}; element type from secondary name. */
    private void encodeLeafElement(WriteBuffer wb, AdsDataTypeTableEntry arrayDataType,
                                   PlcValue value) throws BufferException {
        String elementTypeName = arrayDataType.getSecondaryName();
        AdsDataTypeTableEntry elementType = dataTypeTable.get(elementTypeName);
        if (elementType != null) {
            encodeEntry(wb, elementType, value, "array element");
            return;
        }
        int stringLen = TagResolver.extractStringLength(elementTypeName);
        if (stringLen == 0 && (elementTypeName.equals("STRING") || elementTypeName.equals("WSTRING"))) {
            long totalElements = 1;
            for (AdsDataTypeArrayInfo dim : arrayDataType.getArrayInfo()) {
                totalElements *= dim.getNumElements();
            }
            long perElement = arrayDataType.getSize() / totalElements;
            stringLen = elementTypeName.equals("WSTRING") ? (int) (perElement / 2 - 1) : (int) (perElement - 1);
        }
        encodePrimitive(wb, value, elementTypeName, stringLen);
    }

    /**
     * Encodes a value of a type described by a data type table entry. An enum, alias or subrange
     * is encoded as the type it names, so a struct alias is encoded as the struct and an enum as
     * its base type.
     */
    private void encodeEntry(WriteBuffer wb, AdsDataTypeTableEntry type, PlcValue value,
                             String what) throws BufferException {
        type = AdsTypeResolution.underlyingType(dataTypeTable, type, resolved);
        if (!type.getArrayInfo().isEmpty()) {
            if (!(value instanceof PlcList list)) {
                throw new PlcRuntimeException("Expected PlcList for array " + what);
            }
            encodePartialArray(wb, type, type.getArrayInfo(), list);
            return;
        }
        if (!type.getChildren().isEmpty() || AdsTypeResolution.isEmptyStruct(type)) {
            if (!(value instanceof PlcStruct s)) {
                throw new PlcRuntimeException("Expected PlcStruct for struct " + what);
            }
            encodeStruct(wb, type, s);
            return;
        }
        AdsTypeResolution.Leaf leaf = AdsTypeResolution.leafOf(type);
        if (leaf == null) {
            throw new BufferException("Cannot encode a value of data type '" + type.getMainName()
                + "': it names no type PLC4X knows");
        }
        AdsTypeResolution.checkStringLength(leaf.plcValueType(), leaf.stringLength());
        DataItem.staticSerialize(wb, value, leaf.plcValueType(), leaf.stringLength());
    }

    /** Encodes a value of a primitive type that is not in the data type table, named by its type name. */
    private static void encodePrimitive(WriteBuffer wb, PlcValue value, String typeName,
                                        int stringLength) throws BufferException {
        PlcValueType plcType = AdsTypeResolution.primitiveValueType(typeName);
        if (plcType == null) {
            throw new BufferException("Cannot encode a value of data type '" + typeName
                + "': it is neither in the data type table nor a type PLC4X knows");
        }
        AdsTypeResolution.checkStringLength(plcType, stringLength);
        DataItem.staticSerialize(wb, value, plcType, stringLength);
    }

    private void encodeStruct(WriteBuffer wb, AdsDataTypeTableEntry dataType, PlcStruct s) throws BufferException {
        int startBytePos = wb.getPositionInBits() / 8;
        long totalSize = dataType.getSize();
        long curPos = 0;
        for (AdsDataTypeTableEntry child : dataType.getChildren()) {
            if (child.getOffset() == NOT_STORED_IN_THE_STRUCT) continue;
            // A member has to lie within its struct: its offset is what the padding before it is
            // counted from. A BIT member's offset is counted in bits.
            if (child.getFlagBitValues() ? child.getOffset() / 8 >= totalSize
                : child.getOffset() + child.getSize() > totalSize) {
                throw new BufferException("Member '" + child.getMainName() + "' lies outside the "
                    + totalSize + " bytes of '" + dataType.getMainName() + "'");
            }
            if (child.getOffset() < curPos) continue;
            // Only a BIT member gets here past its struct's size: its offset is counted in bits.
            if (child.getOffset() + child.getSize() > totalSize) continue;

            if (child.getOffset() > curPos) {
                writeZeroBytes(wb, child.getOffset() - curPos);
                curPos = (wb.getPositionInBits() / 8) - startBytePos;
            }

            PlcValue v = s.getValue(child.getMainName());
            if (v == null) {
                // Case-insensitive fallback (TC2/TC3 casing differences and user-supplied keys).
                for (String key : s.getKeys()) {
                    if (key.equalsIgnoreCase(child.getMainName())) {
                        v = s.getValue(key);
                        break;
                    }
                }
            }
            if (v == null) {
                throw new PlcRuntimeException("Missing struct field: " + child.getMainName());
            }

            String childTypeName = child.getSecondaryName();
            AdsDataTypeTableEntry childType = dataTypeTable.get(childTypeName);
            if (childType == null) {
                int stringLen = TagResolver.extractStringLength(childTypeName);
                if (stringLen == 0) {
                    if (childTypeName.equals("STRING")) stringLen = (int) (child.getSize() - 1);
                    else if (childTypeName.equals("WSTRING")) stringLen = (int) (child.getSize() / 2 - 1);
                }
                encodePrimitive(wb, v, childTypeName, stringLen);
            } else {
                encodeEntry(wb, childType, v, "field " + child.getMainName());
            }
            curPos = (wb.getPositionInBits() / 8) - startBytePos;
        }
        if (curPos < totalSize) {
            writeZeroBytes(wb, totalSize - curPos);
        }
    }

    /**
     * Pads with zeros, after checking that they fit the buffer, which is sized to the value: the
     * count comes from the device's data type table.
     */
    private static void writeZeroBytes(WriteBuffer wb, long n) throws BufferException {
        if (n > wb.getRemainingBits() / 8) {
            throw new BufferException("Padding of " + n + " bytes does not fit in the "
                + (wb.getRemainingBits() / 8) + " bytes left of the value");
        }
        wb.writeBits((int) n * 8, new byte[(int) n]);
    }
}
