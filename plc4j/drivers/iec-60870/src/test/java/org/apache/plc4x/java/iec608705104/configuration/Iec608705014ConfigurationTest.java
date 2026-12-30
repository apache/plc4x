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
package org.apache.plc4x.java.iec608705104.configuration;

import org.apache.plc4x.java.iec608705104.configuration.Iec608705014Configuration;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

class Iec608705014ConfigurationTest {

    @Test
    void requestTimeoutRoundTrips() {
        Iec608705014Configuration cfg = new Iec608705014Configuration();
        cfg.setRequestTimeout(7500);
        assertEquals(7500, cfg.getRequestTimeout());
    }

    @Test
    void theConstructorGivesTheDefaultsToo() {
        // The class generated from iec-60870-5-104.options initialises its fields with the defaults of
        // the specification, which the @IntDefaultValue annotations repeat for the configuration factory.
        Iec608705014Configuration cfg = new Iec608705014Configuration();
        assertEquals(4000, cfg.getRequestTimeout());
        assertEquals(8, cfg.getAckThreshold());
    }

    @Test
    void aConnectionStringSetsEveryOption() {
        Iec608705014Configuration cfg = new org.apache.plc4x.java.spi.config.ConfigurationFactory()
            .createConfiguration(Iec608705014Configuration.class, "request-timeout-ms=1500&ack-threshold=4");
        assertEquals(1500, cfg.getRequestTimeout());
        assertEquals(4, cfg.getAckThreshold());
    }

    @Test
    void ackThresholdDefaultsToTheWindowTheStandardRecommends() {
        Iec608705014Configuration cfg = new org.apache.plc4x.java.spi.config.ConfigurationFactory()
            .createConfiguration(Iec608705014Configuration.class, "");
        assertEquals(8, cfg.getAckThreshold());
        assertEquals(4000, cfg.getRequestTimeout());
    }

}
