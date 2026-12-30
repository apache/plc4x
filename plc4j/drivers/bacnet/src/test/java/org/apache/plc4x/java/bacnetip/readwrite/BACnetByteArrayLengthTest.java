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
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

/**
 * An mspec {@code [array byte <name> length '<n>']} field holds {@code n} bytes, as in every other
 * language. The enumerated and octet string payloads are such fields, with the tag's length as {@code n}.
 */
class BACnetByteArrayLengthTest {

    private static final WithOption[] OPTS = {
        WithByteBasedOption.WithByteOrder("BIG_ENDIAN"),
        WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
        WithOption.WithSignedIntegerEncoding("twos-complement"),
        WithOption.WithFloatEncoding("IEEE754"),
        WithOption.WithStringEncoding("UTF8")
    };

    private static ReadBufferByteBased buffer(int... data) {
        byte[] bytes = new byte[data.length];
        for (int i = 0; i < data.length; i++) {
            bytes[i] = (byte) data[i];
        }
        return new ReadBufferByteBased(bytes, OPTS);
    }

    /**
     * {@code 0x91} is application tag 9 (enumerated) with a length of 1, followed by the value 5.
     */
    @Test
    void enumeratedApplicationTagReadsItsLengthInBytes() throws Exception {
        ReadBufferByteBased readBuffer = buffer(0x91, 0x05, 0xAA);

        BACnetApplicationTag tag = BACnetApplicationTag.staticParse(readBuffer);

        BACnetApplicationTagEnumerated enumerated = assertInstanceOf(BACnetApplicationTagEnumerated.class, tag);
        assertArrayEquals(new byte[]{0x05}, enumerated.getPayload().getData());
        assertEquals(5, enumerated.getActualValue());
        assertEquals(16, readBuffer.getPositionInBits(), "the tag ends after its one data byte");
    }

    /**
     * The data octets of an enumerated value are an unsigned number.
     */
    @Test
    void enumeratedValueWithTheHighBitSetIsUnsigned() throws Exception {
        BACnetApplicationTag tag = BACnetApplicationTag.staticParse(buffer(0x91, 0xC8));

        assertEquals(200, assertInstanceOf(BACnetApplicationTagEnumerated.class, tag).getActualValue());
    }

    /**
     * {@code 0x62} is application tag 6 (octet string) with a length of 2.
     */
    @Test
    void octetStringApplicationTagReadsItsLengthInBytes() throws Exception {
        ReadBufferByteBased readBuffer = buffer(0x62, 0xAB, 0xCD, 0xEF);

        BACnetApplicationTag tag = BACnetApplicationTag.staticParse(readBuffer);

        BACnetApplicationTagOctetString octetString = assertInstanceOf(BACnetApplicationTagOctetString.class, tag);
        assertArrayEquals(new byte[]{(byte) 0xAB, (byte) 0xCD}, octetString.getPayload().getOctets());
        assertEquals(24, readBuffer.getPositionInBits(), "the tag ends after its two data bytes");
    }

    @Test
    void payloadLongerThanTheInputIsRejected() {
        // An enumerated payload of 4 bytes with only 2 left.
        assertThrows(BufferException.class,
            () -> BACnetTagPayloadEnumerated.staticParse(buffer(0x01, 0x02), 4));
    }

}
