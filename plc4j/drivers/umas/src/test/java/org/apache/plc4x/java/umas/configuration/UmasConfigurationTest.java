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
package org.apache.plc4x.java.umas.configuration;

import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.apache.plc4x.java.umas.UmasDriver;
import org.apache.plc4x.java.umas.readwrite.Constants;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.assertj.core.api.Assertions.assertThat;

class UmasConfigurationTest {

    @Test
    void accessorsRoundtrip() {
        UmasConfiguration cfg = new UmasConfiguration();
        cfg.setUnitIdentifier(7);
        cfg.setRequestTimeout(5_000);
        cfg.setMaxFrameSize(240);

        assertThat(cfg.getUnitIdentifier()).isEqualTo(7);
        assertThat(cfg.getRequestTimeout()).isEqualTo(5_000);
        assertThat(cfg.getMaxFrameSize()).isEqualTo(240);
        assertThat(cfg.toString()).isNotEmpty();
    }

    @Test
    void tcpTransportDefaultPort() {
        // Just exercise the override; the exact value is implementation detail.
        assertThat(new UmasTcpTransportConfiguration().getDefaultPort()).isPositive();
    }

    @Test
    void defaultsAreApplied() {
        UmasConfiguration cfg = new ConfigurationFactory().createConfiguration(UmasConfiguration.class, "");
        assertThat(cfg.getUnitIdentifier()).isZero();
        assertThat(cfg.getRequestTimeout()).isEqualTo(4_000);
        assertThat(cfg.getMaxFrameSize()).isEqualTo(65_535);
    }

    @Test
    void newConfigurationStartsWithTheDeclaredDefaults() {
        assertThat(new UmasConfiguration().toString()).isEqualTo("UmasConfiguration{unitIdentifier=0, "
            + "requestTimeout=4000, maxFrameSize=65535}");
    }

    @Test
    void overridesAreParsed() {
        UmasConfiguration cfg = new ConfigurationFactory().createConfiguration(UmasConfiguration.class,
            "unit-identifier=3&request-timeout-ms=1500&max-frame-size=260");
        assertThat(cfg.getUnitIdentifier()).isEqualTo(3);
        assertThat(cfg.getRequestTimeout()).isEqualTo(1_500);
        assertThat(cfg.getMaxFrameSize()).isEqualTo(260);
    }

    // browser-generate-array-nodes was declared and read by nothing: it is not an option of the driver.
    @Test
    void theDriverDescribesTheOptionsItReads() {
        List<String> keys = new UmasDriver().getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
            .getOptions().stream().map(Option::getKey).toList();
        assertThat(keys).containsExactly("unit-identifier", "request-timeout-ms", "max-frame-size");
    }

    @Test
    void transportsAreTheDeclaredOnes() {
        UmasDriver driver = new UmasDriver();
        assertThat(driver.getDefaultTransportCode()).contains("tcp");
        assertThat(driver.getSupportedTransportCodes()).isEqualTo(List.of("tcp", "test"));
        assertThat(driver.defaultPorts("tcp")).isEqualTo(Set.of(Constants.UMASTCPDEFAULTPORT));
        assertThat(driver.defaultPorts("udp")).isEmpty();
        assertThat(new UmasTcpTransportConfiguration().getDefaultPort()).isEqualTo(Constants.UMASTCPDEFAULTPORT);
        assertThat(UmasTransports.configurationClass("tcp")).isEqualTo(UmasTcpTransportConfiguration.class);
        assertThat(UmasTransports.configurationClass("udp")).isNull();
    }
}
