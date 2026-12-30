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
package org.apache.plc4x.java.firmata.configuration;

import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;

class FirmataConfigurationTest {

    @Test
    void requestTimeoutRoundTrip() {
        FirmataConfiguration config = new FirmataConfiguration();
        config.setRequestTimeout(15_000);
        assertEquals(15_000, config.getRequestTimeout());
    }

    @Test
    void defaultsAndOverridesAreParsed() {
        assertEquals(10_000, new FirmataConfiguration().getRequestTimeout());
        assertEquals(10_000, new ConfigurationFactory()
            .createConfiguration(FirmataConfiguration.class, "").getRequestTimeout());
        FirmataConfiguration config = new ConfigurationFactory()
            .createConfiguration(FirmataConfiguration.class, "request-timeout-ms=250");
        assertEquals(250, config.getRequestTimeout());
        assertEquals("FirmataConfiguration{requestTimeout=250}", config.toString());
    }

    @Test
    void transportsAreTheDeclaredOnes() {
        assertEquals(Optional.of("serial"), FirmataTransports.defaultTransportCode());
        assertEquals(List.of("serial", "tcp", "test"), FirmataTransports.supportedTransportCodes());
        assertEquals(FirmataSerialTransportConfiguration.class, FirmataTransports.configurationClass("serial"));
        assertEquals(FirmataTcpTransportConfiguration.class, FirmataTransports.configurationClass("tcp"));
        assertNull(FirmataTransports.configurationClass("udp"));
    }

}
