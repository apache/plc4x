/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.ads.tag;

import org.apache.plc4x.java.api.exceptions.PlcInvalidTagException;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.junit.jupiter.api.Test;

import java.util.Collections;

import static org.junit.jupiter.api.Assertions.*;

class SymbolicAdsTagTest {

    @Test
    void ofParsesValidAddress() {
        SymbolicAdsTag tag = SymbolicAdsTag.of("Main.value");
        assertEquals("Main.value", tag.getSymbolicAddress());
        assertEquals("Main.value", tag.getAddressString());
        assertNull(tag.getPlcValueType());
        assertTrue(tag.getArrayInfo().isEmpty());
    }

    @Test
    void ofRejectsInvalidAddress() {
        assertThrows(PlcInvalidTagException.class, () -> SymbolicAdsTag.of("!!!"));
    }

    @Test
    void matchesValidAndInvalid() {
        assertTrue(SymbolicAdsTag.matches("Main.value"));
        assertFalse(SymbolicAdsTag.matches("!!!"));
    }

    /**
     * TwinCAT 2 names a global variable with a leading dot and no list name; such an address was
     * refused as invalid before a request was sent.
     */
    @Test
    void acceptsTheLeadingDotOfATwinCat2Global() {
        for (String address : new String[]{".ISAYAC", ".bBool7001", "._underscore", ".CURRENTPASSWORDS[1]",
            ".CURRENTPASSWORDS[1..2]", ".CURRENTPASSWORDS[0;0]", ".GLOBALSTRUCT.MEMBER", ".FB.ARR[2].VALUE[3]"}) {
            assertTrue(SymbolicAdsTag.matches(address), address);
            assertEquals(address, SymbolicAdsTag.of(address).getSymbolicAddress());
        }
        assertEquals(2, SymbolicAdsTag.of(".CURRENTPASSWORDS[1..2]").getArrayInfo().get(0).getSize());
        assertTrue(SymbolicAdsTag.of(".CURRENTPASSWORDS[1]").getArrayInfo().isEmpty());
    }

    /** One leading dot, followed by an identifier: nothing else that starts with a dot is an address. */
    @Test
    void refusesWhatIsNoAddressAroundALeadingDot() {
        for (String address : new String[]{".", "..ISAYAC", ". ISAYAC", ".1ISAYAC", ".[1]", ".ISAYAC.",
            ".A..B", " .ISAYAC", "MAIN..X", "MAIN.", "1MAIN.X", ".A[1..2].B", ".0x4040/0x3E:INT", "./ISAYAC"}) {
            assertFalse(SymbolicAdsTag.matches(address), address);
            assertThrows(PlcInvalidTagException.class, () -> SymbolicAdsTag.of(address), address);
        }
    }

    @Test
    void constructorRequiresAddress() {
        assertThrows(NullPointerException.class,
            () -> new SymbolicAdsTag(null, null, Collections.emptyList()));
    }

    @Test
    void equalsAndHashCode() {
        SymbolicAdsTag a = SymbolicAdsTag.of("Main.value");
        SymbolicAdsTag b = SymbolicAdsTag.of("Main.value");
        SymbolicAdsTag c = SymbolicAdsTag.of("Main.other");
        assertEquals(a, a);
        assertEquals(a, b);
        assertNotEquals(a, c);
        assertNotEquals(a, "not a tag");
        assertEquals(a.hashCode(), b.hashCode());
    }

    @Test
    void toStringContainsAddress() {
        assertTrue(SymbolicAdsTag.of("Main.value").toString().contains("Main.value"));
    }

    @Test
    void serialize() throws Exception {
        SymbolicAdsTag tag = SymbolicAdsTag.of("Main.value");
        WriteBufferByteBased buffer = new WriteBufferByteBased(new byte[64]);
        tag.serialize(buffer);
        assertNotNull(buffer.getBytes());
    }
}
