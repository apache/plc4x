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
package org.apache.plc4x.java.abeth.configuration;

import org.apache.plc4x.java.abeth.AbEthDriver;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.assertj.core.api.Assertions.assertThat;

class AbEthConfigurationTest {

    @Test
    void stationAndRequestTimeoutRoundtrip() {
        AbEthConfiguration cfg = new AbEthConfiguration();
        // The generated fields start with the declared defaults.
        assertThat(cfg.getStation()).isZero();
        assertThat(cfg.getRequestTimeout()).isEqualTo(10_000);

        cfg.setStation(7);
        cfg.setRequestTimeout(5_000);
        assertThat(cfg.getStation()).isEqualTo(7);
        assertThat(cfg.getRequestTimeout()).isEqualTo(5_000);
    }

    @Test
    void defaultsAndOverridesAreParsed() {
        AbEthConfiguration defaults = new ConfigurationFactory().createConfiguration(AbEthConfiguration.class, "");
        assertThat(defaults.getStation()).isZero();
        assertThat(defaults.getRequestTimeout()).isEqualTo(10_000);

        AbEthConfiguration cfg = new ConfigurationFactory()
            .createConfiguration(AbEthConfiguration.class, "station=5&request-timeout-ms=2500");
        assertThat(cfg.getStation()).isEqualTo(5);
        assertThat(cfg.getRequestTimeout()).isEqualTo(2_500);
        assertThat(cfg.toString()).isEqualTo("AbEthConfiguration{station=5, requestTimeout=2500}");
    }

    @Test
    void transportsAreTheDeclaredOnes() {
        AbEthDriver driver = new AbEthDriver();
        assertThat(driver.getDefaultTransportCode()).contains("tcp");
        assertThat(driver.getSupportedTransportCodes()).isEqualTo(List.of("tcp", "test"));
        assertThat(driver.defaultPorts("tcp")).isEqualTo(Set.of(AbEthDriver.AB_ETH_PORT));
        assertThat(driver.defaultPorts("udp")).isEmpty();
        assertThat(AbEthTransports.configurationClass("tcp")).isEqualTo(AbEthTcpTransportConfiguration.class);
        assertThat(AbEthTransports.configurationClass("udp")).isNull();
    }
}
