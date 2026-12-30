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
package org.apache.plc4x.java.modbus;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.modbus.ascii.ModbusAsciiDriver;
import org.apache.plc4x.java.modbus.ascii.config.ModbusAsciiConfiguration;
import org.apache.plc4x.java.modbus.ascii.config.ModbusAsciiTransports;
import org.apache.plc4x.java.modbus.rtu.ModbusRtuDriver;
import org.apache.plc4x.java.modbus.rtu.config.ModbusRtuConfiguration;
import org.apache.plc4x.java.modbus.rtu.config.ModbusRtuTransports;
import org.apache.plc4x.java.modbus.tcp.ModbusTcpDriver;
import org.apache.plc4x.java.modbus.tcp.config.ModbusTcpConfiguration;
import org.apache.plc4x.java.modbus.tcp.config.ModbusTcpTransports;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The configuration generated from {@code modbus.options} refuses what the specification forbids and takes what it allows, as
 * PLC4Go's generated parser does. The cases come from the generated declarations, so an option added to the
 * specification is covered without a change here.
 */
class ModbusSpecifiedOptionsTest {

    @Test
    void modbusTcpConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(ModbusTcpConfiguration.class);
    }

    @Test
    void theTransportsOfModbusTcpRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(ModbusTcpTransports.supportedTransportCodes(), ModbusTcpTransports::configurationClass),
            "no transport declares options of its own");
    }

    @Test
    void modbusRtuConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(ModbusRtuConfiguration.class);
    }

    @Test
    void theTransportsOfModbusRtuRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(ModbusRtuTransports.supportedTransportCodes(), ModbusRtuTransports::configurationClass),
            "no transport declares options of its own");
    }

    @Test
    void modbusAsciiConfigurationRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(ModbusAsciiConfiguration.class);
    }

    @Test
    void theTransportsOfModbusAsciiRefuseWhatTheSpecificationForbids() {
        assertEquals(0, SpecifiedOptionsTester.assertTransportsEnforced(ModbusAsciiTransports.supportedTransportCodes(), ModbusAsciiTransports::configurationClass),
            "no transport declares options of its own");
    }

    // The connection fails with the option, the value and what is allowed, before any transport is created: the
    // address names a port nothing listens on.
    @Test
    void aConnectionWithAValueTheSpecificationForbidsFails() {
        assertEquals("Option 'default-unit-identifier' must be a whole number from 0 to 255, but was '256'",
            assertThrows(PlcConnectionException.class, () -> new ModbusTcpDriver().getConnection("modbus-tcp://127.0.0.1:1?default-unit-identifier=256")).getMessage());
        assertEquals("Option 'single-coil-write' must be true or false, but was 'yes'",
            assertThrows(PlcConnectionException.class, () -> new ModbusRtuDriver().getConnection("modbus-rtu:tcp://127.0.0.1:1?single-coil-write=yes")).getMessage());
        assertEquals("Option 'request-timeout-ms' must be a whole number from 1 to 2147483647, but was '0'",
            assertThrows(PlcConnectionException.class, () -> new ModbusAsciiDriver().getConnection("modbus-ascii:tcp://127.0.0.1:1?request-timeout-ms=0")).getMessage());
    }
}
