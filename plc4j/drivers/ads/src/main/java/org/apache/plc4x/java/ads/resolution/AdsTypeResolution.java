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

import org.apache.plc4x.java.ads.readwrite.AdsDataType;
import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsDatatypeId;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;

import java.util.HashMap;
import java.util.HashSet;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/**
 * Resolves the type of a value from its data type table entry.
 *
 * <p>The main name of an entry is the type's own name. For a primitive that is all there is to
 * know ({@code INT}, {@code STRING(80)}), but most of the types a program declares are named after
 * something else: an enum ({@code E_Mode}, based on INT), an alias ({@code T_MaxString} for
 * STRING(255), {@code HRESULT} for DINT, a struct alias), a subrange ({@code INT (-4095..4095)}).
 * Their main name is not a type PLC4X knows; the type they stand for is in the secondary name,
 * possibly through more than one step. Pointers and references name their target in the secondary
 * name too, but what is stored is an address.</p>
 *
 * <p>The order follows what the entry itself says, most specific first:</p>
 * <ol>
 *   <li>a pointer, reference or interface is an unsigned integer of the entry's size,</li>
 *   <li>a main name that is a primitive is that primitive (so TIME stays TIME, not UDINT),</li>
 *   <li>otherwise the secondary name is followed to the type it names,</li>
 *   <li>and when no name in the entry is a type PLC4X knows, the entry's numeric ADS type id
 *   decides.</li>
 * </ol>
 * <p>A function block or interface without members is stored as a pointer-sized value, and a
 * struct without members as nothing at all.</p>
 *
 * <p>This mirrors the type resolution of the Go driver, so the two read the same program the
 * same way.</p>
 */
final class AdsTypeResolution {

    /** The value type of an entry read as a single value, and the length of a STRING/WSTRING. */
    record Leaf(PlcValueType plcValueType, int stringLength) {
    }

    /**
     * The most a value may take: one AMS/TCP frame. A value is read and written whole, so a larger
     * one can be neither; the sizes and offsets that would make one larger come from the device.
     */
    static final int MAX_VALUE_SIZE = 16 * 1024 * 1024;

    /**
     * The longest STRING(n) or WSTRING(n) a type name or a type's size may declare: a WSTRING of
     * this length fills a frame. Its length in bits, which the generated code computes as an int,
     * stays far below the overflow.
     */
    static final int MAX_STRING_LENGTH = MAX_VALUE_SIZE / 2 - 1;

    private AdsTypeResolution() {
    }

    /**
     * The {@code n} of a {@code STRING(n)} or {@code WSTRING(n)}, or {@code -1} when the name is
     * not one or declares more than {@link #MAX_STRING_LENGTH} characters.
     */
    static int sizedStringLength(String name) {
        int open;
        if (name.startsWith("STRING(")) {
            open = "STRING(".length();
        } else if (name.startsWith("WSTRING(")) {
            open = "WSTRING(".length();
        } else {
            return -1;
        }
        int close = name.length() - 1;
        // Eight digits are more than the bound has, and less than a long overflows on.
        if (close <= open || close - open > 8 || name.charAt(close) != ')') {
            return -1;
        }
        long length = 0;
        for (int i = open; i < close; i++) {
            char c = name.charAt(i);
            if (c < '0' || c > '9') {
                return -1;
            }
            length = length * 10 + (c - '0');
        }
        return length <= MAX_STRING_LENGTH ? (int) length : -1;
    }

    /**
     * Fails for a STRING or WSTRING whose length is negative or longer than
     * {@link #MAX_STRING_LENGTH}: whatever the length was derived from, a type name or a size the
     * device declared, a value that long cannot be sent or received.
     */
    static void checkStringLength(PlcValueType type, int stringLength) throws BufferException {
        if ((type == PlcValueType.STRING || type == PlcValueType.WSTRING)
            && (stringLength < 0 || stringLength > MAX_STRING_LENGTH)) {
            throw new BufferException("A " + type + " of " + stringLength + " characters is not one a value can hold:"
                + " the length must be between 0 and " + MAX_STRING_LENGTH);
        }
    }

    /**
     * How many names a chain of enums, aliases and subranges is followed: real programs name
     * through a handful at most. The chain comes from the device's data type table, and is walked
     * for every value decoded of its type.
     */
    static final int MAX_ALIAS_CHAIN = 64;

    /**
     * Follows an entry that only names another type - an enum, an alias or a subrange - to that
     * type, so a struct alias is decoded as the struct and an enum as its base type. Anything that
     * carries its own layout (members, array dimensions), a pointer and a primitive are returned
     * as they are. A name that does not resolve, a chain that comes back to itself, or one longer
     * than {@link #MAX_ALIAS_CHAIN}, ends the walk at the last entry that was found.
     */
    static AdsDataTypeTableEntry underlyingType(Map<String, AdsDataTypeTableEntry> dataTypeTable,
                                                AdsDataTypeTableEntry entry) {
        Set<String> visited = new HashSet<>();
        visited.add(entry.getMainName());
        for (int step = 0; step < MAX_ALIAS_CHAIN; step++) {
            if (!entry.getArrayInfo().isEmpty() || !entry.getChildren().isEmpty() || isPointerType(entry)) {
                return entry;
            }
            if (primitiveValueType(entry.getMainName()) != null) {
                return entry;
            }
            String next = entry.getSecondaryName();
            if (next == null || next.isEmpty() || !visited.add(next)) {
                return entry;
            }
            AdsDataTypeTableEntry target = dataTypeTable.get(next);
            if (target == null) {
                return entry;
            }
            entry = target;
        }
        return entry;
    }

    /**
     * {@link #underlyingType}, remembered per entry in {@code resolved}: a decoder or encoder walks
     * a chain once per type, not once per value.
     */
    static AdsDataTypeTableEntry underlyingType(Map<String, AdsDataTypeTableEntry> dataTypeTable,
                                                AdsDataTypeTableEntry entry,
                                                Map<AdsDataTypeTableEntry, AdsDataTypeTableEntry> resolved) {
        return resolved.computeIfAbsent(entry, e -> underlyingType(dataTypeTable, e));
    }

    /**
     * The value type of an entry read as a single value, or {@code null} when it is a struct, an
     * array, or nothing below can make sense of it.
     */
    static Leaf leafType(Map<String, AdsDataTypeTableEntry> dataTypeTable, AdsDataTypeTableEntry entry) {
        return leafOf(underlyingType(dataTypeTable, entry));
    }

    /** {@link #leafType} of an entry {@link #underlyingType} already resolved. */
    static Leaf leafOf(AdsDataTypeTableEntry entry) {
        if (!entry.getArrayInfo().isEmpty() || !entry.getChildren().isEmpty()) {
            return null;
        }
        if (isPointerType(entry)) {
            PlcValueType address = unsignedOfSize(entry.getSize());
            return address == null ? null : new Leaf(address, 0);
        }
        PlcValueType primitive = primitiveValueType(entry.getMainName());
        if (primitive != null) {
            return new Leaf(primitive, stringLength(entry.getMainName(), primitive, entry.getSize()));
        }
        return valueTypeForAdsTypeId(entry);
    }

    /** Whether an entry is a struct without members, which occupies no bytes. */
    static boolean isEmptyStruct(AdsDataTypeTableEntry entry) {
        return entry.getDataType() == AdsDatatypeId.ADST_BIGTYPE
            && entry.getChildren().isEmpty() && entry.getArrayInfo().isEmpty() && entry.getSize() == 0;
    }

    /**
     * Whether what an entry stores is an address: a POINTER TO, a REFERENCE TO, an interface, or
     * one of the pointer-sized types TwinCAT declares for them.
     */
    static boolean isPointerType(AdsDataTypeTableEntry entry) {
        if (!entry.getChildren().isEmpty() || !entry.getArrayInfo().isEmpty()) {
            return false;
        }
        if (entry.getFlagReferenceTo() || entry.getFlagPlcPointerType()) {
            return true;
        }
        String name = entry.getMainName();
        if (name.startsWith("POINTER TO ") || name.startsWith("REFERENCE TO ")) {
            return true;
        }
        return switch (name) {
            case "PVOID", "UXINT", "XINT", "XWORD" -> true;
            default -> false;
        };
    }

    /**
     * The value type a primitive type name stands for, or {@code null}. TwinCAT 2 spells some of
     * them differently ({@code INT16}, {@code DT}), which {@link AdsDataType} knows.
     */
    static PlcValueType primitiveValueType(String name) {
        if (name == null || name.isEmpty()) {
            return null;
        }
        if (name.equals("STRING") || (name.startsWith("STRING(") && sizedStringLength(name) >= 0)) {
            return PlcValueType.STRING;
        }
        if (name.equals("WSTRING") || (name.startsWith("WSTRING(") && sizedStringLength(name) >= 0)) {
            return PlcValueType.WSTRING;
        }
        return PRIMITIVES.get(name.toUpperCase(Locale.ROOT));
    }

    /**
     * The primitive type names: those of PLC4X's value types, then the ADS spellings. Looked up in
     * a map rather than by {@code valueOf}, which throws for every name that is not one - and
     * most names in a data type table are not.
     */
    private static final Map<String, PlcValueType> PRIMITIVES = primitives();

    private static Map<String, PlcValueType> primitives() {
        Map<String, PlcValueType> primitives = new HashMap<>();
        for (AdsDataType type : AdsDataType.values()) {
            primitives.put(type.name(), type.getPlcValueType());
        }
        for (PlcValueType type : PlcValueType.values()) {
            if (type != PlcValueType.NULL && type != PlcValueType.RAW_BYTE_ARRAY) {
                primitives.put(type.name(), type);
            }
        }
        return primitives;
    }

    private static int stringLength(String name, PlcValueType type, long size) {
        if (type != PlcValueType.STRING && type != PlcValueType.WSTRING) {
            return 0;
        }
        int declared = TagResolver.extractStringLength(name);
        if (declared != 0) {
            return declared;
        }
        // A bare STRING/WSTRING: the size holds the terminator.
        return type == PlcValueType.WSTRING ? (int) (size / 2 - 1) : (int) (size - 1);
    }

    /** The unsigned integer that holds an address of the given size: 32 or 64 bit. */
    private static PlcValueType unsignedOfSize(long size) {
        if (size == 4) {
            return PlcValueType.UDINT;
        }
        if (size == 8) {
            return PlcValueType.ULINT;
        }
        return null;
    }

    /**
     * The value type of an entry from its numeric ADS type id, the last resort when no name in
     * the entry is a type PLC4X knows. The id says how the value is encoded, not what it means,
     * so it is only consulted after the names.
     */
    private static Leaf valueTypeForAdsTypeId(AdsDataTypeTableEntry entry) {
        AdsDatatypeId id = entry.getDataType();
        if (id == null) {
            return null;
        }
        long size = entry.getSize();
        return switch (id) {
            case ADST_BIT -> new Leaf(PlcValueType.BOOL, 0);
            case ADST_INT8 -> new Leaf(PlcValueType.SINT, 0);
            case ADST_UINT8 -> new Leaf(PlcValueType.USINT, 0);
            case ADST_INT16 -> new Leaf(PlcValueType.INT, 0);
            case ADST_UINT16 -> new Leaf(PlcValueType.UINT, 0);
            case ADST_INT32 -> new Leaf(PlcValueType.DINT, 0);
            case ADST_UINT32 -> new Leaf(PlcValueType.UDINT, 0);
            case ADST_INT64 -> new Leaf(PlcValueType.LINT, 0);
            case ADST_UINT64 -> new Leaf(PlcValueType.ULINT, 0);
            case ADST_REAL32 -> new Leaf(PlcValueType.REAL, 0);
            case ADST_REAL64 -> new Leaf(PlcValueType.LREAL, 0);
            // The size holds the terminating zero.
            case ADST_STRING -> size >= 1 && size - 1 <= MAX_STRING_LENGTH
                ? new Leaf(PlcValueType.STRING, (int) (size - 1)) : null;
            case ADST_WSTRING -> size >= 2 && size / 2 - 1 <= MAX_STRING_LENGTH
                ? new Leaf(PlcValueType.WSTRING, (int) (size / 2 - 1)) : null;
            // A function block or interface without members is stored as a pointer.
            case ADST_BIGTYPE -> {
                PlcValueType address = unsignedOfSize(size);
                yield address == null ? null : new Leaf(address, 0);
            }
            default -> null;
        };
    }
}
