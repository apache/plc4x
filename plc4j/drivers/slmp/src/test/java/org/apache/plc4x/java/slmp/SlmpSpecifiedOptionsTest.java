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
package org.apache.plc4x.java.slmp;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.slmp.SlmpDriver;
import org.apache.plc4x.java.slmp.config.SlmpConfiguration;
import org.apache.plc4x.java.slmp.config.SlmpTransports;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code slmp.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class SlmpSpecifiedOptionsTest {

    @Test
    void slmpConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(SlmpConfiguration.class);
    }

    @Test
    void theTransportsOfSlmpRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(SlmpTransports.supportedTransportCodes(), SlmpTransports::configurationClass),
            "no transport declares options of its own");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'monitoring-timer' must be a whole number from 0 to 65535, but was '65536'",
            assertThrows(PlcConnectionException.class, () -> new SlmpDriver().getConnection("slmp://127.0.0.1:1?monitoring-timer=65536")).getMessage());
        assertEquals("Option 'request-timeout-ms' must be a whole number from 1 to 2147483647, but was '0'",
            assertThrows(PlcConnectionException.class, () -> new SlmpDriver().getConnection("slmp://127.0.0.1:1?request-timeout-ms=0")).getMessage());
    }
}
