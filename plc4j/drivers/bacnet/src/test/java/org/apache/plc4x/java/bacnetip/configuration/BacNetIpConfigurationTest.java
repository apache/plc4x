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
package org.apache.plc4x.java.bacnetip.configuration;

import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.bacnetip.BacNetIpDriver;
import org.apache.plc4x.java.bacnetip.readwrite.Constants;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The configuration generated from bacnetip.options.
 */
class BacNetIpConfigurationTest {

    @Test
    void theDefaultsAreThoseOfTheSpecification() {
        BacNetIpConfiguration configuration =
            new ConfigurationFactory().createConfiguration(BacNetIpConfiguration.class, "");
        assertNull(configuration.getEdeFilePath());
        assertNull(configuration.getEdeDirectoryPath());
    }

    @Test
    void aConnectionStringSetsEveryOption() {
        BacNetIpConfiguration configuration = new ConfigurationFactory().createConfiguration(BacNetIpConfiguration.class,
            "ede-file-path=/tmp/device.csv&ede-directory-path=/tmp/ede");
        assertEquals(new File("/tmp/device.csv"), configuration.getEdeFilePath());
        assertEquals(new File("/tmp/ede"), configuration.getEdeDirectoryPath());
    }

    // The configuration has the accessors generated from bacnetip.options only: the ones of the hand-written
    // class it replaced (getEdeFile(), getEdeDirectory() and their setters) are gone.
    @Test
    void theConfigurationHasNoOtherAccessorsOfTheEdeOptions() {
        assertEquals(Object.class, BacNetIpConfiguration.class.getSuperclass());
        for (String removed : List.of("getEdeFile", "getEdeDirectory", "setEdeFile", "setEdeDirectory")) {
            assertTrue(java.util.Arrays.stream(BacNetIpConfiguration.class.getMethods())
                .noneMatch(method -> method.getName().equals(removed)), removed);
        }
    }

    // The UDP port the driver binds is the udp transport's option, not one of the driver.
    @Test
    void theLocalPortIsTheOptionOfTheUdpTransport() {
        BacNetUdpTransportConfiguration transportConfiguration = new ConfigurationFactory()
            .createPrefixedConfiguration(BacNetUdpTransportConfiguration.class, "udp", "udp.local-port=47808");
        assertEquals(47808, transportConfiguration.localPort);
    }

    // plc4j has the two EDE options only: the others of bacnetip.options belong to a driver that sends requests.
    @Test
    void theDriverDescribesTheTwoEdeOptions() {
        List<String> keys = new BacNetIpDriver().getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
            .getOptions().stream().map(Option::getKey).toList();
        assertEquals(List.of("ede-file-path", "ede-directory-path"), keys);
    }

    @Test
    void theDriverSpeaksUdpOnPort47808() {
        assertEquals(Optional.of("udp"), BacNetTransports.defaultTransportCode());
        assertEquals(List.of("udp", "test"), BacNetTransports.supportedTransportCodes());
        assertEquals(Set.of(47808), BacNetTransports.defaultPorts("udp"));
        assertEquals(Set.of(), BacNetTransports.defaultPorts("tcp"));
        assertEquals(BacNetUdpTransportConfiguration.class, BacNetTransports.configurationClass("udp"));
        assertNull(BacNetTransports.configurationClass("tcp"));
        assertEquals(Constants.BACNETUDPDEFAULTPORT, new BacNetUdpTransportConfiguration().getDefaultPort());

        BacNetIpDriver driver = new BacNetIpDriver();
        assertEquals(Optional.of("udp"), driver.getDefaultTransportCode());
        // The driver did not name its default port before; its udp transport configuration did.
        assertEquals(Set.of(47808), driver.defaultPorts("udp"));
    }
}
