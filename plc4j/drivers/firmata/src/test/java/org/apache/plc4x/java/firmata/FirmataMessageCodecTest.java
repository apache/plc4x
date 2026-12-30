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
package org.apache.plc4x.java.firmata;

import org.apache.plc4x.java.firmata.readwrite.FirmataCommandSysex;
import org.apache.plc4x.java.firmata.readwrite.FirmataMessage;
import org.apache.plc4x.java.firmata.readwrite.FirmataMessageCommand;
import org.apache.plc4x.java.firmata.readwrite.FirmataMessageDigitalIO;
import org.apache.plc4x.java.firmata.readwrite.SysexCommandPinStateResponse;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.transports.api.config.TransportConfiguration;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayOutputStream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * A sysex message is framed by its terminator, which the board may never send. The messages
 * behind an unterminated one must still be delivered.
 */
class FirmataMessageCodecTest {

    /** Bytes are queued with deliver and read through the TransportInstance contract. */
    private static final class ScriptedTransport implements TransportInstance<TransportConfiguration> {
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private final int capacity;
        private int readPosition;

        ScriptedTransport(int capacity) {
            this.capacity = capacity;
        }

        void deliver(byte[] bytes) {
            buffer.writeBytes(bytes);
        }

        @Override
        public TransportConfiguration getConfiguration() {
            return null;
        }

        @Override
        public boolean isOpen() {
            return true;
        }

        @Override
        public int getNumBytesAvailable() {
            return buffer.size() - readPosition;
        }

        @Override
        public int getReceiveCapacity() {
            return capacity;
        }

        @Override
        public byte[] peekReadableBytes(int numBytes) throws TransportException {
            if (numBytes > getNumBytesAvailable()) {
                throw new TransportException("peek beyond available: " + numBytes);
            }
            return Arrays.copyOfRange(buffer.toByteArray(), readPosition, readPosition + numBytes);
        }

        @Override
        public byte[] read(int numBytes) throws TransportException {
            byte[] result = peekReadableBytes(numBytes);
            readPosition += numBytes;
            return result;
        }

        @Override
        public void write(byte[] bytes) {
            // not used
        }

        @Override
        public void close() {
            // not used
        }
    }

    private static byte[] bytes(int... values) {
        byte[] result = new byte[values.length];
        for (int i = 0; i < values.length; i++) {
            result[i] = (byte) values[i];
        }
        return result;
    }

    /** Digital IO for pin block 0: pins 0 and 1 high. */
    private static final byte[] DIGITAL_IO = bytes(0x90, 0x03, 0x00);

    @Test
    void aTerminatedSysexIsDelivered() throws Exception {
        ScriptedTransport transport = new ScriptedTransport(Integer.MAX_VALUE);
        List<FirmataMessage> received = new ArrayList<>();
        FirmataMessageCodec codec = new FirmataMessageCodec(transport, received::add);

        // Pin state response: pin 2, mode 1, state 0.
        byte[] sysex = bytes(0xF0, 0x6E, 0x02, 0x01, 0x00, 0xF7);
        transport.deliver(Arrays.copyOfRange(sysex, 0, 4));
        codec.processIncomingData();
        assertEquals(0, received.size(), "a sysex still arriving is waited for");
        assertEquals(4, transport.getNumBytesAvailable());

        transport.deliver(Arrays.copyOfRange(sysex, 4, sysex.length));
        codec.processIncomingData();
        assertEquals(1, received.size());
        FirmataCommandSysex command = assertInstanceOf(FirmataCommandSysex.class,
            assertInstanceOf(FirmataMessageCommand.class, received.get(0)).getCommand());
        assertInstanceOf(SysexCommandPinStateResponse.class, command.getCommand());
    }

    @Test
    void aSysexEndedByTheNextStatusByteDoesNotHoldBackWhatFollows() throws Exception {
        ScriptedTransport transport = new ScriptedTransport(Integer.MAX_VALUE);
        List<FirmataMessage> received = new ArrayList<>();
        FirmataMessageCodec codec = new FirmataMessageCodec(transport, received::add);

        // A sysex start and one data byte, then a pin update; the terminator never comes.
        transport.deliver(bytes(0xF0, 0x01));
        codec.processIncomingData();
        transport.deliver(DIGITAL_IO);
        codec.processIncomingData();

        assertEquals(1, received.size(), "the pin update behind the unterminated sysex is delivered");
        assertInstanceOf(FirmataMessageDigitalIO.class, received.get(0));
        assertEquals(0, transport.getNumBytesAvailable());
    }

    @Test
    void aSysexLongerThanTheTransportCanHoldIsDropped() throws Exception {
        int capacity = 16;
        ScriptedTransport transport = new ScriptedTransport(capacity);
        List<FirmataMessage> received = new ArrayList<>();
        FirmataMessageCodec codec = new FirmataMessageCodec(transport, received::add);

        // Nothing but data bytes after the sysex start, as many as the transport can hold.
        byte[] unterminated = new byte[capacity];
        Arrays.fill(unterminated, (byte) 0x01);
        unterminated[0] = (byte) 0xF0;
        transport.deliver(unterminated);
        codec.processIncomingData();
        assertTrue(transport.getNumBytesAvailable() < capacity,
            "a full buffer without a terminator is not waited on");

        transport.deliver(DIGITAL_IO);
        codec.processIncomingData();
        assertEquals(1, received.size());
        assertInstanceOf(FirmataMessageDigitalIO.class, received.get(0));
    }

    /** The data bytes a dropped sysex leaves behind are skipped as such, not as framing errors. */
    @Test
    void aDataByteOutsideAMessageIsSkipped() throws Exception {
        FirmataMessageCodec codec = new FirmataMessageCodec(new ScriptedTransport(Integer.MAX_VALUE), message -> { });
        assertEquals(-2, codec.calculateTotalMessageSize(bytes(0x01), 1));
        assertEquals(-2, codec.calculateTotalMessageSize(bytes(0x7F), 1));
    }
}
