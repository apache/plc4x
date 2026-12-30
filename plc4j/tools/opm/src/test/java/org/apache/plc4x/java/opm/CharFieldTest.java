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
import org.apache.plc4x.java.spi.values.PlcCHAR;
import org.apache.plc4x.java.spi.values.PlcList;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.apache.plc4x.java.spi.values.PlcWCHAR;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

import java.util.List;

import static org.assertj.core.api.Assertions.assertThat;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.Mockito.when;

/**
 * An entity field of type {@code char} or {@code Character} takes a value of exactly one
 * character. PlcCHAR and PlcWCHAR hand their value out as a one-character String, and getTyped
 * had no char accessor, so both field types failed with a ClassCastException. A value of any
 * other length is not cut or padded: the read fails with an OPMException naming the tag.
 */
class CharFieldTest {

    @Test
    void charFieldsAreFilled() throws Exception {
        CharEntity entity = entityManager("mock:chars").read(CharEntity.class, "mock:chars");

        assertThat(entity.primitive).isEqualTo('A');
        assertThat(entity.boxed).isEqualTo('\u20ac');
        assertThat(entity.fromString).isEqualTo('x');
        assertThat(entity.array).containsExactly('a', 'b');
        assertThat(entity.list).containsExactly('a', 'b');
    }

    @Test
    void getterOfAConnectedEntityReturnsTheChar() throws Exception {
        CharEntity entity = entityManager("mock:chars-getter").connect(CharEntity.class, "mock:chars-getter");

        assertThat(entity.getPrimitive()).isEqualTo('A');
        assertThat(entity.getBoxed()).isEqualTo('\u20ac');
    }

    @Test
    void aLongerStringIsRejected() throws Exception {
        OPMException exception = assertThrows(OPMException.class,
            () -> entityManager("mock:chars-long").read(LongEntity.class, "mock:chars-long"));

        assertThat(exception.getMessage()).isEqualTo("Unable to assign tag '" + LongEntity.class.getName()
            + ".value': the value 'AB' has 2 characters, a char takes exactly one");
    }

    @Test
    void anEmptyStringIsRejected() throws Exception {
        OPMException exception = assertThrows(OPMException.class,
            () -> entityManager("mock:chars-empty").read(EmptyEntity.class, "mock:chars-empty"));

        assertThat(exception.getMessage()).isEqualTo("Unable to assign tag '" + EmptyEntity.class.getName()
            + ".value': the value '' has 0 characters, a char takes exactly one");
    }

    @Test
    void aLongerStringIsRejectedByTheGetter() throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection("mock:chars-getter-long");
        MockDevice mockDevice = Mockito.mock(MockDevice.class);
        when(mockDevice.read("long"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("A")))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("AB")));
        connection.setDevice(mockDevice);
        LongEntity entity = new PlcEntityManager(driverManager).connect(LongEntity.class, "mock:chars-getter-long");

        OPMException exception = assertThrows(OPMException.class, entity::getValue);

        assertThat(exception.getMessage()).isEqualTo("Unable to return response of tag '" + LongEntity.class.getName()
            + ".value' as suitable type: the value 'AB' has 2 characters, a char takes exactly one");
    }

    private static PlcEntityManager entityManager(String address) throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection(address);
        MockDevice mockDevice = Mockito.mock(MockDevice.class);
        when(mockDevice.read("char")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcCHAR('A')));
        when(mockDevice.read("wchar")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcWCHAR('\u20ac')));
        when(mockDevice.read("string")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("x")));
        when(mockDevice.read("chars")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK,
            new PlcList(List.of(new PlcCHAR('a'), new PlcCHAR('b')))));
        when(mockDevice.read("long")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("AB")));
        when(mockDevice.read("empty")).thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("")));
        connection.setDevice(mockDevice);
        return new PlcEntityManager(driverManager);
    }

    @PlcEntity
    public static class CharEntity {

        @PlcTag("char")
        char primitive;

        @PlcTag("wchar")
        Character boxed;

        @PlcTag("string")
        char fromString;

        @PlcTag("chars")
        char[] array;

        @PlcTag("chars")
        List<Character> list;

        public CharEntity() {
            // For OPM
        }

        public char getPrimitive() {
            return primitive;
        }

        public Character getBoxed() {
            return boxed;
        }
    }

    @PlcEntity
    public static class LongEntity {

        @PlcTag("long")
        char value;

        public LongEntity() {
            // For OPM
        }

        public char getValue() {
            return value;
        }
    }

    @PlcEntity
    public static class EmptyEntity {

        @PlcTag("empty")
        Character value;

        public EmptyEntity() {
            // For OPM
        }
    }
}
