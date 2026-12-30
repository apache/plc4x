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
package org.apache.plc4x.java.umas;

import org.apache.plc4x.java.api.messages.PlcBrowseItem;
import org.apache.plc4x.java.umas.UmasConnection.BrowseTreeBuilder;
import org.apache.plc4x.java.umas.readwrite.UmasArrayDimension;
import org.apache.plc4x.java.umas.readwrite.UmasUDTDefinition;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The data dictionary is the device's to write, so it can describe a type that contains itself.
 * Walking that without noticing does not come back.
 */
class UmasBrowseTreeBuilderTest {

    private final Map<Integer, List<UmasUDTDefinition>> fields = new HashMap<>();
    private final Map<Integer, Integer> elementTypeIds = new HashMap<>();
    private final Map<Integer, List<UmasArrayDimension>> dimensions = new HashMap<>();

    private static UmasUDTDefinition field(String name, int dataType) {
        return new UmasUDTDefinition(dataType, 0, 0, 0, name);
    }

    private BrowseTreeBuilder builder() {
        return new BrowseTreeBuilder(fields, elementTypeIds, dimensions);
    }

    @Test
    void aStructThatNamesItselfIsListedWithoutItsFields() {
        // Type 100 has a field of type 100.
        fields.put(100, List.of(field("self", 100)));

        PlcBrowseItem item = assertDoesNotThrow(() -> builder().buildBrowseItem("root", 100));
        assertNotNull(item);
        assertEquals(1, item.getChildren().size(), "the field itself is still listed");
        assertTrue(item.getChildren().get("self").getChildren().isEmpty(),
            "but it is not expanded again, because that is where the walk would not end");
    }

    /**
     * The case a depth-1 check would miss: the loop closes two types later.
     */
    @Test
    void aLongerLoopIsAlsoNoticed() {
        fields.put(200, List.of(field("toB", 201)));
        fields.put(201, List.of(field("toC", 202)));
        fields.put(202, List.of(field("backToA", 200)));

        PlcBrowseItem item = assertDoesNotThrow(() -> builder().buildBrowseItem("root", 200));
        PlcBrowseItem b = item.getChildren().get("toB");
        PlcBrowseItem c = b.getChildren().get("toC");
        PlcBrowseItem backToA = c.getChildren().get("backToA");
        assertTrue(backToA.getChildren().isEmpty(), "the type that closes the loop stops the walk");
    }

    /**
     * The reason the check is scoped to the path and not the whole browse: one type used by two
     * different fields is ordinary, and both should be expanded.
     */
    @Test
    void aTypeUsedTwiceInDifferentBranchesIsExpandedInBoth() {
        fields.put(300, List.of(field("left", 301), field("right", 301)));
        fields.put(301, List.of(field("leaf", 0x0A)));

        PlcBrowseItem item = builder().buildBrowseItem("root", 300);
        assertEquals(1, item.getChildren().get("left").getChildren().size(),
            "the left branch expands the shared type");
        assertEquals(1, item.getChildren().get("right").getChildren().size(),
            "and so does the right, because neither is inside the other");
    }

    @Test
    void anArrayWhoseElementTypeLoopsBackIsReportedAsRawBytes() {
        // Type 400 is an array of 400.
        elementTypeIds.put(400, 400);

        PlcBrowseItem item = assertDoesNotThrow(() -> builder().buildBrowseItem("arr", 400));
        assertNotNull(item);
    }

    @Test
    void anOrdinaryNestedStructIsStillWalkedInFull() {
        fields.put(500, List.of(field("inner", 501)));
        fields.put(501, List.of(field("value", 0x0A)));

        PlcBrowseItem item = builder().buildBrowseItem("root", 500);
        assertEquals(1, item.getChildren().size());
        assertEquals(1, item.getChildren().get("inner").getChildren().size());
    }

    private static int countItems(PlcBrowseItem item) {
        int count = 1;
        for (PlcBrowseItem child : item.getChildren().values()) {
            count += countItems(child);
        }
        return count;
    }

    private static int depthOf(PlcBrowseItem item) {
        int deepest = 0;
        for (PlcBrowseItem child : item.getChildren().values()) {
            deepest = Math.max(deepest, 1 + depthOf(child));
        }
        return deepest;
    }

    /**
     * No type contains itself here, so the path-scoped guard never fires, yet every struct holds
     * twenty members of the next one: listing them all would be 20^8 items.
     */
    @Test
    void aStructHoldingManyMembersOfTheNextIsListedWithinTheBudget() {
        int levels = 8;
        int width = 20;
        for (int level = 0; level < levels; level++) {
            List<UmasUDTDefinition> members = new java.util.ArrayList<>();
            int memberType = level == levels - 1 ? 0x0A : 600 + level + 1;
            for (int i = 0; i < width; i++) {
                members.add(field("m" + i, memberType));
            }
            fields.put(600 + level, members);
        }
        int budgetMembers = 1000;
        BrowseTreeBuilder builder = new BrowseTreeBuilder(fields, elementTypeIds, dimensions,
            budgetMembers * (BrowseTreeBuilder.COST_PER_MEMBER + 3));

        PlcBrowseItem item = builder.buildBrowseItem("root", 600);

        assertTrue(builder.isExhausted(), "the budget ran out");
        int items = countItems(item);
        assertTrue(items <= budgetMembers + 1, items + " items for a budget of " + budgetMembers + " members");
        assertTrue(items > budgetMembers / 2, "the budget is used, not given up on: " + items);
    }

    @Test
    void theBudgetCoversAllSymbolsOfAQuery() {
        fields.put(700, List.of(field("a", 0x0A), field("b", 0x0A), field("c", 0x0A)));
        BrowseTreeBuilder builder = new BrowseTreeBuilder(fields, elementTypeIds, dimensions,
            4 * (BrowseTreeBuilder.COST_PER_MEMBER + 1));

        PlcBrowseItem first = builder.buildBrowseItem("first", 700);
        PlcBrowseItem second = builder.buildBrowseItem("second", 700);

        assertEquals(3, first.getChildren().size());
        assertEquals(1, second.getChildren().size(), "the second symbol gets what the first left");
        assertTrue(builder.isExhausted());
        PlcBrowseItem third = builder.buildBrowseItem("third", 700);
        assertNotNull(third, "the symbols themselves are always listed");
        assertTrue(third.getChildren().isEmpty());
    }

    @Test
    void anArrayMemberCostsItsDimensions() {
        // Type 801 is an array of INT with 255 dimensions; type 800 holds one member of it.
        elementTypeIds.put(801, 0x0A);
        List<UmasArrayDimension> dims = new java.util.ArrayList<>();
        for (int i = 0; i < 255; i++) {
            dims.add(new UmasArrayDimension(0L, 1L));
        }
        dimensions.put(801, dims);
        fields.put(800, List.of(field("arr", 801)));
        BrowseTreeBuilder builder = new BrowseTreeBuilder(fields, elementTypeIds, dimensions,
            BrowseTreeBuilder.COST_PER_MEMBER + 3 + 254 * BrowseTreeBuilder.COST_PER_DIMENSION);

        PlcBrowseItem item = builder.buildBrowseItem("root", 800);

        assertTrue(item.getChildren().isEmpty(), "a member reporting 255 dimensions costs them");
        assertTrue(builder.isExhausted());
    }

    @Test
    void membersAreListedSixteenLevelsDeep() {
        for (int level = 0; level < 20; level++) {
            fields.put(900 + level, List.of(field("next", 900 + level + 1)));
        }
        fields.put(920, List.of(field("leaf", 0x0A)));

        PlcBrowseItem item = builder().buildBrowseItem("root", 900);

        assertEquals(BrowseTreeBuilder.MAX_TYPE_NESTING_DEPTH, depthOf(item));
    }

    @Test
    void anOrdinaryDictionaryIsListedInFullWithoutWarnings() {
        fields.put(1000, List.of(field("inner", 1001), field("other", 1001)));
        fields.put(1001, List.of(field("value", 0x0A)));
        BrowseTreeBuilder builder = builder();

        assertEquals(5, countItems(builder.buildBrowseItem("root", 1000)));
        assertTrue(!builder.isExhausted() && !builder.foundSelfContainingType());
        builder.logWarnings();
    }

    @Test
    void aStructContainingItselfIsReported() {
        fields.put(1100, List.of(field("self", 1100)));
        BrowseTreeBuilder builder = builder();

        builder.buildBrowseItem("root", 1100);

        assertTrue(builder.foundSelfContainingType());
        builder.logWarnings();
    }
}
