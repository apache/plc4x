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

package org.apache.plc4x.java.rejecttest.readwrite;

import org.apache.plc4x.java.spi.buffers.api.Message;
import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WriteBuffer;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;

/**
 * A message for testing the testsuite runners: the first byte of its input says how parsing goes.
 */
public class Probe implements Message {

    public static final byte PARSES = 0x00;
    public static final byte REFUSES = 0x01;
    public static final byte THROWS_UNCHECKED = 0x02;
    public static final byte HANGS = 0x03;
    public static final byte OVERFLOWS_THE_STACK = 0x04;
    /** Reads a second byte, and throws an unchecked exception when it is missing. */
    public static final byte THROWS_UNCHECKED_WHEN_TRUNCATED = 0x05;

    public static Probe staticParse(ReadBuffer readBuffer) throws BufferException {
        byte behaviour = readBuffer.readBits(8)[0];
        switch (behaviour) {
            case PARSES:
                return new Probe();
            case REFUSES:
                throw new BufferException("refused");
            case THROWS_UNCHECKED:
                throw new IllegalStateException("unchecked");
            case HANGS:
                while (!Thread.currentThread().isInterrupted()) {
                    Thread.onSpinWait();
                }
                throw new BufferException("interrupted");
            case OVERFLOWS_THE_STACK:
                return recurse(0);
            case THROWS_UNCHECKED_WHEN_TRUNCATED:
                if (readBuffer.getRemainingBits() < 8) {
                    throw new IllegalStateException("truncated");
                }
                readBuffer.readBits(8);
                return new Probe();
            default:
                throw new BufferException("unknown behaviour " + behaviour);
        }
    }

    private static Probe recurse(int depth) {
        if (depth == Integer.MAX_VALUE) {
            return new Probe();
        }
        return recurse(depth + 1);
    }

    @Override
    public void serialize(WriteBuffer writeBuffer) throws BufferException {
        writeBuffer.writeBits(8, new byte[]{PARSES});
    }

    @Override
    public int getLengthInBytes() {
        return 1;
    }

    @Override
    public int getLengthInBits() {
        return 8;
    }
}
