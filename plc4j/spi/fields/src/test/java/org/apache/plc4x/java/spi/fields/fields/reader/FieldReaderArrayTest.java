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

import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.fields.data.TestBuffers;
import org.apache.plc4x.java.spi.fields.fields.TestFieldIoStubs.SimpleDataReader;
import org.apache.plc4x.java.spi.fields.data.reader.DataReader;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.IntUnaryOperator;

import static org.junit.jupiter.api.Assertions.*;

class FieldReaderArrayTest {

    @Test
    void readArrayByCountReadsThatManyItems() throws Exception {
        AtomicInteger i = new AtomicInteger();
        SimpleDataReader<Integer> dr = new SimpleDataReader<>(i::getAndIncrement);
        FieldReaderArray<Integer> reader = new FieldReaderArray<>();
        List<Integer> list = reader.readArrayFieldCount(dr, 3);
        assertEquals(List.of(0,1,2), list);
        assertEquals(3, dr.getReadCount());
    }

    @Test
    void readArrayByCountNegativeReturnsNull() throws Exception {
        SimpleDataReader<Integer> dr = new SimpleDataReader<>(() -> 1);
        FieldReaderArray<Integer> reader = new FieldReaderArray<>();
        assertNull(reader.readArrayFieldCount(dr, -1));
    }

    @Test
    void readArrayCountExceedsMaxThrows() {
        SimpleDataReader<Integer> dr = new SimpleDataReader<>(() -> 1);
        FieldReaderArray<Integer> reader = new FieldReaderArray<>();
        assertThrows(BufferException.class, () -> reader.readArrayFieldCount(dr, (long)Integer.MAX_VALUE + 1));
    }

    @Test
    void readArrayByLengthConsumesUntilLength() throws Exception {
        AtomicInteger i = new AtomicInteger();
        // Custom DataReader that advances position by 8 bits per read
        DataReader<Integer> dr = new DataReader<>() {
            final TestBuffers.DummyReadBuffer rb = new TestBuffers.DummyReadBuffer();
            @Override public Integer read(WithOption... options) { rb.setPositionInBits(rb.getPositionInBits() + 8); return i.getAndIncrement(); }
            @Override public ReadBuffer getReadBuffer() { return rb; }
            @Override public int getPositionInBits() { return rb.getPositionInBits(); }
            @Override public void setPositionInBits(int positionInBits) { rb.setPositionInBits(positionInBits); }
            @Override public void pushContext(WithOption... options) {}
            @Override public void popContext(WithOption... options) {}
        };
        FieldReaderArray<Integer> reader = new FieldReaderArray<>();
        // length in bytes = 3, with 1 byte per element -> 3 elements
        List<Integer> list = reader.readArrayFieldLength(dr, 3);
        assertEquals(List.of(0,1,2), list);
    }

    @Test
    void readArrayByTerminationStopsOnCondition() throws Exception {
        AtomicInteger i = new AtomicInteger();
        SimpleDataReader<Integer> dr = new SimpleDataReader<>(i::getAndIncrement);
        FieldReaderArray<Integer> reader = new FieldReaderArray<>();
        List<Integer> list = reader.readArrayFieldTerminated(dr, () -> i.get() >= 3);
        assertEquals(List.of(0,1,2), list);
    }

    /**
     * Bounds how often an element is read: an array read that would loop forever ends with
     * {@link #ELEMENT_CAP_REACHED} instead of hanging the test or filling the memory.
     */
    private static final int ELEMENT_CAP = 1000;
    private static final String ELEMENT_CAP_REACHED = "test element cap reached";

    /** An element reader that moves the position as {@code move} says, from the position before the element. */
    private static DataReader<Integer> movingReader(IntUnaryOperator move) {
        AtomicInteger reads = new AtomicInteger();
        return new DataReader<>() {
            final TestBuffers.DummyReadBuffer rb = new TestBuffers.DummyReadBuffer();
            @Override public Integer read(WithOption... options) throws BufferException {
                if (reads.incrementAndGet() > ELEMENT_CAP) {
                    throw new BufferException(ELEMENT_CAP_REACHED);
                }
                rb.setPositionInBits(move.applyAsInt(rb.getPositionInBits()));
                return reads.get();
            }
            @Override public ReadBuffer getReadBuffer() { return rb; }
            @Override public int getPositionInBits() { return rb.getPositionInBits(); }
            @Override public void setPositionInBits(int positionInBits) { rb.setPositionInBits(positionInBits); }
            @Override public void pushContext(WithOption... options) {}
            @Override public void popContext(WithOption... options) {}
        };
    }

    /** Like a type whose fields are all optional and absent: reads nothing. */
    private static final IntUnaryOperator CONSUMES_NOTHING = pos -> pos;
    /** Reads a byte, and once past the first byte moves back to the start. */
    private static final IntUnaryOperator REWINDS = pos -> pos + 8 >= 16 ? 0 : pos + 8;

    private static void assertNoProgress(org.junit.jupiter.api.function.Executable read) {
        BufferException e = assertThrows(BufferException.class, read);
        assertNotEquals(ELEMENT_CAP_REACHED, e.getMessage(), "the array read looped until the test cap stopped it");
        assertTrue(e.getMessage().contains("items"), e.getMessage());
        assertTrue(e.getMessage().contains("did not advance"), e.getMessage());
    }

    @Test
    void readArrayByTerminationFailsOnElementWithoutProgress() {
        assertNoProgress(() -> new FieldReaderArray<Integer>().readArrayFieldTerminated(
            movingReader(CONSUMES_NOTHING), () -> false, WithOption.WithName("items")));
    }

    @Test
    void readArrayByTerminationFailsOnElementMovingBackwards() {
        assertNoProgress(() -> new FieldReaderArray<Integer>().readArrayFieldTerminated(
            movingReader(REWINDS), () -> false, WithOption.WithName("items")));
    }

    @Test
    void readArrayByLengthFailsOnElementWithoutProgress() {
        assertNoProgress(() -> new FieldReaderArray<Integer>().readArrayFieldLength(
            movingReader(CONSUMES_NOTHING), 2, WithOption.WithName("items")));
    }

    @Test
    void readArrayByLengthFailsOnElementMovingBackwards() {
        assertNoProgress(() -> new FieldReaderArray<Integer>().readArrayFieldLength(
            movingReader(REWINDS), 4, WithOption.WithName("items")));
    }

    @Test
    void readArrayByLengthReadsElementsSmallerThanAByte() throws Exception {
        List<Integer> list = new FieldReaderArray<Integer>().readArrayFieldLength(movingReader(pos -> pos + 4), 2);
        assertEquals(4, list.size());
    }

    @Test
    void readArrayByCountFailsOnElementMovingBackwards() {
        assertNoProgress(() -> new FieldReaderArray<Integer>().readArrayFieldCount(
            movingReader(REWINDS), 1_000_000, WithOption.WithName("items")));
    }

    @Test
    void readArrayByCountAcceptsEmptyElements() throws Exception {
        // The count, not the data, ends a counted array, so an element may be empty.
        List<Integer> list = new FieldReaderArray<Integer>().readArrayFieldCount(movingReader(CONSUMES_NOTHING), 3);
        assertEquals(3, list.size());
    }

    @Test
    void readManualArrayFailsOnElementMovingBackwards() {
        DataReader<Integer> reader = movingReader(REWINDS);
        assertNoProgress(() -> new FieldReaderManualArray<Integer>().readManualArrayField(
            reader.getReadBuffer(), items -> false, () -> reader.read(), WithOption.WithName("items")));
    }

    @Test
    void readManualByteArrayFailsOnElementMovingBackwards() {
        DataReader<Integer> reader = movingReader(REWINDS);
        assertNoProgress(() -> new FieldReaderManualArray<Byte>().readManualByteArrayField(
            reader.getReadBuffer(), items -> false, () -> reader.read().byteValue(), WithOption.WithName("items")));
    }

    @Test
    void readManualArrayFailsOnElementWithoutProgress() {
        // A parse supplier that swallows a read error and reports a value reads nothing; data is
        // left, so only the progress check ends the array.
        DataReader<Integer> reader = movingReader(CONSUMES_NOTHING);
        assertNoProgress(() -> new FieldReaderManualArray<Integer>().readManualArrayField(
            reader.getReadBuffer(), items -> false, () -> reader.read(), WithOption.WithName("items")));
    }
}
