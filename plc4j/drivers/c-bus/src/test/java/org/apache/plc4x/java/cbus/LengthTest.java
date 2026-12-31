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
package org.apache.plc4x.java.cbus;

import org.apache.plc4x.java.cbus.readwrite.*;
import org.apache.plc4x.java.cbus.readwrite.utils.StaticHelper;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.fields.exceptions.ParseValidationException;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.function.ThrowingSupplier;

import java.util.Arrays;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

/**
 * Lengths that the command byte declares and the parser computes by subtracting the bytes read before them.
 */
class LengthTest {

    private static ReadBufferByteBased buffer(int... bytes) {
        byte[] raw = new byte[bytes.length];
        for (int i = 0; i < bytes.length; i++) {
            raw[i] = (byte) bytes[i];
        }
        return new ReadBufferByteBased(raw, StaticHelper.OPTIONS);
    }

    private static int[] withTrailing(int... head) {
        int[] bytes = Arrays.copyOf(head, head.length + 255);
        Arrays.fill(bytes, head.length, bytes.length, 0x55);
        return bytes;
    }

    private static void assertValidationFails(ThrowingSupplier<?> parse) {
        assertThatThrownBy(parse::get).satisfies(e -> {
            Throwable cause = e;
            while (cause != null && !(cause instanceof ParseValidationException)) {
                cause = cause.getCause();
            }
            assertThat(cause).as("a ParseValidationException in %s", e.toString()).isNotNull();
        });
    }

    // A status reply carries the application and the block start (2 bytes) before its status bytes, an extended
    // status reply the coding too (3 bytes); a write the parameter number and code (2 bytes), a reply the parameter
    // number and an identify reply the attribute (1 byte). A command byte declaring fewer bytes than those made the
    // count negative: the status bytes and the identify data were read as no array, a write or reply failed on a
    // negative byte count.
    @Test
    void calDataShorterThanItsHeaderIsAnError() {
        assertValidationFails(() -> CALData.staticParse(buffer(0xC1, 0x38, 0x00), new RequestContext(false)));
        assertValidationFails(() -> CALData.staticParse(buffer(withTrailing(0xE2, 0x00, 0x38, 0x00)), new RequestContext(false)));
        assertValidationFails(() -> CALData.staticParse(buffer(withTrailing(0xA1, 0x30, 0x00)), new RequestContext(false)));
        assertValidationFails(() -> CALData.staticParse(buffer(withTrailing(0x80, 0x30)), new RequestContext(false)));
        assertValidationFails(() -> CALData.staticParse(buffer(withTrailing(0x80, 0x0C)), new RequestContext(true)));
    }

    @Test
    void statusReplyOfItsHeaderLengthHasNoStatusBytes() throws Exception {
        CALData data = CALData.staticParse(buffer(0xC2, 0x38, 0x00), new RequestContext(false));
        assertThat(data).isInstanceOf(CALDataStatus.class);
        assertThat(((CALDataStatus) data).getStatusBytes()).isEmpty();
    }

    @Test
    void networkRouteWithAStackDepthOf0IsAnError() throws Exception {
        assertValidationFails(() -> NetworkRoute.staticParse(buffer(0x00, 0x01, 0x02)));
        assertThat(NetworkRoute.staticParse(buffer(0x09, 0x01, 0x02)).getAdditionalBridgeAddresses()).isEmpty();
    }

    @Test
    void applicationDataShorterThanItsHeaderIsAnError() {
        // lighting label of 1 byte: group, text label options and language are 3
        assertValidationFails(() -> LightingData.staticParse(buffer(0xA1, 0x01, 0x00, 0x01, 0x55, 0x55)));
        // security off of 0 bytes: the argument is 1
        assertValidationFails(() -> SecurityData.staticParse(buffer(0x00, 0x01, 0x55)));
        // telephony line off hook of 1 byte: argument and reason are 2
        assertValidationFails(() -> TelephonyData.staticParse(buffer(0xA1, 0x02, 0x01, 0x55)));
    }

    // The raw value of a measurement is its two value bytes, the first the high byte.
    @Test
    void measurementRawValueKeepsTheHighByte() throws Exception {
        int[] raw = {0x0E, 0x01, 0x02, 0x00, 0x01, 0x12, 0x34};
        MeasurementData data = MeasurementData.staticParse(buffer(raw));
        assertThat(data).isInstanceOf(MeasurementDataChannelMeasurementData.class);
        MeasurementDataChannelMeasurementData measurement = (MeasurementDataChannelMeasurementData) data;
        assertThat(measurement.getMsb()).isEqualTo((short) 0x12);
        assertThat(measurement.getLsb()).isEqualTo((short) 0x34);
        assertThat(measurement.getRawValue()).isEqualTo(0x1234);

        WriteBufferByteBased writeBuffer = new WriteBufferByteBased(new byte[raw.length], StaticHelper.OPTIONS);
        measurement.serialize(writeBuffer);
        assertThat(writeBuffer.getBytes()).containsExactly(0x0E, 0x01, 0x02, 0x00, 0x01, 0x12, 0x34);
    }
}
