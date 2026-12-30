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
package org.apache.plc4x.java.opm;

import org.apache.plc4x.java.DefaultPlcDriverManager;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.mock.connection.MockConnection;
import org.apache.plc4x.java.mock.connection.MockDevice;
import org.apache.plc4x.java.spi.drivers.messages.items.DefaultPlcResponseItem;
import org.apache.plc4x.java.spi.values.PlcLREAL;
import org.apache.plc4x.java.spi.values.PlcREAL;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.Mockito.when;

/**
 * An entity field of primitive {@code float} or {@code double} has to be filled like its boxed
 * counterpart - see GH-2966. Both used to end in a ClassCastException, as the primitive types
 * fell through to the fallback that compares the field type with the class of the response object.
 */
class PrimitiveFloatingPointFieldTest {

    @Test
    void primitiveFloatFieldIsFilled() throws Exception {
        assertEquals(1.25f, entityManager().read(FloatEntity.class, "mock:floating").getValue());
    }

    @Test
    void primitiveDoubleFieldIsFilled() throws Exception {
        assertEquals(-2.5d, entityManager().read(DoubleEntity.class, "mock:floating").getValue());
    }

    private static PlcEntityManager entityManager() throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection("mock:floating");
        MockDevice mockDevice = Mockito.mock(MockDevice.class);
        when(mockDevice.read("real")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcREAL(1.25f)));
        when(mockDevice.read("lreal")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcLREAL(-2.5d)));
        connection.setDevice(mockDevice);
        return new PlcEntityManager(driverManager);
    }

    @PlcEntity
    public static class FloatEntity {

        @PlcTag("real")
        private float value;

        public FloatEntity() {
            // For OPM
        }

        public float getValue() {
            return value;
        }
    }

    @PlcEntity
    public static class DoubleEntity {

        @PlcTag("lreal")
        private double value;

        public DoubleEntity() {
            // For OPM
        }

        public double getValue() {
            return value;
        }
    }
}
