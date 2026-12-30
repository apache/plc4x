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
package org.apache.plc4x.java.knxnetip;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.knxnetip.KnxNetIpDriver;
import org.apache.plc4x.java.knxnetip.configuration.KnxNetIpConfiguration;
import org.apache.plc4x.java.knxnetip.configuration.KnxNetIpTransports;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code knxnetip.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class KnxNetIpSpecifiedOptionsTest {

    @Test
    void knxNetIpConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(KnxNetIpConfiguration.class);
    }

    @Test
    void theTransportsOfKnxNetIpRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(KnxNetIpTransports.supportedTransportCodes(), KnxNetIpTransports::configurationClass),
            "no transport declares options of its own");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'group-address-num-levels' must be a whole number from 1 to 3, but was '4'",
            assertThrows(PlcConnectionException.class, () -> new KnxNetIpDriver().getConnection("knxnet-ip://127.0.0.1:1?group-address-num-levels=4")).getMessage());
        assertEquals("Option 'connection-type' must be one of LINK_LAYER, RAW, BUSMONITOR, but was 'TUNNEL_RAW'",
            assertThrows(PlcConnectionException.class, () -> new KnxNetIpDriver().getConnection("knxnet-ip://127.0.0.1:1?connection-type=TUNNEL_RAW")).getMessage());
    }
}
