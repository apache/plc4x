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

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeArrayInfo;
import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsSymbolTableEntry;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.messages.PlcBrowseItem;
import org.apache.plc4x.java.api.model.ArrayInfo;
import org.apache.plc4x.java.api.types.PlcSubscriptionType;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcBrowseItem;
import org.apache.plc4x.java.spi.drivers.model.DefaultArrayInfo;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.apache.plc4x.java.spi.values.PlcUDINT;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.ArrayList;
import java.util.Collections;
import java.util.EnumSet;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.function.Function;

/**
 * Builds the browse items of one browse query: every symbol, with the members of its type,
 * recursively, as children.
 *
 * <p>The members come from the data type table the device uploads, where a member's type is a name
 * looked up in the table. Nothing about the table keeps a type from holding a member of its own
 * type, directly or round a longer loop, or from holding several members of the next type, level
 * after level: the first recursed until the stack overflowed, the second listed every path through
 * the table, a number that grows exponentially with the depth even though no type contains itself.
 * So a member whose type is already being listed on the way to it is listed without members, the
 * members are followed at most as deep as the data type table is parsed
 * ({@code max-data-type-table-depth}), and listing a member costs {@link #COST_PER_MEMBER} plus
 * the length of its address - which repeats the names above it - against a budget of
 * {@link #MAX_COST} per query: about half a million members with short names, more than the largest
 * programs declare in all their symbols together. Past the budget the members are left out (with a
 * warning) and the symbols themselves are still all listed. These are the bounds the Go driver
 * applies.</p>
 */
final class AdsBrowser {

    private static final Logger LOGGER = LoggerFactory.getLogger(AdsBrowser.class);

    /** What listing a member is estimated to take besides its address. */
    static final int COST_PER_MEMBER = 1024;

    /** The most one browse query may list members for. */
    static final long MAX_COST = 512L << 20;

    private final Function<String, Optional<AdsDataTypeTableEntry>> dataTypeLookup;
    private final int maxDepth;
    /** The array info of each type listed, built once: a type may declare 65535 dimensions. */
    private final Map<AdsDataTypeTableEntry, List<ArrayInfo>> arrayInfos = new IdentityHashMap<>();
    private long budgetLeft;
    private boolean exhausted;

    /**
     * @param dataTypeLookup finds a data type by name
     * @param maxDepth       how many levels of members are listed below a symbol
     * @param budget         the cost this query may list members for
     */
    AdsBrowser(Function<String, Optional<AdsDataTypeTableEntry>> dataTypeLookup, int maxDepth, long budget) {
        this.dataTypeLookup = dataTypeLookup;
        this.maxDepth = maxDepth;
        this.budgetLeft = budget;
    }

    /** Whether members were left out because the budget ran out. */
    boolean isExhausted() {
        return exhausted;
    }

    /** The browse item of a symbol of the given type, with its members. */
    PlcBrowseItem symbolItem(AdsSymbolTableEntry symbol, AdsDataTypeTableEntry dataType) {
        // Every symbol is listed; it costs like a member, so a table of many symbols of a large
        // type leaves the members out once the budget is spent.
        List<PlcBrowseItem> children = Collections.emptyList();
        if (charge(symbol.getName())) {
            Set<String> expanding = new HashSet<>();
            expanding.add(dataType.getMainName());
            children = memberItems(symbol.getName(), symbol.getGroup(), symbol.getOffset(),
                !symbol.getFlagReadOnly(), dataType, 0, expanding);
        }
        List<ArrayInfo> arrayInfo = arrayInfo(dataType);

        Map<String, PlcValue> options = new HashMap<>();
        options.put("comment", new PlcSTRING(symbol.getComment()));
        options.put("group-id", new PlcUDINT(symbol.getGroup()));
        options.put("offset", new PlcUDINT(symbol.getOffset()));
        options.put("size-in-bytes", new PlcUDINT(symbol.getSize()));
        return new DefaultPlcBrowseItem(
            new SymbolicAdsTag(symbol.getName(), plcValueTypeForBrowse(dataType), arrayInfo),
            symbol.getName(), true, !symbol.getFlagReadOnly(),
            EnumSet.of(PlcSubscriptionType.CYCLIC, PlcSubscriptionType.CHANGE_OF_STATE),
            false, arrayInfo, childMap(children), options);
    }

    /**
     * Charges listing the item at the given address against the budget.
     *
     * @return whether the budget covered it
     */
    private boolean charge(String address) {
        long cost = COST_PER_MEMBER + (long) address.length();
        if (cost > budgetLeft) {
            exhausted = true;
            budgetLeft = 0;
            return false;
        }
        budgetLeft -= cost;
        return true;
    }

    /**
     * The members of a type, each with its own members, recursively.
     *
     * @param depth     how many levels of members lie above these
     * @param expanding the types whose members are being listed on the way here
     */
    private List<PlcBrowseItem> memberItems(String basePath, long baseGroupId, long baseOffset, boolean parentWritable,
                                            AdsDataTypeTableEntry dataType, int depth, Set<String> expanding) {
        if (dataType.getArrayDimensions() > 0) {
            Optional<AdsDataTypeTableEntry> opt = dataTypeLookup.apply(dataType.getMainName());
            if (opt.isEmpty()) {
                LOGGER.warn("couldn't find datatype: {}", dataType.getMainName());
                return Collections.emptyList();
            }
            dataType = opt.get();
        }
        if (dataType.getNumChildren() == 0 || depth >= maxDepth) {
            return Collections.emptyList();
        }
        List<PlcBrowseItem> values = new ArrayList<>(dataType.getNumChildren());
        for (AdsDataTypeTableEntry child : dataType.getChildren()) {
            // Charged before anything else, a member left out included: looking at members
            // costs time even where none is listed.
            String itemAddress = basePath + "." + child.getMainName();
            if (!charge(itemAddress)) {
                break;
            }
            Optional<AdsDataTypeTableEntry> opt = dataTypeLookup.apply(child.getSecondaryName());
            if (opt.isEmpty()) {
                LOGGER.warn("couldn't find datatype: {} for child {}", child.getSecondaryName(), child.getMainName());
                continue;
            }
            AdsDataTypeTableEntry childDataType = opt.get();

            // A member of a type already being listed on the way here would list it again inside
            // itself, without end: it is listed without its members.
            List<PlcBrowseItem> children;
            String childTypeName = childDataType.getMainName();
            if (expanding.add(childTypeName)) {
                try {
                    children = memberItems(itemAddress, baseGroupId, baseOffset + child.getOffset(), parentWritable,
                        childDataType, depth + 1, expanding);
                } finally {
                    expanding.remove(childTypeName);
                }
            } else {
                children = Collections.emptyList();
            }

            Map<String, PlcValue> options = new HashMap<>();
            options.put("comment", new PlcSTRING(child.getComment()));
            options.put("group-id", new PlcUDINT(baseGroupId));
            options.put("offset", new PlcUDINT(baseOffset + child.getOffset()));
            options.put("size-in-bytes", new PlcUDINT(childDataType.getSize()));
            List<ArrayInfo> arrayInfo = arrayInfo(childDataType);
            values.add(new DefaultPlcBrowseItem(
                new SymbolicAdsTag(itemAddress, plcValueTypeForBrowse(childDataType), arrayInfo),
                child.getMainName(),
                true, parentWritable,
                EnumSet.of(PlcSubscriptionType.CYCLIC, PlcSubscriptionType.CHANGE_OF_STATE),
                false, arrayInfo, childMap(children), options));
        }
        return values;
    }

    private static Map<String, PlcBrowseItem> childMap(List<PlcBrowseItem> children) {
        Map<String, PlcBrowseItem> childMap = new HashMap<>();
        for (PlcBrowseItem child : children) {
            childMap.put(child.getName(), child);
        }
        return childMap;
    }

    private List<ArrayInfo> arrayInfo(AdsDataTypeTableEntry dataType) {
        return arrayInfos.computeIfAbsent(dataType, type -> {
            List<ArrayInfo> arrayInfo = new ArrayList<>(type.getArrayInfo().size());
            for (AdsDataTypeArrayInfo a : type.getArrayInfo()) {
                arrayInfo.add(new DefaultArrayInfo((int) a.getLowerBound(), (int) a.getUpperBound(), (int) a.getLowerBound(), true));
            }
            return Collections.unmodifiableList(arrayInfo);
        });
    }

    static PlcValueType plcValueTypeForBrowse(AdsDataTypeTableEntry dataTypeTableEntry) {
        String dataTypeName = (!dataTypeTableEntry.getSecondaryName().isEmpty() && !dataTypeTableEntry.getMainName().equals("BOOL")) ?
            dataTypeTableEntry.getSecondaryName() : dataTypeTableEntry.getMainName();
        if (dataTypeName.startsWith("STRING(")) dataTypeName = "STRING";
        else if (dataTypeName.startsWith("WSTRING(")) dataTypeName = "WSTRING";
        try {
            return PlcValueType.valueOf(dataTypeName);
        } catch (IllegalArgumentException e) {
            return PlcValueType.Struct;
        }
    }
}
