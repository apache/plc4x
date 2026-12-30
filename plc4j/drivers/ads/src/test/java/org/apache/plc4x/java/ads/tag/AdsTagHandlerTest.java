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
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

class AdsTagHandlerTest {

    private final AdsTagHandler handler = new AdsTagHandler();

    @Test
    void parsesDirectStringTag() {
        assertInstanceOf(DirectAdsStringTag.class, handler.parseTag("100/200:STRING(80)"));
    }

    @Test
    void parsesDirectTag() {
        assertInstanceOf(DirectAdsTag.class, handler.parseTag("100/200:DINT"));
    }

    @Test
    void parsesSymbolicTag() {
        assertInstanceOf(SymbolicAdsTag.class, handler.parseTag("Main.value"));
    }

    /** TwinCAT 2 names a global variable with a leading dot; a direct address stays direct. */
    @Test
    void parsesTheLeadingDotOfATwinCat2Global() {
        assertEquals(".ISAYAC", ((SymbolicAdsTag) handler.parseTag(".ISAYAC")).getSymbolicAddress());
        assertInstanceOf(SymbolicAdsTag.class, handler.parseTag(".CURRENTPASSWORDS[1..2]"));
        assertInstanceOf(DirectAdsTag.class, handler.parseTag("0x4040/0x3E:INT"));
        assertThrows(PlcInvalidTagException.class, () -> handler.parseTag("..ISAYAC"));
    }

    @Test
    void rejectsInvalidTag() {
        assertThrows(PlcInvalidTagException.class, () -> handler.parseTag("!!!"));
    }

    @Test
    void parseQueryReturnsNull() {
        assertNull(handler.parseQuery("anything"));
    }
}
