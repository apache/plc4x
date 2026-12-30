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

import org.junit.jupiter.api.Test;

import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

class CaseInsensitiveNameTableTest {

    @Test
    void findsANameWhateverItsCase() {
        CaseInsensitiveNameTable<Integer> table = CaseInsensitiveNameTable.of(Map.of("MAIN.FBTEST", 1));
        assertEquals(1, table.get("MAIN.FBTEST"));
        assertEquals(1, table.get("main.fbTest"));
        assertTrue(table.containsKey("Main.FbTest"));
        assertNull(table.get("MAIN.FBTEST2"));
        assertFalse(table.containsKey("MAIN.OTHER"));
        assertNull(table.get(42));
    }

    @Test
    void anExactMatchWins() {
        Map<String, Integer> entries = new LinkedHashMap<>();
        entries.put("MAIN.fbtest", 1);
        entries.put("MAIN.FBTEST", 2);
        CaseInsensitiveNameTable<Integer> table = CaseInsensitiveNameTable.of(entries);
        assertEquals(1, table.get("MAIN.fbtest"));
        assertEquals(2, table.get("MAIN.FBTEST"));
        // Any other spelling gets the name sorting first, whatever the order of the input.
        assertEquals(2, table.get("main.FbTest"));
        Map<String, Integer> reversed = new LinkedHashMap<>();
        reversed.put("MAIN.FBTEST", 2);
        reversed.put("MAIN.fbtest", 1);
        assertEquals(2, CaseInsensitiveNameTable.of(reversed).get("main.FbTest"));
    }

    @Test
    void keepsTheDevicesSpellingAndIsReadOnly() {
        CaseInsensitiveNameTable<Integer> table = CaseInsensitiveNameTable.of(Map.of("ST_TestDataType", 1));
        assertEquals(Set.of("ST_TestDataType"), table.keySet());
        assertEquals(1, table.size());
        assertThrows(UnsupportedOperationException.class, () -> table.put("OTHER", 2));
    }

    @Test
    void foldsIndependentOfTheDefaultLocale() {
        Locale previous = Locale.getDefault();
        Locale.setDefault(Locale.forLanguageTag("tr-TR"));
        try {
            CaseInsensitiveNameTable<Integer> table = CaseInsensitiveNameTable.of(Map.of("MAIN.ISAYAC", 1));
            assertEquals(1, table.get("main.isayac"));
        } finally {
            Locale.setDefault(previous);
        }
    }
}
