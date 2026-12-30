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
package org.apache.plc4x.java.modbus.types;

import org.apache.plc4x.java.modbus.ascii.config.ModbusAsciiConfiguration;
import org.apache.plc4x.java.modbus.rtu.config.ModbusRtuConfiguration;
import org.apache.plc4x.java.modbus.tcp.config.ModbusTcpConfiguration;
import org.junit.jupiter.api.Test;

import java.util.Arrays;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

class ModbusByteOrderTest {

    @Test
    void testEnumValues() {
        ModbusByteOrder[] values = ModbusByteOrder.values();
        assertEquals(4, values.length);
        assertNotNull(ModbusByteOrder.valueOf("BIG_ENDIAN"));
        assertNotNull(ModbusByteOrder.valueOf("LITTLE_ENDIAN"));
        assertNotNull(ModbusByteOrder.valueOf("BIG_ENDIAN_BYTE_SWAP"));
        assertNotNull(ModbusByteOrder.valueOf("LITTLE_ENDIAN_BYTE_SWAP"));
    }

    // ModbusByteOrder is hand-written, the values of default-payload-byte-order come from modbus.options: a value
    // one has and the other lacks would be documented and refused, or accepted and undocumented.
    @Test
    void hasExactlyTheValuesTheOptionsSpecificationAllows() {
        List<String> names = Arrays.stream(ModbusByteOrder.values()).map(Enum::name).toList();
        assertEquals(ModbusTcpConfiguration.DEFAULT_PAYLOAD_BYTE_ORDER_VALUES, names);
        assertEquals(ModbusRtuConfiguration.DEFAULT_PAYLOAD_BYTE_ORDER_VALUES, names);
        assertEquals(ModbusAsciiConfiguration.DEFAULT_PAYLOAD_BYTE_ORDER_VALUES, names);
    }
}
