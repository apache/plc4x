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
package org.apache.plc4x.java.utils.testutils.options;

import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Required;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.annotations.defaults.BooleanDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.StringDefaultValue;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

class SpecifiedOptionsTesterTest {

    enum Mode {FAST, SAFE, Mixed}

    public static class EveryType implements Configuration {
        @ConfigurationParameter("timeout-ms")
        @IntDefaultValue(10)
        @Specified(min = 1)
        int timeout;

        @ConfigurationParameter("offset")
        @Specified(min = -100, max = 100)
        int offset;

        @ConfigurationParameter("counter")
        @Specified
        long counter;

        @ConfigurationParameter("big")
        @Specified(min = 0, max = 4294967295L)
        long big;

        @ConfigurationParameter("scale")
        @Specified
        double scale;

        @ConfigurationParameter("enabled")
        @BooleanDefaultValue(true)
        @Specified
        boolean enabled;

        @ConfigurationParameter("level")
        @StringDefaultValue("low")
        @Specified(values = {"low", "HIGH"})
        String level;

        @ConfigurationParameter("mode")
        @Specified(values = {"FAST", "Mixed"})
        Mode mode;

        @ConfigurationParameter("name")
        @Secret
        @Specified
        String name;

        @ConfigurationParameter("host")
        @Required
        @Specified
        String host;

        @ConfigurationParameter("path")
        @Specified
        File path;

        // Not an option.
        static final String CONSTANT = "x";
    }

    public static class Unmarked implements Configuration {
        @ConfigurationParameter("plain")
        int plain;
    }

    public static class Transport implements Configuration {
        @ConfigurationParameter("rack")
        @Specified(min = 0, max = 7)
        int rack;
    }

    @Test
    void checksEveryTypeOfOption() {
        SpecifiedOptionsTester.assertEnforced(EveryType.class, "", "host=plc");
    }

    @Test
    void checksTheOptionsOfATransportUnderItsPrefix() {
        SpecifiedOptionsTester.assertEnforced(Transport.class, "cotp", "");
        SpecifiedOptionsTester.assertEnforced(Transport.class, "cotp.", "");
    }

    @Test
    void checksTheTransportsThatDeclareOptions() {
        assertEquals(1, SpecifiedOptionsTester.assertTransportsEnforced(List.of("tcp", "cotp", "test"),
            code -> code.equals("cotp") ? Transport.class : code.equals("tcp") ? Configuration.class : null));
    }

    @Test
    void refusesAnOptionWithoutItsDeclaration() {
        AssertionError error = assertThrows(AssertionError.class,
            () -> SpecifiedOptionsTester.assertEnforced(Unmarked.class));
        assertTrue(error.getMessage().contains("Unmarked.plain"), error.getMessage());
    }

    @Test
    void refusesAClassWithoutOptions() {
        assertThrows(AssertionError.class, () -> SpecifiedOptionsTester.assertEnforced(Configuration.class));
    }
}
