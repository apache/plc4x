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

import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.drivers.MessageCodecBase;
import org.apache.plc4x.java.spi.drivers.exceptions.MessageCodecException;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;

import java.util.function.Consumer;
import org.apache.plc4x.java.firmata.readwrite.FirmataMessage;

/**
 * Message codec for the Firmata (MIDI-style) wire format. Each Firmata message
 * starts with a status byte where the high nibble identifies the message type
 * and the low nibble carries channel/pin information. The total message length
 * is therefore derivable from the first byte (plus, for sysex messages, by
 * scanning for the {@code 0xF7} terminator).
 *
 * <p>Logic mirrors the legacy {@code FirmataDriver.ByteLengthEstimator}:
 * <ul>
 *   <li>{@code 0xE0} (Analog IO) / {@code 0x90} (Digital IO): 3 bytes</li>
 *   <li>{@code 0xC0} (Subscribe Analog) / {@code 0xD0} (Subscribe Digital): 2 bytes</li>
 *   <li>{@code 0xF0} (System message): variable; sub-command in the low nibble
 *       further refines the length, with {@code 0xF0 0x00} (sysex) being
 *       framed by a trailing {@code 0xF7}.</li>
 * </ul>
 */
public class FirmataMessageCodec extends MessageCodecBase<FirmataMessage> {

    private static final int MIN_HEADER = 1;
    private static final byte SYSEX_END = (byte) 0xF7;

    /**
     * The longest sysex message the codec waits for, terminator included. Sysex messages from a
     * board are tens to a few hundred bytes (a capability response for a board with 70 pins is
     * about 1200), so this is far more than one needs. Past it no terminator is coming that the
     * codec should wait for, and every byte that arrives would only be scanned again.
     */
    static final int MAX_SYSEX_SIZE = 4096;

    public FirmataMessageCodec(TransportInstance<?> transportInstance, Consumer<FirmataMessage> messageHandler) {
        super("Firmata", transportInstance, messageHandler);
    }

    @Override
    protected int getMinimumHeaderSize() {
        return MIN_HEADER;
    }

    @Override
    protected int calculateTotalMessageSize(byte[] header, int availableBytes) throws MessageCodecException {
        int first = header[0] & 0xFF;
        int type = first & 0xF0;
        switch (type) {
            case 0xE0:
            case 0x90:
                return 3;
            case 0xC0:
            case 0xD0:
                return 2;
            case 0xF0:
                return calculateSystemMessageSize(first, availableBytes);
            default:
                if ((first & 0x80) == 0) {
                    // A data byte outside any message, as the rest of a sysex whose start was
                    // dropped leaves behind: nothing to report but that it is skipped.
                    return DESYNCHRONIZED;
                }
                throw new MessageCodecException("Invalid Firmata packet type: 0x" + Integer.toHexString(first));
        }
    }

    private int calculateSystemMessageSize(int firstByte, int availableBytes) throws MessageCodecException {
        int sub = firstByte & 0x0F;
        switch (sub) {
            case 0x00:
                // Sysex: scan forward for the 0xF7 terminator. The bytes in between are data
                // bytes, which never have their top bit set, so any other byte with it set is the
                // status byte of the next message and the sysex ended without its terminator.
                // Waiting for a terminator then would hold back every message behind it, and so
                // would waiting past the longest sysex a board sends or past what the transport
                // can hold. Either way the start of the sysex is dropped, and the codec moves on
                // until it reaches the next status byte.
                if (availableBytes < 2) {
                    return NEED_MORE_DATA;
                }
                int maxSize = Math.min(MAX_SYSEX_SIZE, transportInstance.getReceiveCapacity());
                try {
                    byte[] all = transportInstance.peekReadableBytes(Math.min(availableBytes, maxSize));
                    for (int i = 1; i < all.length; i++) {
                        if (all[i] == SYSEX_END) {
                            return i + 1;
                        }
                        if ((all[i] & 0x80) != 0) {
                            return DESYNCHRONIZED;
                        }
                    }
                    return all.length >= maxSize ? DESYNCHRONIZED : NEED_MORE_DATA;
                } catch (TransportException e) {
                    throw new MessageCodecException("Failed to peek at incoming Firmata bytes", e);
                }
            case 0x04:
            case 0x05:
            case 0x09:
                return 3;
            case 0x0F:
                return 1;
            default:
                throw new MessageCodecException("Invalid Firmata sysex sub-command: 0x"
                    + Integer.toHexString(firstByte));
        }
    }

    @Override
    protected FirmataMessage parseMessage(ReadBufferByteBased readBuffer) throws BufferException {
        return FirmataMessage.staticParse(readBuffer, true);
    }

}
