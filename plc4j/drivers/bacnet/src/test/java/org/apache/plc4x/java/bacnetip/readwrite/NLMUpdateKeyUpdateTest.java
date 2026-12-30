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
package org.apache.plc4x.java.bacnetip.readwrite;

import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

/**
 * An Update-Key-Set network message announces in its control flags which parts of key set 1 and key
 * set 2 it carries: one flag for key revision, activation time and expiration time, one for key count
 * and keys. Each part is read when its own flag is set, and key set 2 has as many keys as its own key
 * count says.
 */
class NLMUpdateKeyUpdateTest {

    private static final WithOption[] OPTS = {
        WithByteBasedOption.WithByteOrder("BIG_ENDIAN"),
        WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
        WithOption.WithSignedIntegerEncoding("twos-complement"),
        WithOption.WithFloatEncoding("IEEE754"),
        WithOption.WithStringEncoding("UTF8")
    };

    private static NLMUpdateKeyUpdate parse(int... data) throws Exception {
        byte[] bytes = new byte[data.length];
        for (int i = 0; i < data.length; i++) {
            bytes[i] = (byte) data[i];
        }
        NLM nlm = NLM.staticParse(new ReadBufferByteBased(bytes, OPTS), bytes.length);
        return assertInstanceOf(NLMUpdateKeyUpdate.class, nlm);
    }

    private static List<Integer> keyIds(List<NLMUpdateKeyUpdateKeyEntry> entries) {
        return entries.stream().map(NLMUpdateKeyUpdateKeyEntry::getKeyIdentifier).toList();
    }

    /** Control flags 0x80: set 1 key revision, activation time and expiration time present. */
    @Test
    void set1RevisionActivationAndExpirationTime() throws Exception {
        NLMUpdateKeyUpdate update = parse(0x0E, 0x80, 0x01, 0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x20);

        assertEquals((byte) 0x01, update.getSet1KeyRevision());
        assertEquals(0x10L, update.getSet1ActivationTime());
        assertEquals(0x20L, update.getSet1ExpirationTime());
        assertNull(update.getSet1KeyCount());
        assertNull(update.getSet2KeyRevision());
        assertNull(update.getSet2ActivationTime());
        assertNull(update.getSet2ExpirationTime());
        assertNull(update.getSet2KeyCount());
    }

    /** Control flags 0x18: everything of set 2 present, nothing of set 1. */
    @Test
    void set2Only() throws Exception {
        NLMUpdateKeyUpdate update = parse(0x0E, 0x18, 0x02, 0x00, 0x00, 0x00, 0x30, 0x00, 0x00, 0x00, 0x40,
            0x02, 0x00, 0x02, 0x01, 0xCC, 0x00, 0x03, 0x01, 0xDD);

        assertNull(update.getSet1KeyRevision());
        assertNull(update.getSet1KeyCount());
        assertTrue(update.getSet1Keys().isEmpty());
        assertEquals((byte) 0x02, update.getSet2KeyRevision());
        assertEquals(0x30L, update.getSet2ActivationTime());
        assertEquals(0x40L, update.getSet2ExpirationTime());
        assertEquals(List.of(2, 3), keyIds(update.getSet2Keys()));
    }

    /** Control flags 0xD8: everything of both sets present, set 1 with one key, set 2 with two. */
    @Test
    void bothSetsWithDifferentKeyCounts() throws Exception {
        NLMUpdateKeyUpdate update = parse(0x0E, 0xD8,
            0x01, 0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x20, 0x01, 0x00, 0x01, 0x02, 0xAA, 0xBB,
            0x02, 0x00, 0x00, 0x00, 0x30, 0x00, 0x00, 0x00, 0x40, 0x02, 0x00, 0x02, 0x01, 0xCC, 0x00, 0x03, 0x01, 0xDD);

        assertEquals(List.of(1), keyIds(update.getSet1Keys()));
        assertEquals(List.of(2, 3), keyIds(update.getSet2Keys()));
    }

}
