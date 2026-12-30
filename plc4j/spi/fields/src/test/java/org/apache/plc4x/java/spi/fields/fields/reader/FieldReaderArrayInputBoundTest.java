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

package org.apache.plc4x.java.spi.fields.fields.reader;

import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferUnderflowException;
import org.apache.plc4x.java.spi.fields.data.TestBuffers;
import org.apache.plc4x.java.spi.fields.data.reader.DataReader;
import org.apache.plc4x.java.spi.fields.data.reader.DataReaderComplexDefault;
import org.apache.plc4x.java.spi.fields.data.reader.DataReaderEnumDefault;
import org.apache.plc4x.java.spi.fields.data.reader.DataReaderFactory;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

/**
 * A count or a length read from the wire that cannot fit in what is left of the input fails before
 * the first element is read, with the underflow its element reads would have ended in.
 */
class FieldReaderArrayInputBoundTest {

    /**
     * A read buffer over {@code sizeInBits} bits of input whose unsigned reads take their width from
     * it and fail with an underflow at its end, like a byte based buffer.
     */
    private static class SizedReadBuffer extends TestBuffers.DummyReadBuffer {
        private final int sizeInBits;
        private final boolean knownLength;
        int reads;

        SizedReadBuffer(int sizeInBits, boolean knownLength) {
            this.sizeInBits = sizeInBits;
            this.knownLength = knownLength;
        }

        /** The dummy's reads declare no exception; this one fails the way a byte based buffer does. */
        private void take(int numBits) {
            reads++;
            if (numBits > getRemainingBits()) {
                SizedReadBuffer.<RuntimeException>sneakyThrow(new BufferUnderflowException("Not enough bits left to read"));
            }
            setPositionInBits(getPositionInBits() + numBits);
        }

        @SuppressWarnings("unchecked")
        private static <E extends Throwable> void sneakyThrow(Throwable e) throws E {
            throw (E) e;
        }

        @Override
        public boolean readBit(WithOption... options) {
            take(1);
            return false;
        }

        @Override
        public short readUnsignedShort(int numBits, WithOption... options) {
            take(numBits);
            return 0;
        }

        @Override
        public int getRemainingBits() {
            return sizeInBits - getPositionInBits();
        }

        @Override
        public boolean hasKnownLength() {
            return knownLength;
        }
    }

    @Test
    void aCountOfSimpleElementsBeyondTheInputFailsBeforeReading() {
        SizedReadBuffer readBuffer = new SizedReadBuffer(16, true);
        assertThrows(BufferUnderflowException.class, () -> new FieldReaderArray<Short>().readArrayFieldCount(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), 17, WithOption.WithName("items")));
        assertEquals(0, readBuffer.reads, "elements were read although the count could not fit");
    }

    @Test
    void theLargestCountFailsBeforeReading() {
        SizedReadBuffer readBuffer = new SizedReadBuffer(64, true);
        assertThrows(BufferUnderflowException.class, () -> new FieldReaderArray<Short>().readArrayFieldCount(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), Integer.MAX_VALUE, WithOption.WithName("items")));
        assertEquals(0, readBuffer.reads);
    }

    @Test
    void aCountOfOneBitElementsThatFitsIsRead() throws Exception {
        // The bound is a bit per element, whatever the declared width: eight booleans fit in a byte.
        SizedReadBuffer readBuffer = new SizedReadBuffer(8, true);
        List<Boolean> items = new FieldReaderArray<Boolean>().readArrayFieldCount(
            DataReaderFactory.readBoolean(readBuffer), 8, WithOption.WithName("items"));
        assertEquals(8, items.size());
    }

    @Test
    void aCountOfEnumElementsBeyondTheInputFailsBeforeReading() {
        SizedReadBuffer readBuffer = new SizedReadBuffer(8, true);
        DataReader<String> enumReader = new DataReaderEnumDefault<>(
            value -> "VALUE", DataReaderFactory.readUnsignedShort(readBuffer, 8));
        assertThrows(BufferUnderflowException.class, () -> new FieldReaderArray<String>().readArrayFieldCount(
            enumReader, 9, WithOption.WithName("items")));
        assertEquals(0, readBuffer.reads);
    }

    @Test
    void aCountOfComplexElementsIsNotBoundedByTheInput() throws Exception {
        // A complex element may read nothing (all its fields optional and absent), so the count alone
        // ends the array.
        SizedReadBuffer readBuffer = new SizedReadBuffer(0, true);
        List<Object> items = new FieldReaderArray<>().readArrayFieldCount(
            new DataReaderComplexDefault<>(() -> "empty", readBuffer), 3, WithOption.WithName("items"));
        assertEquals(3, items.size());
    }

    @Test
    void aBufferWithoutAKnownLengthIsNotBounded() throws Exception {
        // An XML read buffer replays a model: its remaining bits say nothing about the elements.
        SizedReadBuffer readBuffer = new SizedReadBuffer(0, false) {
            @Override
            public short readUnsignedShort(int numBits, WithOption... options) {
                reads++;
                return 0;
            }
        };
        List<Short> items = new FieldReaderArray<Short>().readArrayFieldCount(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), 2, WithOption.WithName("items"));
        assertEquals(2, items.size());
    }

    @Test
    void aLengthBeyondTheInputFailsBeforeReading() {
        SizedReadBuffer readBuffer = new SizedReadBuffer(16, true);
        assertThrows(BufferUnderflowException.class, () -> new FieldReaderArray<Short>().readArrayFieldLength(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), 3, WithOption.WithName("items")));
        assertEquals(0, readBuffer.reads);
    }

    @Test
    void aLengthThatFitsIsRead() throws Exception {
        SizedReadBuffer readBuffer = new SizedReadBuffer(16, true);
        List<Short> items = new FieldReaderArray<Short>().readArrayFieldLength(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), 2, WithOption.WithName("items"));
        assertEquals(2, items.size());
    }

    @Test
    void aLengthBeyondTheIntRangeIsNotNarrowed() {
        // 2^32 + 1 bytes narrowed to an int would be a length of one byte, which the input has.
        SizedReadBuffer readBuffer = new SizedReadBuffer(16, true);
        assertThrows(BufferUnderflowException.class, () -> FieldReaderFactory.readLengthArrayField(
            DataReaderFactory.readUnsignedShort(readBuffer, 8), (1L << 32) + 1, WithOption.WithName("items")));
        assertEquals(0, readBuffer.reads);
    }

    @Test
    void theUnderflowReadsAsAnAbsentOptionalField() throws Exception {
        // As before the bound, an array that runs past the end of an optional field's data leaves the
        // field absent rather than failing the message.
        SizedReadBuffer readBuffer = new SizedReadBuffer(16, true);
        DataReader<List<Short>> arrayReader = new DataReaderComplexDefault<>(
            () -> new FieldReaderArray<Short>().readArrayFieldCount(
                DataReaderFactory.readUnsignedShort(readBuffer, 8), 1000, WithOption.WithName("items")),
            readBuffer);
        assertNull(FieldReaderFactory.readOptionalField(arrayReader, true, WithOption.WithName("optional")));
        assertEquals(0, readBuffer.getPositionInBits());
    }

    @Test
    void readBufferDefaultsToAnUnknownLength() {
        ReadBuffer readBuffer = new TestBuffers.DummyReadBuffer();
        assertFalse(readBuffer.hasKnownLength());
    }
}
