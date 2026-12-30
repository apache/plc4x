/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.opcua;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.apache.plc4x.java.opcua.readwrite.CreateSubscriptionResponse;
import org.junit.jupiter.api.Test;

/**
 * Publish requests are sent at the publishing interval the server granted. The server may revise
 * the requested interval either way, but it does not get to make the client send publish requests
 * at any rate it likes.
 */
class PublishingIntervalTest {

    /** A revised interval below a millisecond used to have the client publish every millisecond. */
    @Test
    void aRevisedIntervalIsFollowedDownToTheFloor() {
        assertEquals(50L, revised(1000L, 0.6d));
        assertEquals(50L, revised(1000L, 0.4d), "rounded to 0, which no schedule accepts");
        assertEquals(50L, revised(1000L, 20d));
        assertEquals(250L, revised(1000L, 250d), "a server's own maximum interval is followed");
        assertEquals(10_000L, revised(60_000L, 10_000d));
    }

    /** A client asking for less than the floor gets what it asked for, not what the server says. */
    @Test
    void aRequestedIntervalBelowTheFloorIsTheFloor() {
        assertEquals(10L, revised(10L, 0.6d));
        assertEquals(20L, revised(10L, 20d));
    }

    @Test
    void aLongerRevisedIntervalIsFollowed() {
        assertEquals(500L, revised(100L, 500d));
        assertEquals(1001L, revised(1000L, 1000.6d));
    }

    /** Publish timeouts are ten intervals and travel as a UInt32 timeout hint. */
    @Test
    void aRevisedIntervalAboveAnHourIsCappedAtAnHour() {
        assertEquals(OpcuaConnection.MAX_PUBLISHING_INTERVAL_MS, revised(1000L, 1e12d));
        assertEquals(OpcuaConnection.MAX_PUBLISHING_INTERVAL_MS, revised(1000L, Double.MAX_VALUE));
    }

    @Test
    void anUnusableRevisedIntervalKeepsTheRequestedOne() {
        assertEquals(1000L, revised(1000L, 0d));
        assertEquals(1000L, revised(1000L, -5d));
        assertEquals(1000L, revised(1000L, Double.NaN));
        assertEquals(1000L, revised(1000L, Double.POSITIVE_INFINITY));
    }

    /** A requested interval of 0 asks for the server's fastest; the schedule needs at least 1 ms. */
    @Test
    void theIntervalIsNeverBelowOneMillisecond() {
        assertEquals(1L, revised(0L, 0.2d));
        assertEquals(1L, revised(0L, 0d));
        assertEquals(20L, revised(0L, 20d));
    }

    private static long revised(long requested, double revisedInterval) {
        return OpcuaConnection.revisedPublishingInterval(
            new CreateSubscriptionResponse(null, 1L, revisedInterval, 0L, 0L), requested);
    }
}
