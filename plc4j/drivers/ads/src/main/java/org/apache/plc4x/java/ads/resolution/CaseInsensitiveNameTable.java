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

import java.util.AbstractMap;
import java.util.Collections;
import java.util.HashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/**
 * A table of names a device uploaded - its symbols or its data types - that is looked up the way
 * IEC 61131-3 compares identifiers: without regard to case. TwinCAT 3 keeps a name as the program
 * declares it, TwinCAT 2 upper cases it, so an address can only be written to match both if the
 * case does not matter.
 * <p>
 * A name the table holds exactly as asked for always wins; only when there is none is the name
 * compared with its case folded (independent of the default locale). So every name that matched
 * before still finds the same entry. The keys and entries keep the device's spelling. The table
 * is read only: the driver replaces it as a whole when the device's program changes.
 */
public final class CaseInsensitiveNameTable<V> extends AbstractMap<String, V> {

    private final Map<String, V> exact;
    private final Map<String, V> folded;

    private CaseInsensitiveNameTable(Map<String, V> exact) {
        this.exact = Collections.unmodifiableMap(new HashMap<>(exact));
        // Of two names that fold alike - which IEC 61131-3 does not allow in one scope - the one
        // sorting first is kept, so the choice does not depend on the order of the map (plc4go's
        // foldedIndex keeps the same one).
        Map<String, String> keptName = new HashMap<>(exact.size() * 2);
        Map<String, V> byFoldedName = new HashMap<>(exact.size() * 2);
        for (Map.Entry<String, V> entry : exact.entrySet()) {
            String key = fold(entry.getKey());
            String kept = keptName.get(key);
            if (kept == null || entry.getKey().compareTo(kept) < 0) {
                keptName.put(key, entry.getKey());
                byFoldedName.put(key, entry.getValue());
            }
        }
        this.folded = byFoldedName;
    }

    /**
     * A table holding the given entries, keyed by the names as the device reported them.
     */
    public static <V> CaseInsensitiveNameTable<V> of(Map<String, V> entries) {
        return new CaseInsensitiveNameTable<>(entries);
    }

    /**
     * Folds the case of a name for comparison; independent of the default locale, which would
     * otherwise turn "MAIN" into "maın" in a Turkish one.
     */
    static String fold(String name) {
        return name.toLowerCase(Locale.ROOT);
    }

    @Override
    public V get(Object key) {
        if (!(key instanceof String name)) {
            return null;
        }
        V value = exact.get(name);
        return value != null ? value : folded.get(fold(name));
    }

    @Override
    public boolean containsKey(Object key) {
        return get(key) != null;
    }

    @Override
    public Set<Entry<String, V>> entrySet() {
        return exact.entrySet();
    }

    @Override
    public int size() {
        return exact.size();
    }
}
