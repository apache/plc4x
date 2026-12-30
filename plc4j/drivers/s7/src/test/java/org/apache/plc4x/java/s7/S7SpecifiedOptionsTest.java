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
package org.apache.plc4x.java.s7;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.s7.S7Driver;
import org.apache.plc4x.java.s7.configuration.S7Configuration;
import org.apache.plc4x.java.s7.configuration.S7Transports;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code s7.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class S7SpecifiedOptionsTest {

    @Test
    void s7ConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(S7Configuration.class);
    }

    @Test
    void theTransportsOfS7RefuseWhatTheSpecificationForbids() {
        assertEquals(1, SpecifiedOptionsTester.assertTransportsEnforced(S7Transports.supportedTransportCodes(), S7Transports::configurationClass),
            "one transport declares options of its own (cotp.*)");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'pdu-size' must be a whole number from 0 to 65535, but was '65536'",
            assertThrows(PlcConnectionException.class, () -> new S7Driver().getConnection("s7://127.0.0.1:1?pdu-size=65536")).getMessage());
        assertEquals("Option 'cotp.remote-device-group' must be one of PG_OR_PC, OS, OTHERS, but was 'os'",
            assertThrows(PlcConnectionException.class, () -> new S7Driver().getConnection("s7://127.0.0.1:1?cotp.remote-device-group=os")).getMessage());
        assertEquals("Option 'controller-type' must be one of ANY, S7_200, S7_300, S7_400, S7_1200, S7_1500, LOGO, but was 's7_1500'",
            assertThrows(PlcConnectionException.class, () -> new S7Driver().getConnection("s7://127.0.0.1:1/127.0.0.2:1?controller-type=s7_1500")).getMessage());
    }

    // The S7H heartbeat and failover times start at 1 ms: 0 failed in scheduleAtFixedRate only when the dual-path
    // connection was opened.
    @Test
    void anS7hTimeOfZeroFailsBeforeTheConnectionIsOpened() {
        assertEquals("Option 'ha-heartbeat-interval-ms' must be a whole number from 1 to 2147483647, but was '0'",
            assertThrows(PlcConnectionException.class, () -> new S7Driver().getConnection("s7://127.0.0.1:1/127.0.0.2:1?ha-heartbeat-interval-ms=0")).getMessage());
        assertEquals("Option 'ha-failover-timeout-ms' must be a whole number from 1 to 2147483647, but was '-5'",
            assertThrows(PlcConnectionException.class, () -> new S7Driver().getConnection("s7://127.0.0.1:1/127.0.0.2:1?ha-failover-timeout-ms=-5")).getMessage());
    }
}
