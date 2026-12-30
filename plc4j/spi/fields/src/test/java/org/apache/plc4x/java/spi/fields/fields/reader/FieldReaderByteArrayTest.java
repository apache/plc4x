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
package org.apache.plc4x.java.spi.fields.fields.reader;

import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.fields.data.TestBuffers.DummyReadBuffer;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The size of an mspec {@code [array byte ...]} field is a number of bytes, for {@code count} and
 * {@code length} alike, and a size from the wire that cannot be read ends in a {@link BufferException}.
 */
class FieldReaderByteArrayTest {

    private static class RecordingReadBuffer extends DummyReadBuffer {
        int requestedBits = -1;

        @Override
        public byte[] readBits(int numBits, WithOption... options) {
            requestedBits = numBits;
            return new byte[(numBits + 7) / 8];
        }
    }

    @Test
    void readsTheSizeInBytes() throws Exception {
        RecordingReadBuffer readBuffer = new RecordingReadBuffer();

        byte[] bytes = FieldReaderFactory.readByteArrayField(readBuffer, 3, WithOption.WithName("data"));

        assertEquals(24, readBuffer.requestedBits);
        assertEquals(3, bytes.length);
    }

    @Test
    void readsTheLargestSizeWhoseBitsFitAnInt() throws Exception {
        RecordingReadBuffer readBuffer = new RecordingReadBuffer() {
            @Override
            public byte[] readBits(int numBits, WithOption... options) {
                requestedBits = numBits;
                return new byte[0];
            }
        };

        FieldReaderFactory.readByteArrayField(readBuffer, Integer.MAX_VALUE / 8);

        assertEquals(Integer.MAX_VALUE / 8 * 8, readBuffer.requestedBits);
    }

    @Test
    void rejectsASizeWhoseBitsDoNotFitAnInt() {
        RecordingReadBuffer readBuffer = new RecordingReadBuffer();

        assertThrows(BufferException.class, () -> FieldReaderFactory.readByteArrayField(readBuffer, 1L << 28));
        assertThrows(BufferException.class, () -> FieldReaderFactory.readByteArrayField(readBuffer, 0xFFFFFFFFL));
        assertEquals(-1, readBuffer.requestedBits, "nothing is read");
    }

    @Test
    void rejectsANegativeSize() {
        RecordingReadBuffer readBuffer = new RecordingReadBuffer();

        assertThrows(BufferException.class, () -> FieldReaderFactory.readByteArrayField(readBuffer, -1));
        assertEquals(-1, readBuffer.requestedBits, "nothing is read");
    }

}
