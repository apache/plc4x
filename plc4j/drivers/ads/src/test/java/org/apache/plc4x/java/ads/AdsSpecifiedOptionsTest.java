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

import org.apache.plc4x.java.ads.AdsPlcDriver;
import org.apache.plc4x.java.ads.configuration.AdsConfiguration;
import org.apache.plc4x.java.ads.configuration.AdsTransports;
import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code ads.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class AdsSpecifiedOptionsTest {

    @Test
    void adsConfigurationRefusesWhatTheSpecificationForbids() {
        // The required options, so that each one is checked on its own.
        SpecifiedOptionsTester.assertEnforced(AdsConfiguration.class, "",
            "target-ams-net-id=192.168.23.20.1.1&target-ams-port=851&source-ams-net-id=192.168.23.220.1.1&source-ams-port=65534");
    }

    @Test
    void theTransportsOfAdsRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(AdsTransports.supportedTransportCodes(), AdsTransports::configurationClass),
            "no transport declares options of its own");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'target-ams-port' must be a whole number from 0 to 65535, but was '65536'",
            assertThrows(PlcConnectionException.class, () -> new AdsPlcDriver().getConnection("ads:tcp://127.0.0.1:1?target-ams-net-id=192.168.23.20.1.1&target-ams-port=65536&source-ams-net-id=192.168.23.220.1.1&source-ams-port=65534")).getMessage());
    }
}
