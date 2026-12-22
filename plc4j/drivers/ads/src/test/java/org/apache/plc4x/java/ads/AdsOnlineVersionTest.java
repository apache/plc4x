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

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

class AdsOnlineVersionTest {

    @Test
    void decodesOnlineChangeCounterAsLittleEndian() throws Exception {
        assertEquals(0L, AdsTcpConnection.decodeOnlineVersion(new byte[] {0, 0, 0, 0}));
        assertEquals(1L, AdsTcpConnection.decodeOnlineVersion(new byte[] {1, 0, 0, 0}));
        assertEquals(0x12345678L, AdsTcpConnection.decodeOnlineVersion(new byte[] {0x78, 0x56, 0x34, 0x12}));
        assertEquals(0xFFFFFFFFL, AdsTcpConnection.decodeOnlineVersion(new byte[] {-1, -1, -1, -1}));
    }
}
