/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.ads.configuration;

import org.apache.plc4x.java.ads.AdsPlcDriver;
import org.apache.plc4x.java.ads.readwrite.AmsNetId;
import org.apache.plc4x.java.ads.readwrite.Constants;
import org.apache.plc4x.java.api.metadata.Option;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

class AdsConfigurationTest {

    @Test
    void gettersAndSetters() {
        AdsConfiguration cfg = new AdsConfiguration();
        AmsNetId target = AdsConfiguration.amsNetIdOf("1.2.3.4.5.6");
        AmsNetId source = AdsConfiguration.amsNetIdOf("7.8.9.10.11.12");
        cfg.setTargetAmsNetId(target);
        cfg.setTargetAmsPort(851);
        cfg.setSourceAmsNetId(source);
        cfg.setSourceAmsPort(852);
        cfg.setTimeoutRequest(1234);
        cfg.setLoadSymbolAndDataTypeTables(false);
        cfg.setMaxDataTypeTableDepth(64);

        assertEquals(target, cfg.getTargetAmsNetId());
        assertEquals(851, cfg.getTargetAmsPort());
        assertEquals(source, cfg.getSourceAmsNetId());
        assertEquals(852, cfg.getSourceAmsPort());
        assertEquals(1234, cfg.getTimeoutRequest());
        assertFalse(cfg.isLoadSymbolAndDataTypeTables());
        assertEquals(64, cfg.getMaxDataTypeTableDepth());
        assertTrue(cfg.toString().contains("targetAmsPort=851"));
    }

    /** The parameters AdsConfiguration insists on, so a test can vary only what it cares about. */
    private static final String REQUIRED_PARAMS =
        "target-ams-net-id=1.2.3.4.5.6&target-ams-port=851"
            + "&source-ams-net-id=7.8.9.10.11.12&source-ams-port=852";

    /**
     * The depth budget is handed straight to the table parser, and the parser rejects an entry once
     * the budget is spent. A default that failed to resolve would therefore arrive as 0 and reject
     * the very first entry of every upload - so the default is pinned here rather than assumed.
     */
    @Test
    void maxDataTypeTableDepthDefaultsToTwenty() throws Exception {
        AdsConfiguration defaults = new ConfigurationFactory()
            .createConfiguration(AdsConfiguration.class, REQUIRED_PARAMS);

        assertEquals(20, defaults.getMaxDataTypeTableDepth(),
            "an unconfigured connection must get a usable budget, never 0");
    }

    @Test
    void maxDataTypeTableDepthCanBeRaised() throws Exception {
        AdsConfiguration raised = new ConfigurationFactory().createConfiguration(
            AdsConfiguration.class, REQUIRED_PARAMS + "&max-data-type-table-depth=64");

        assertEquals(64, raised.getMaxDataTypeTableDepth(),
            "a device known to need deeper nesting must be accommodated without a patched jar");
    }

    @Test
    void amsNetIdOfParsesValid() {
        AmsNetId id = AdsConfiguration.amsNetIdOf("192.168.0.1.1.1");
        assertNotNull(id);
    }

    @Test
    void amsNetIdOfRejectsInvalid() {
        assertThrows(IllegalArgumentException.class, () -> AdsConfiguration.amsNetIdOf("1.2.3"));
    }

    /** Each octet travels as a uint 8, so one above 255 is refused when the connection string is read, as in plc4go. */
    @Test
    void amsNetIdOfRejectsAnOctetAbove255() {
        assertEquals(255, AdsConfiguration.amsNetIdOf("255.0.0.0.1.1").getOctet1());
        assertThrows(IllegalArgumentException.class, () -> AdsConfiguration.amsNetIdOf("192.168.0.256.1.1"));
        assertThrows(IllegalArgumentException.class, () -> AdsConfiguration.amsNetIdOf("999.1.1.1.1.1"));
        assertThrows(IllegalArgumentException.class, () -> new ConfigurationFactory().createConfiguration(
            AdsConfiguration.class, REQUIRED_PARAMS.replace("1.2.3.4.5.6", "1.2.3.4.5.300")));
    }

    /** The accessors of the hand-written class keep working beside the generated getRequestTimeout(). */
    @Test
    @SuppressWarnings("deprecation")
    void theOldRequestTimeoutAccessorsAreTheGeneratedOnes() {
        AdsConfiguration cfg = new ConfigurationFactory().createConfiguration(AdsConfiguration.class,
            REQUIRED_PARAMS + "&request-timeout-ms=2500");
        assertEquals(2500, cfg.getRequestTimeout());
        assertEquals(2500, cfg.getTimeoutRequest());
        cfg.setTimeoutRequest(700);
        assertEquals(700, cfg.getRequestTimeout());
    }

    @Test
    void theDefaultsAndToStringAreThoseOfTheSpecification() {
        AdsConfiguration cfg = new ConfigurationFactory().createConfiguration(AdsConfiguration.class, REQUIRED_PARAMS);
        assertEquals(4000, cfg.getRequestTimeout());
        assertEquals(20, cfg.getMaxDataTypeTableDepth());
        assertTrue(cfg.isLoadSymbolAndDataTypeTables());
        assertEquals(851, cfg.getTargetAmsPort());
        assertEquals(852, cfg.getSourceAmsPort());
        AmsNetId target = cfg.getTargetAmsNetId();
        assertArrayEquals(new short[]{1, 2, 3, 4, 5, 6}, new short[]{target.getOctet1(), target.getOctet2(),
            target.getOctet3(), target.getOctet4(), target.getOctet5(), target.getOctet6()});
        assertEquals(7, cfg.getSourceAmsNetId().getOctet1());
        assertEquals(12, cfg.getSourceAmsNetId().getOctet6());
        assertTrue(cfg.toString().startsWith("AdsConfiguration{targetAmsNetId="), cfg.toString());
        assertTrue(cfg.toString().endsWith(", targetAmsPort=851, sourceAmsNetId=" + cfg.getSourceAmsNetId()
            + ", sourceAmsPort=852, requestTimeout=4000, maxDataTypeTableDepth=20, loadSymbolAndDataTypeTables=true}"),
            cfg.toString());
    }

    /** A configuration created with new, not by the factory, has the declared defaults as well. */
    @Test
    void aNewConfigurationHasTheDefaults() {
        AdsConfiguration cfg = new AdsConfiguration();
        assertEquals(4000, cfg.getRequestTimeout());
        assertEquals(20, cfg.getMaxDataTypeTableDepth());
        assertTrue(cfg.isLoadSymbolAndDataTypeTables());
    }

    @Test
    void everyAmsOptionIsRequired() {
        IllegalArgumentException missing = assertThrows(IllegalArgumentException.class,
            () -> new ConfigurationFactory().createConfiguration(AdsConfiguration.class, "request-timeout-ms=1000"));
        for (String name : List.of("target-ams-net-id", "target-ams-port", "source-ams-net-id", "source-ams-port")) {
            assertTrue(missing.getMessage().contains(name), missing.getMessage());
        }
    }

    /** The option metadata, from which the website table is generated, lists the options in the file's order. */
    @Test
    void theDriverDescribesTheSevenOptionsOfTheSpecification() {
        List<String> keys = new AdsPlcDriver().getMetadata().getProtocolConfigurationOptionMetadata().orElseThrow()
            .getOptions().stream().map(Option::getKey).toList();
        assertEquals(List.of("target-ams-net-id", "target-ams-port", "source-ams-net-id", "source-ams-port",
            "request-timeout-ms", "max-data-type-table-depth", "load-symbol-and-data-type-tables"), keys);
    }

    @Test
    void theDriverSpeaksTcpOnPort48898() {
        assertEquals(Optional.of("tcp"), AdsTransports.defaultTransportCode());
        assertEquals(List.of("tcp", "test"), AdsTransports.supportedTransportCodes());
        assertEquals(Set.of(48898), AdsTransports.defaultPorts("tcp"));
        assertEquals(Set.of(), AdsTransports.defaultPorts("udp"));
        assertEquals(AdsTcpTransportConfiguration.class, AdsTransports.configurationClass("tcp"));
        assertNull(AdsTransports.configurationClass("udp"));
        assertEquals(Constants.ADSTCPDEFAULTPORT, new AdsTcpTransportConfiguration().getDefaultPort());
    }

    @Test
    void converter() {
        AdsConfiguration.AmsNetIdConverter converter = new AdsConfiguration.AmsNetIdConverter();
        assertEquals(AmsNetId.class, converter.getType());
        assertNotNull(converter.convert("1.2.3.4.5.6"));
    }
}
