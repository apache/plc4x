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
package org.apache.plc4x.java.knxnetip.configuration;

import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.knxnetip.KnxNetIpDriver;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The configuration generated from knxnetip.options.
 */
class KnxNetIpConfigurationTest {

    @Test
    void theDefaultsAreThoseOfTheSpecification() {
        KnxNetIpConfiguration configuration =
            new ConfigurationFactory().createConfiguration(KnxNetIpConfiguration.class, "");
        assertNull(configuration.getKnxprojFilePath());
        assertNull(configuration.getKnxprojPassword());
        assertEquals(3, configuration.getGroupAddressNumLevels());
        assertEquals("LINK_LAYER", configuration.getConnectionType());
        assertEquals(10_000, configuration.getRequestTimeout());
        assertFalse(configuration.isNatMode());
    }

    @Test
    void aConnectionStringSetsEveryOption() {
        KnxNetIpConfiguration configuration = new ConfigurationFactory().createConfiguration(KnxNetIpConfiguration.class,
            "knxproj-file-path=/tmp/x.knxproj&knxproj-password=pw&group-address-num-levels=2"
                + "&connection-type=busmonitor&request-timeout-ms=2500&nat-mode=true");
        assertEquals(new File("/tmp/x.knxproj"), configuration.getKnxprojFilePath());
        assertEquals("pw", configuration.getKnxprojPassword());
        assertEquals(2, configuration.getGroupAddressNumLevels());
        // Read in any case, and kept as knxnetip.options writes it, as plc4go does.
        assertEquals("BUSMONITOR", configuration.getConnectionType());
        assertEquals(2500, configuration.getRequestTimeout());
        assertTrue(configuration.isNatMode());
        // The password is a secret: it never reaches a log line through toString().
        assertEquals("KnxNetIpConfiguration{knxprojFilePath=" + new File("/tmp/x.knxproj")
                + ", knxprojPassword=<redacted>, groupAddressNumLevels=2, connectionType=BUSMONITOR"
                + ", requestTimeout=2500, natMode=true}",
            configuration.toString());
    }

    @Test
    void theDriverDescribesTheSixOptions() {
        List<String> keys = new KnxNetIpDriver().getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
            .getOptions().stream().map(Option::getKey).toList();
        assertEquals(List.of("knxproj-file-path", "knxproj-password", "group-address-num-levels", "connection-type",
            "request-timeout-ms", "nat-mode"), keys);
    }

    @Test
    void theDriverSpeaksUdpOnPort3671() {
        assertEquals(Optional.of("udp"), KnxNetIpTransports.defaultTransportCode());
        assertEquals(List.of("udp", "test"), KnxNetIpTransports.supportedTransportCodes());
        assertEquals(Set.of(3671), KnxNetIpTransports.defaultPorts("udp"));
        assertEquals(Set.of(), KnxNetIpTransports.defaultPorts("tcp"));
        assertEquals(KnxNetIpUdpTransportConfiguration.class, KnxNetIpTransports.configurationClass("udp"));
        assertNull(KnxNetIpTransports.configurationClass("tcp"));
        assertEquals(KnxNetIpDriver.KNXNET_IP_PORT, new KnxNetIpUdpTransportConfiguration().getDefaultPort());

        KnxNetIpDriver driver = new KnxNetIpDriver();
        assertEquals(Optional.of("udp"), driver.getDefaultTransportCode());
        assertEquals(Set.of(3671), driver.defaultPorts("udp"));
    }
}
