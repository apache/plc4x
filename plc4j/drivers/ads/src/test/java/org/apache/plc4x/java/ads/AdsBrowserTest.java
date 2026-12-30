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
import org.apache.plc4x.java.ads.resolution.AdsTableFixtures;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.messages.PlcBrowseItem;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.*;
import static org.junit.jupiter.api.Assertions.*;

/**
 * Browsing lists the members of every symbol's type, recursively, from the data type table the
 * device uploads. These tables make an unbounded browse recurse without end or list a number of
 * members that grows exponentially with the depth.
 */
class AdsBrowserTest {

    private final Map<String, AdsDataTypeTableEntry> table = new HashMap<>();

    private void add(AdsDataTypeTableEntry entry) {
        table.put(entry.getMainName(), entry);
    }

    private AdsBrowser browser(int maxDepth, long budget) {
        return new AdsBrowser(name -> Optional.ofNullable(table.get(name)), maxDepth, budget);
    }

    private PlcBrowseItem browse(AdsBrowser browser, String symbolName, String typeName) {
        return browser.symbolItem(AdsTableFixtures.symbol(symbolName, typeName, 0x4040, 16, 4), table.get(typeName));
    }

    private static int count(PlcBrowseItem item) {
        int n = 1;
        for (PlcBrowseItem child : item.getChildren().values()) {
            n += count(child);
        }
        return n;
    }

    private static int depth(PlcBrowseItem item) {
        int deepest = 0;
        for (PlcBrowseItem child : item.getChildren().values()) {
            deepest = Math.max(deepest, depth(child));
        }
        return deepest + 1;
    }

    @Test
    void aStructContainingItselfIsListedWithoutItsMembersInsideItself() {
        add(scalar("INT", 2));
        add(struct("ST_Self", 4, List.of(field("value", "INT", 0, 2), field("self", "ST_Self", 2, 2))));

        PlcBrowseItem item = browse(browser(1000, AdsBrowser.MAX_COST), "MAIN.self", "ST_Self");

        PlcBrowseItem self = item.getChildren().get("self");
        assertNotNull(self);
        assertEquals("MAIN.self.self", ((SymbolicAdsTag) self.getTag()).getSymbolicAddress());
        assertTrue(self.getChildren().isEmpty());
        assertNotNull(item.getChildren().get("value"));
    }

    @Test
    void aLongerLoopEndsWhereItComesBack() {
        add(struct("ST_A", 1, List.of(field("b", "ST_B", 0, 1))));
        add(struct("ST_B", 1, List.of(field("c", "ST_C", 0, 1))));
        add(struct("ST_C", 1, List.of(field("a", "ST_A", 0, 1))));

        PlcBrowseItem item = browse(browser(1000, AdsBrowser.MAX_COST), "MAIN.a", "ST_A");

        // ST_A, its b (ST_B), b.c (ST_C) and b.c.a (ST_A again, without members).
        assertEquals(4, count(item));
    }

    @Test
    void aTypeUsedOnTwoPathsIsListedOnBoth() {
        add(scalar("INT", 2));
        add(struct("ST_Inner", 2, List.of(field("v", "INT", 0, 2))));
        add(struct("ST_Outer", 4, List.of(field("a", "ST_Inner", 0, 2), field("b", "ST_Inner", 2, 2))));

        PlcBrowseItem item = browse(browser(20, AdsBrowser.MAX_COST), "MAIN.outer", "ST_Outer");

        assertNotNull(item.getChildren().get("a").getChildren().get("v"));
        PlcBrowseItem bv = item.getChildren().get("b").getChildren().get("v");
        assertEquals(PlcValueType.INT, ((SymbolicAdsTag) bv.getTag()).getPlcValueType());
        assertEquals(16L + 2, bv.getOptions().get("offset").getLong());
    }

    @Test
    void membersFanningOutAreListedOnlyWithinTheBudget() {
        // Each type holds two members of the next: 2^20 paths from twenty types.
        int types = 20;
        add(scalar("INT", 2));
        for (int i = 0; i < types; i++) {
            String member = i == types - 1 ? "INT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 2, List.of(field("a", member, 0, 2), field("b", member, 0, 2))));
        }
        long budget = 1024 * 1024;
        AdsBrowser browser = browser(types, budget);

        PlcBrowseItem item = browse(browser, "MAIN.tree", "ST_0");

        assertTrue(browser.isExhausted());
        assertTrue(count(item) - 1 <= budget / AdsBrowser.COST_PER_MEMBER, "listed " + count(item));
        assertTrue(count(item) > 100, "listed " + count(item));
    }

    @Test
    void theSymbolsAreListedEvenWhenTheBudgetIsSpent() {
        add(scalar("INT", 2));
        add(struct("ST_Pair", 4, List.of(field("a", "INT", 0, 2), field("b", "INT", 2, 2))));
        // Room for the first symbol and its first member, but not its second.
        AdsBrowser browser = browser(20, 2L * AdsBrowser.COST_PER_MEMBER + 30);

        PlcBrowseItem first = browse(browser, "MAIN.first", "ST_Pair");
        PlcBrowseItem second = browse(browser, "MAIN.second", "ST_Pair");

        assertEquals(1, first.getChildren().size());
        assertEquals("MAIN.second", second.getName());
        assertTrue(second.getChildren().isEmpty());
        assertTrue(browser.isExhausted());
    }

    @Test
    void membersAreFollowedAsDeepAsTheTableIsParsed() {
        int types = 30;
        add(scalar("INT", 2));
        for (int i = 0; i < types; i++) {
            String member = i == types - 1 ? "INT" : "ST_" + (i + 1);
            add(struct("ST_" + i, 2, List.of(field("m", member, 0, 2))));
        }

        PlcBrowseItem item = browse(browser(20, AdsBrowser.MAX_COST), "MAIN.deep", "ST_0");

        // The symbol and twenty levels of members.
        assertEquals(21, depth(item));
    }

    @Test
    void membersOfAnUnknownTypeAreLeftOut() {
        add(scalar("INT", 2));
        add(struct("ST_Partly", 4, List.of(field("known", "INT", 0, 2), field("unknown", "T_Missing", 2, 2))));

        PlcBrowseItem item = browse(browser(20, AdsBrowser.MAX_COST), "MAIN.partly", "ST_Partly");

        assertEquals(List.of("known"), List.copyOf(item.getChildren().keySet()));
    }

    @Test
    void anArrayIsListedWithItsDimensionsAndTheTypesNamedForBrowsing() {
        add(scalar("BOOL", 1));
        add(stringType(80));
        add(wstringType(10));
        add(struct("ST_Mixed", 104, List.of(field("flag", "BOOL", 0, 1), field("text", "STRING(80)", 1, 81),
            field("wide", "WSTRING(10)", 82, 22))));
        add(array("ARR_Mixed", "ST_Mixed", 208, List.of(dim(1, 2))));

        PlcBrowseItem item = browse(browser(20, AdsBrowser.MAX_COST), "MAIN.arr", "ARR_Mixed");

        assertEquals(1, item.getArrayInformation().size());
        assertEquals(PlcValueType.Struct, AdsBrowser.plcValueTypeForBrowse(table.get("ARR_Mixed")));
        assertEquals(PlcValueType.BOOL, AdsBrowser.plcValueTypeForBrowse(table.get("BOOL")));
        assertEquals(PlcValueType.STRING, AdsBrowser.plcValueTypeForBrowse(table.get("STRING(80)")));
        assertEquals(PlcValueType.WSTRING, AdsBrowser.plcValueTypeForBrowse(table.get("WSTRING(10)")));
    }

    @Test
    void anArrayWhoseTypeIsNotInTheTableHasNoMembers() {
        AdsDataTypeTableEntry array = array("ARR_Gone", "INT", 4, List.of(dim(0, 2)));

        PlcBrowseItem item = browser(20, AdsBrowser.MAX_COST)
            .symbolItem(AdsTableFixtures.symbol("MAIN.gone", "ARR_Gone", 0x4040, 0, 4), array);

        assertTrue(item.getChildren().isEmpty());
    }

    @Test
    void membersOfAnUnknownTypeCostLikeOthers() {
        // Looking at a member takes time even where it is left out.
        List<AdsDataTypeTableEntry> members = new java.util.ArrayList<>();
        for (int i = 0; i < 10000; i++) {
            members.add(field("m" + i, "T_Missing", 0, 2));
        }
        add(struct("ST_Unknown", 2, members));
        AdsBrowser browser = browser(20, 100L * AdsBrowser.COST_PER_MEMBER);

        PlcBrowseItem item = browse(browser, "MAIN.unknown", "ST_Unknown");

        assertTrue(item.getChildren().isEmpty());
        assertTrue(browser.isExhausted());
    }

    @Test
    void symbolsSpendTheBudgetToo() {
        add(scalar("INT", 2));
        add(struct("ST_Pair", 4, List.of(field("a", "INT", 0, 2), field("b", "INT", 2, 2))));
        AdsBrowser browser = browser(20, 10L * AdsBrowser.COST_PER_MEMBER);

        int withMembers = 0;
        for (int i = 0; i < 100; i++) {
            if (!browse(browser, "MAIN.s" + i, "ST_Pair").getChildren().isEmpty()) {
                withMembers++;
            }
        }

        assertTrue(withMembers > 0 && withMembers < 4, "symbols with members: " + withMembers);
        assertTrue(browser.isExhausted());
    }

    @Test
    void theArrayInfoOfATypeIsBuiltOnce() {
        // A type may declare 65535 dimensions: every symbol of it shares one list of them.
        add(scalar("INT", 2));
        add(array("ARR_Ints", "INT", 4, List.of(dim(0, 2))));
        AdsBrowser browser = browser(20, AdsBrowser.MAX_COST);

        PlcBrowseItem first = browse(browser, "MAIN.first", "ARR_Ints");
        PlcBrowseItem second = browse(browser, "MAIN.second", "ARR_Ints");

        assertSame(first.getArrayInformation(), second.getArrayInformation());
    }
}
