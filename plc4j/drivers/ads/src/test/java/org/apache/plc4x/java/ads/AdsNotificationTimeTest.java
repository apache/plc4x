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
package org.apache.plc4x.java.ads;

import org.apache.plc4x.java.api.exceptions.PlcException;
import org.junit.jupiter.api.Test;

import java.time.Duration;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The cycle time and the maximum delay of an AddDeviceNotification are read by the device in
 * units of 100 ns (measured on TwinCAT 2 and 3, GH-2917): a 500 ms subscription sent as 500 ran
 * at the task cycle.
 */
class AdsNotificationTimeTest {

    @Test
    void anIntervalIsSentInUnitsOf100Nanoseconds() throws Exception {
        assertEquals(0L, AdsTcpConnection.toNotificationTime("value", Duration.ZERO));
        assertEquals(5_000_000L, AdsTcpConnection.toNotificationTime("value", Duration.ofMillis(500)));
        assertEquals(10_000_000L, AdsTcpConnection.toNotificationTime("value", Duration.ofSeconds(1)));
        assertEquals(15_000L, AdsTcpConnection.toNotificationTime("value", Duration.ofMillis(1).plusNanos(500_000)));
        // The longest interval the 32-bit field holds: 429.4967295 s.
        assertEquals(0xFFFF_FFFFL, AdsTcpConnection.toNotificationTime("value", Duration.ofNanos(0xFFFF_FFFFL * 100)));
    }

    @Test
    void anIntervalTheFieldCannotHoldIsRefused() {
        PlcException tooLong = assertThrows(PlcException.class,
            () -> AdsTcpConnection.toNotificationTime("value", Duration.ofMinutes(10)));
        assertTrue(tooLong.getMessage().contains("'value'"), tooLong.getMessage());
        assertTrue(tooLong.getMessage().contains("PT10M"), tooLong.getMessage());

        assertThrows(PlcException.class,
            () -> AdsTcpConnection.toNotificationTime("value", Duration.ofNanos(0xFFFF_FFFFL * 100 + 100)));
        assertThrows(PlcException.class,
            () -> AdsTcpConnection.toNotificationTime("value", Duration.ofMillis(-1)));
    }
}
