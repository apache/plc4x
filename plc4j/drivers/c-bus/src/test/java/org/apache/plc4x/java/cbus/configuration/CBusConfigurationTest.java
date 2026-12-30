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
package org.apache.plc4x.java.cbus.configuration;

import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.cbus.CBusDriver;
import org.apache.plc4x.java.cbus.readwrite.Constants;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.assertj.core.api.Assertions.assertThat;

class CBusConfigurationTest {

    @Test
    void srchkRoundtripsAndToStringReflectsValue() {
        CBusConfiguration cfg = new CBusConfiguration();
        assertThat(cfg.isSrchk()).isTrue();
        assertThat(cfg.toString()).contains("srchk=true");

        cfg.setSrchk(false);
        assertThat(cfg.isSrchk()).isFalse();
        assertThat(cfg.toString()).contains("srchk=false");
    }

    @Test
    void aConnectionStringSetsSrchk() {
        // The default is that of plc4go, which sets the PCI up with checksums.
        assertThat(new ConfigurationFactory().createConfiguration(CBusConfiguration.class, "").isSrchk()).isTrue();
        assertThat(new ConfigurationFactory().createConfiguration(CBusConfiguration.class, "srchk=false").isSrchk())
            .isFalse();
        assertThat(new ConfigurationFactory().createConfiguration(CBusConfiguration.class, "srchk=true").isSrchk())
            .isTrue();
    }

    // plc4j has srchk only: the other options of c-bus.options set the PCI up, which plc4j does not do.
    @Test
    void theDriverDescribesSrchkOnly() {
        List<String> keys = new CBusDriver().getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
            .getOptions().stream().map(Option::getKey).toList();
        assertThat(keys).containsExactly("srchk");
    }

    @Test
    void theDriverSpeaksTcpOnPort10001() {
        assertThat(CBusTransports.defaultTransportCode()).isEqualTo(Optional.of("tcp"));
        assertThat(CBusTransports.supportedTransportCodes()).containsExactly("tcp", "test");
        assertThat(CBusTransports.defaultPorts("tcp")).isEqualTo(Set.of(10001));
        assertThat(CBusTransports.defaultPorts("udp")).isEmpty();
        assertThat(CBusTransports.configurationClass("tcp")).isEqualTo(CBusTcpTransportConfiguration.class);
        assertThat(CBusTransports.configurationClass("udp")).isNull();

        CBusDriver driver = new CBusDriver();
        assertThat(driver.getDefaultTransportCode()).isEqualTo(Optional.of("tcp"));
        assertThat(driver.getSupportedTransportCodes()).containsExactly("tcp", "test");
        assertThat(driver.defaultPorts("tcp")).isEqualTo(Set.of(10001));
    }

    @Test
    void tcpTransportDefaultPortMatchesProtocolConstant() {
        assertThat(new CBusTcpTransportConfiguration().getDefaultPort())
            .isEqualTo(Constants.CBUSTCPDEFAULTPORT);
    }
}
