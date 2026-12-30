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
import org.junit.jupiter.api.Test;

import java.util.HexFormat;

import static org.junit.jupiter.api.Assertions.*;

/**
 * An array that ends on a closing tag is read element by element until the tag turns up. An element
 * that reads nothing, or moves the read position back, must end the parse with an error instead of
 * reading the same data forever.
 */
public class BACnetArrayProgressTest {

    /** Bounds the work of a parse: one that would loop forever ends with this instead of hanging the test. */
    private static final int POSITION_QUERY_CAP = 1_000_000;
    private static final String CAP_REACHED = "test position query cap reached";

    /** A byte based read buffer that gives up after POSITION_QUERY_CAP position queries. */
    private static final class CappedReadBuffer extends ReadBufferByteBased {
        private int queries;

        CappedReadBuffer(byte[] data) {
            super(data,
                WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
                WithOption.WithSignedIntegerEncoding("twos-complement"),
                WithOption.WithFloatEncoding("IEEE754"),
                WithOption.WithStringEncoding("UTF8"));
        }

        @Override
        public int getPositionInBits() {
            if (++queries > POSITION_QUERY_CAP) {
                throw new IllegalStateException(CAP_REACHED);
            }
            return super.getPositionInBits();
        }
    }

    /**
     * A BACnet/IP datagram with a ReadProperty ComplexACK of device 1 carrying the given property
     * identifier (encoded context tag 1) and value bytes inside the opening and closing tag 3.
     */
    private static byte[] readPropertyAck(String propertyIdentifier, String value) {
        byte[] body = HexFormat.of().parseHex("0100" + "30010c" + "0c02000001" + propertyIdentifier + "3e" + value + "3f");
        byte[] frame = new byte[body.length + 4];
        frame[0] = (byte) 0x81;
        frame[1] = 0x0a;
        frame[2] = (byte) (frame.length >> 8);
        frame[3] = (byte) frame.length;
        System.arraycopy(body, 0, frame, 4, body.length);
        return frame;
    }

    private static String messages(Throwable t) {
        StringBuilder messages = new StringBuilder();
        for (Throwable cause = t; cause != null; cause = cause.getCause()) {
            messages.append(cause.getMessage()).append('\n');
        }
        return messages.toString();
    }

    @Test
    public void aWellFormedPropertyListIsRead() throws Exception {
        BVLC bvlc = BVLC.staticParse(new CappedReadBuffer(readPropertyAck("1a0173", "9100" + "914d")));
        assertNotNull(bvlc);
    }

    @Test
    public void aVirtualMacAddressTableEntryWithoutItsFieldsEndsTheParse() {
        // A table entry has only optional fields: a context tag 2 in its place is neither of them, so
        // the entry reads nothing.
        Exception e = assertThrows(Exception.class,
            () -> BVLC.staticParse(new CappedReadBuffer(readPropertyAck("1a01ad", "2900"))));
        String messages = messages(e);
        assertFalse(messages.contains(CAP_REACHED), "the parse looped until the test cap stopped it");
        assertTrue(messages.contains("did not advance"), messages);
    }

    @Test
    public void aPropertyIdentifierWithAnOversizedLengthEndsTheParse() {
        // 14 two-byte property identifiers, then one that declares 34 bytes but carries the vendor
        // proprietary value 9999 in two bytes.
        Exception e = assertThrows(Exception.class,
            () -> BVLC.staticParse(new CappedReadBuffer(readPropertyAck("1a0173", "9100".repeat(14) + "9522270f"))));
        assertFalse(messages(e).contains(CAP_REACHED), "the parse looped until the test cap stopped it");
    }
}
