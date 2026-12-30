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

import org.apache.commons.lang3.reflect.FieldUtils;
import org.apache.plc4x.java.DefaultPlcDriverManager;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.mock.connection.MockConnection;
import org.apache.plc4x.java.mock.connection.MockDevice;
import org.apache.plc4x.java.spi.drivers.messages.items.DefaultPlcResponseItem;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

import java.time.Instant;
import java.util.Map;

import static org.assertj.core.api.Assertions.assertThat;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The getter and the setter of a connected entity have to fill the cache under the key it is
 * looked up with, the tag's fully qualified name. They used to store the plain field name, so a
 * second get within the cache duration read the device again.
 */
class GetterCacheTest {

    private static final String FQN = CachedEntity.class.getName() + ".value";

    private MockDevice mockDevice;

    private PlcEntityManager entityManager;

    @BeforeEach
    void setUp() throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection("mock:getter-cache");
        mockDevice = Mockito.mock(MockDevice.class);
        connection.setDevice(mockDevice);
        entityManager = new PlcEntityManager(driverManager);
    }

    @Test
    void secondGetWithinTheCacheDurationDoesNotReadTheDevice() throws Exception {
        when(mockDevice.read("value"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("first")))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("second")));
        CachedEntity entity = entityManager.connect(CachedEntity.class, "mock:getter-cache");
        // Let the getter fetch the value itself instead of finding the one connect() fetched.
        lastFetched(entity).clear();

        assertThat(entity.getValue()).isEqualTo("second");
        assertThat(entity.getValue()).isEqualTo("second");

        verify(mockDevice, times(2)).read("value");
        assertThat(lastFetched(entity)).containsOnlyKeys(FQN);
    }

    @Test
    void getAfterASetWithinTheCacheDurationDoesNotReadTheDevice() throws Exception {
        when(mockDevice.read("value"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("first")));
        when(mockDevice.write(eq("value"), any())).thenReturn(PlcResponseCode.OK);
        CachedEntity entity = entityManager.connect(CachedEntity.class, "mock:getter-cache");
        lastFetched(entity).clear();

        entity.setValue("written");

        assertThat(entity.getValue()).isEqualTo("written");
        verify(mockDevice, times(1)).read("value");
        assertThat(lastFetched(entity)).containsOnlyKeys(FQN);
    }

    @Test
    void aRejectedReadIsNotCached() throws Exception {
        when(mockDevice.read("value"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("first")))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.NOT_FOUND, null))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("third")));
        CachedEntity entity = entityManager.connect(CachedEntity.class, "mock:getter-cache");
        lastFetched(entity).clear();

        assertThrows(OPMException.class, entity::getValue);

        assertThat(lastFetched(entity)).isEmpty();
        assertThat(entity.getValue()).isEqualTo("third");
    }

    @Test
    void aRejectedWriteIsNotCached() throws Exception {
        when(mockDevice.read("value"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("first")))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("from the device")));
        when(mockDevice.write(eq("value"), any())).thenReturn(PlcResponseCode.ACCESS_DENIED);
        CachedEntity entity = entityManager.connect(CachedEntity.class, "mock:getter-cache");
        lastFetched(entity).clear();

        assertThrows(OPMException.class, () -> entity.setValue("written"));

        assertThat(lastFetched(entity)).isEmpty();
        assertThat(entity.getValue()).isEqualTo("from the device");
    }

    @SuppressWarnings("unchecked")
    private static Map<String, Instant> lastFetched(Object entity) throws IllegalAccessException {
        return (Map<String, Instant>) FieldUtils.readDeclaredField(entity, PlcEntityManager.LAST_FETCHED, true);
    }

    @PlcEntity
    public static class CachedEntity {

        @PlcTag(value = "value", cacheDurationMillis = 60_000)
        private String value;

        public CachedEntity() {
            // For OPM
        }

        public String getValue() {
            return value;
        }

        public void setValue(String value) {
            this.value = value;
        }
    }
}
