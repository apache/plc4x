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
package org.apache.plc4x.java.eip;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.eip.base.EIPDriver;
import org.apache.plc4x.java.eip.base.configuration.EIPConfiguration;
import org.apache.plc4x.java.eip.base.configuration.EipTransports;
import org.apache.plc4x.java.eip.base.configuration.LogixTransports;
import org.apache.plc4x.java.eip.logix.LogixDriver;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code eip.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class EipSpecifiedOptionsTest {

    @Test
    void eIPConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(EIPConfiguration.class);
    }

    @Test
    void theTransportsOfEipRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(EipTransports.supportedTransportCodes(), EipTransports::configurationClass),
            "no transport declares options of its own");
    }

    @Test
    void theTransportsOfLogixRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(LogixTransports.supportedTransportCodes(), LogixTransports::configurationClass),
            "no transport declares options of its own");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'slot' must be a whole number from -128 to 127, but was '128'",
            assertThrows(PlcConnectionException.class, () -> new EIPDriver().getConnection("eip://127.0.0.1:1?slot=128")).getMessage());
        assertEquals("Option 'connection-serial-number' must be a whole number from 0 to 65535, but was '65536'",
            assertThrows(PlcConnectionException.class, () -> new LogixDriver().getConnection("logix://127.0.0.1:1?connection-serial-number=65536")).getMessage());
    }
}
