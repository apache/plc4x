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
package org.apache.plc4x.java.eip.base.configuration;

import org.apache.plc4x.java.api.PlcDriver;
import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.eip.base.EIPDriver;
import org.apache.plc4x.java.eip.logix.LogixDriver;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The configuration generated from eip.options, which the eip and logix drivers share.
 */
class EIPConfigurationTest {

    @Test
    void theDefaultsAreThoseOfTheSpecification() {
        EIPConfiguration configuration = new ConfigurationFactory().createConfiguration(EIPConfiguration.class, "");
        assertEquals(1, configuration.getBackplane());
        assertEquals(0, configuration.getSlot());
        assertTrue(configuration.isBigEndian());
        assertEquals(0, configuration.getConnectionSerialNumber());
        assertFalse(configuration.isForceUnconnectedOperation());
        assertEquals(10_000, configuration.getRequestTimeout());
        assertNull(configuration.getCommunicationPath());
    }

    @Test
    void aConnectionStringSetsEveryOption() {
        EIPConfiguration configuration = new ConfigurationFactory().createConfiguration(EIPConfiguration.class,
            "backplane=2&slot=3&big-endian=false&connection-serial-number=4660&force-unconnected-operation=true"
                + "&request-timeout-ms=2500&communication-path=1,4,2,192.168.0.1,1,1");
        assertEquals(2, configuration.getBackplane());
        assertEquals(3, configuration.getSlot());
        assertFalse(configuration.isBigEndian());
        assertEquals(4660, configuration.getConnectionSerialNumber());
        assertTrue(configuration.isForceUnconnectedOperation());
        assertEquals(2500, configuration.getRequestTimeout());
        assertEquals("1,4,2,192.168.0.1,1,1", configuration.getCommunicationPath());
        assertEquals("EIPConfiguration{backplane=2, slot=3, bigEndian=false, connectionSerialNumber=4660, "
            + "forceUnconnectedOperation=true, requestTimeout=2500, communicationPath=1,4,2,192.168.0.1,1,1}",
            configuration.toString());
    }

    // The backplane and slot carried a bare @ConfigurationParameter before, which the option metadata (and so the
    // website table) skipped; the generated class names every option.
    @Test
    void bothDriversDescribeTheSameSevenOptions() {
        List<String> expected = List.of("backplane", "slot", "big-endian", "connection-serial-number",
            "force-unconnected-operation", "request-timeout-ms", "communication-path");
        for (PlcDriver driver : List.of(new EIPDriver(), new LogixDriver())) {
            List<String> keys = driver.getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
                .getOptions().stream().map(Option::getKey).toList();
            assertEquals(expected, keys, driver.getProtocolCode());
        }
    }

    @Test
    void bothDriversSpeakTcpOnPort44818() {
        assertEquals(Optional.of("tcp"), EipTransports.defaultTransportCode());
        assertEquals(List.of("tcp", "test"), EipTransports.supportedTransportCodes());
        assertEquals(Set.of(44818), EipTransports.defaultPorts("tcp"));
        assertEquals(Set.of(), EipTransports.defaultPorts("udp"));
        assertEquals(EipTcpTransportConfiguration.class, EipTransports.configurationClass("tcp"));
        assertEquals(44818, new EipTcpTransportConfiguration().getDefaultPort());

        assertEquals(Optional.of("tcp"), LogixTransports.defaultTransportCode());
        assertEquals(List.of("tcp", "test"), LogixTransports.supportedTransportCodes());
        assertEquals(Set.of(44818), LogixTransports.defaultPorts("tcp"));
        assertEquals(LogixTcpTransportConfiguration.class, LogixTransports.configurationClass("tcp"));
        assertEquals(44818, new LogixTcpTransportConfiguration().getDefaultPort());

        assertEquals(EIPDriver.PORT, new EipTcpTransportConfiguration().getDefaultPort());
    }
}
