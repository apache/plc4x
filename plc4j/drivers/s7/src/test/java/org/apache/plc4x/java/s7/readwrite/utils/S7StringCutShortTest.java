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
package org.apache.plc4x.java.s7.readwrite.utils;

import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

/**
 * An S7 STRING/WSTRING says how many characters it holds (current length). Data that ends before those
 * characters do holds a shortened string: parsing it is an error, not a shorter value.
 */
class S7StringCutShortTest {

    @Test
    void stringEndingBeforeItsCurrentLengthIsAnError() {
        // max length 10, current length 5, only two characters follow
        ReadBufferByteBased readBuffer = new ReadBufferByteBased(new byte[]{10, 5, 'a', 'b'});
        assertThrows(PlcRuntimeException.class, () -> StaticHelper.parseS7String(readBuffer, 10, "UTF8"));
    }

    @Test
    void wstringEndingBeforeItsCurrentLengthIsAnError() {
        ReadBufferByteBased readBuffer = new ReadBufferByteBased(new byte[]{0, 10, 0, 5, 0, 'a', 0, 'b'});
        assertThrows(PlcRuntimeException.class, () -> StaticHelper.parseS7String(readBuffer, 10, "UTF16BE"));
    }

    @Test
    void stringWithoutItsPaddingIsRead() {
        // max length 10, current length 2, the padding after the characters is missing
        ReadBufferByteBased readBuffer = new ReadBufferByteBased(new byte[]{10, 2, 'a', 'b'});
        assertEquals("ab", StaticHelper.parseS7String(readBuffer, 10, "UTF8"));
    }

    @Test
    void stringLongerThanTheRequestedLengthIsReadUpToThatLength() {
        // max length 254, current length 50, the request asked for 3 characters
        ReadBufferByteBased readBuffer = new ReadBufferByteBased(new byte[]{(byte) 254, 50, 'a', 'b', 'c'});
        assertTrue(StaticHelper.parseS7String(readBuffer, 3, "UTF8").startsWith("abc"));
    }
}
