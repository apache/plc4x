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
package org.apache.plc4x.java.spi.drivers;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Required;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;
import org.apache.plc4x.java.spi.transports.api.Transport;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.transports.api.config.TransportConfiguration;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * {@link DriverBase#configureTransport} runs with the driver's configuration read and before the
 * transport instance is created, which for COTP is when the connection request goes out.
 */
class DriverBaseConfigureTransportTest {

    public static class DriverConfig implements Configuration {
        @ConfigurationParameter("size")
        @IntDefaultValue(1)
        public int size;
    }

    public static class RequiredDriverConfig implements Configuration {
        @Required
        @ConfigurationParameter("needed")
        public String needed;
    }

    /** An option generated from an options specification, as every one is marked. */
    public static class SpecifiedDriverConfig implements Configuration {
        @ConfigurationParameter("timeout-ms")
        @IntDefaultValue(10)
        @Specified(min = 1)
        public int timeout;
    }

    public static class StubTransportConfiguration implements TransportConfiguration {
        @ConfigurationParameter("given")
        @IntDefaultValue(0)
        @Specified(min = 0, max = 100)
        public int given;

        /** Set by the driver, not from the connection string. */
        public int derived;
    }

    /** Records the transport configuration it is created with, then fails: nothing connects. */
    static final class StubTransport implements Transport<StubTransportConfiguration> {
        final List<StubTransportConfiguration> created = new ArrayList<>();

        @Override public String getTransportCode() { return "stub"; }
        @Override public String getTransportName() { return "Stub"; }
        @Override public Class<StubTransportConfiguration> getTransportConfigType() { return StubTransportConfiguration.class; }

        @Override
        public TransportInstance<StubTransportConfiguration> createTransportInstance(
                String transportUrl, TransportConfiguration configuration, AuditLog auditLog) throws TransportException {
            created.add((StubTransportConfiguration) configuration);
            throw new TransportException("stub transport does not connect");
        }
    }

    static class StubDriver extends DriverBase {
        private final Class<? extends Configuration> configurationClass;

        StubDriver(Class<? extends Configuration> configurationClass, StubTransport transport) {
            this.configurationClass = configurationClass;
            setTransportManager(code -> Optional.of(transport));
        }

        @Override public String getProtocolCode() { return "drv"; }
        @Override public String getProtocolName() { return "Driver"; }
        @Override public Optional<String> getDefaultTransportCode() { return Optional.of("stub"); }
        @Override public List<String> getSupportedTransportCodes() { return List.of("stub"); }
        @Override protected Class<? extends Configuration> getConfigurationClass() { return configurationClass; }
        @Override protected ConnectionBase<?> getConnection(Configuration c, TransportInstance<?> t, AuditLog a) {
            throw new UnsupportedOperationException("test stub does not connect");
        }
    }

    /** Derives the transport's value from its own unless the connection string gives one. */
    static final class DerivingDriver extends StubDriver {
        DerivingDriver(StubTransport transport) {
            super(DriverConfig.class, transport);
        }

        @Override
        protected void configureTransport(Configuration configuration, TransportConfiguration transportConfiguration) {
            StubTransportConfiguration stub = (StubTransportConfiguration) transportConfiguration;
            stub.derived = stub.given != 0 ? stub.given : ((DriverConfig) configuration).size * 2;
        }
    }

    @Test
    void theTransportIsCreatedWithWhatTheDriverDerived() {
        StubTransport transport = new StubTransport();
        assertThrows(PlcConnectionException.class,
            () -> new DerivingDriver(transport).getConnection("drv://host?size=21"));
        assertEquals(1, transport.created.size());
        assertEquals(42, transport.created.get(0).derived);
    }

    @Test
    void aValueGivenForTheTransportReachesTheHook() {
        StubTransport transport = new StubTransport();
        assertThrows(PlcConnectionException.class,
            () -> new DerivingDriver(transport).getConnection("drv://host?size=21&stub.given=7"));
        assertEquals(7, transport.created.get(0).derived);
    }

    @Test
    void byDefaultTheTransportConfigurationIsLeftAsRead() {
        StubTransport transport = new StubTransport();
        assertThrows(PlcConnectionException.class,
            () -> new StubDriver(DriverConfig.class, transport).getConnection("drv://host?size=21"));
        assertEquals(0, transport.created.get(0).derived);
    }

    @Test
    void aDriverConfigurationThatCannotBeReadFailsBeforeTheTransportIsCreated() {
        StubTransport transport = new StubTransport();
        IllegalArgumentException e = assertThrows(IllegalArgumentException.class,
            () -> new StubDriver(RequiredDriverConfig.class, transport).getConnection("drv://host"));
        assertTrue(e.getMessage().contains("needed"), e.getMessage());
        assertTrue(transport.created.isEmpty(), "no transport may be created for a configuration that fails");
    }

    @Test
    void aValueAnOptionDoesNotTakeFailsTheConnectionBeforeTheTransportIsCreated() {
        StubTransport transport = new StubTransport();
        PlcConnectionException e = assertThrows(PlcConnectionException.class,
            () -> new StubDriver(SpecifiedDriverConfig.class, transport).getConnection("drv://host?timeout-ms=0"));
        assertEquals("Option 'timeout-ms' must be a whole number from 1 to 2147483647, but was '0'", e.getMessage());
        assertTrue(transport.created.isEmpty(), "no transport may be created for a configuration that fails");
    }

    @Test
    void aValueATransportOptionDoesNotTakeNamesItWithItsPrefix() {
        StubTransport transport = new StubTransport();
        PlcConnectionException e = assertThrows(PlcConnectionException.class,
            () -> new StubDriver(SpecifiedDriverConfig.class, transport).getConnection("drv://host?stub.given=101"));
        assertEquals("Option 'stub.given' must be a whole number from 0 to 100, but was '101'", e.getMessage());
        assertTrue(transport.created.isEmpty(), "no transport may be created for a configuration that fails");
    }
}
