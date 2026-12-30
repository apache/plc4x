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
package org.apache.plc4x.java.bacnetip;

import org.apache.plc4x.java.bacnetip.configuration.BacNetIpConfiguration;
import org.apache.plc4x.java.bacnetip.configuration.BacNetTransports;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

/**
 * The configuration generated from {@code bacnetip.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class BacNetIpSpecifiedOptionsTest {

    @Test
    void bacNetIpConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(BacNetIpConfiguration.class);
    }

    @Test
    void theTransportsOfBacNetRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(BacNetTransports.supportedTransportCodes(), BacNetTransports::configurationClass),
            "no transport declares options of its own");
    }
}
