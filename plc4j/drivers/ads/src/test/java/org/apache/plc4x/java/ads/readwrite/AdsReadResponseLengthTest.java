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
package org.apache.plc4x.java.ads.readwrite;

import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The data of a read response is a byte array whose length is a 32 bit unsigned field. A length that
 * cannot be addressed in bits as a Java int ends in a parse error, like any other length beyond the input.
 */
class AdsReadResponseLengthTest {

    private static ReadBufferByteBased read(byte[] bytes) {
        return new ReadBufferByteBased(bytes, WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"),
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"));
    }

    @Test
    void lengthOfTwoToTheTwentyEighthIsRejected() {
        // result 0, length 0x10000000 (2^28 bytes is 2^31 bits), no data
        byte[] bytes = {0, 0, 0, 0, 0x00, 0x00, 0x00, 0x10};
        assertThrows(BufferException.class,
            () -> AdsReadResponse.staticParseAmsPacketBuilder(read(bytes)));
    }

    @Test
    void largestLengthIsRejected() {
        byte[] bytes = {0, 0, 0, 0, (byte) 0xFF, (byte) 0xFF, (byte) 0xFF, (byte) 0xFF};
        assertThrows(BufferException.class,
            () -> AdsReadResponse.staticParseAmsPacketBuilder(read(bytes)));
    }

    @Test
    void lengthWithinTheInputIsRead() throws Exception {
        byte[] bytes = {0, 0, 0, 0, 0x02, 0x00, 0x00, 0x00, 0x0A, 0x0B, 0x0C};
        ReadBufferByteBased readBuffer = read(bytes);
        AdsReadResponse.staticParseAmsPacketBuilder(readBuffer);
        assertEquals(10 * 8, readBuffer.getPositionInBits());
    }

}
