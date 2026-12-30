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
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.PlcConnectionFactory;
import org.apache.plc4x.java.api.messages.PlcReadRequest;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.mock.connection.MockConnection;
import org.apache.plc4x.java.mock.connection.MockDevice;
import org.apache.plc4x.java.spi.drivers.messages.items.DefaultPlcResponseItem;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

import java.time.Instant;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;

import static org.assertj.core.api.Assertions.assertThat;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * A read of a whole entity has to look at the response code of every tag: only tags the device
 * answered OK are filled and cached, and the others are reported in one exception.
 * {@code readAllFields} used to cache every tag as fetched before looking at its response code,
 * and failed at the first rejected tag with "Unexpected error during processing".
 */
class RejectedReadTest {

    private static final String ACCEPTED_FQN = TwoTagEntity.class.getName() + ".accepted";
    private static final String REJECTED_FQN = TwoTagEntity.class.getName() + ".rejected";

    @Test
    void readOfARejectedTagThrows() throws Exception {
        PlcEntityManager entityManager = new PlcEntityManager(driverManager("mock:read-rejected-single"));

        OPMException exception = assertThrows(OPMException.class,
            () -> entityManager.read(OneTagEntity.class, "mock:read-rejected-single"));

        assertThat(exception.getMessage())
            .isEqualTo("Unable to read specified tag '" + OneTagEntity.class.getName()
                + ".rejected', response code was 'NOT_FOUND'");
    }

    /**
     * The accepted tag is filled and cached all the same; only the rejected one is reported.
     */
    @Test
    void acceptedTagIsFilledAndCachedAndOnlyTheRejectedOneIsReported() throws Exception {
        DefaultPlcDriverManager driverManager = driverManager("mock:read-rejected-mixed");
        Map<String, Instant> lastFetched = new HashMap<>();
        TwoTagEntity entity = new TwoTagEntity() {};

        OPMException exception = assertThrows(OPMException.class,
            () -> PlcEntityInterceptor.readAllFields(entity, driverManager,
                "mock:read-rejected-mixed", new SimpleAliasRegistry(), lastFetched));

        assertThat(exception.getMessage())
            .contains(REJECTED_FQN)
            .contains("NOT_FOUND")
            .doesNotContain(ACCEPTED_FQN);
        assertThat(lastFetched).containsOnlyKeys(ACCEPTED_FQN);
        assertThat(entity.accepted).isEqualTo("from the device");
        assertThat(entity.rejected).isEqualTo("unchanged");
    }

    /**
     * A requested tag without a response code was not answered by the device.
     */
    @Test
    void tagMissingFromTheResponseIsReported() throws Exception {
        PlcConnectionFactory connectionFactory = mock(PlcConnectionFactory.class);
        PlcConnection connection = mock(PlcConnection.class);
        PlcReadRequest.Builder builder = mock(PlcReadRequest.Builder.class, Mockito.RETURNS_SELF);
        PlcReadRequest request = mock(PlcReadRequest.class);
        PlcReadResponse response = mock(PlcReadResponse.class);
        when(connectionFactory.getConnection(anyString())).thenReturn(connection);
        when(connection.readRequestBuilder()).thenReturn(builder);
        when(builder.build()).thenReturn(request);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of(ACCEPTED_FQN, REJECTED_FQN)));
        when(response.getTagNames()).thenReturn(List.of(ACCEPTED_FQN));
        when(response.getResponseCode(ACCEPTED_FQN)).thenReturn(PlcResponseCode.OK);
        when(response.getString(ACCEPTED_FQN)).thenReturn("from the device");
        doReturn(CompletableFuture.completedFuture(response)).when(request).execute();
        Map<String, Instant> lastFetched = new HashMap<>();

        OPMException exception = assertThrows(OPMException.class,
            () -> PlcEntityInterceptor.readAllFields(new TwoTagEntity() {}, connectionFactory,
                "mock:read-missing", new SimpleAliasRegistry(), lastFetched));

        assertThat(exception.getMessage())
            .isEqualTo("Unable to read specified tag '" + REJECTED_FQN + "', the response has no response code for it");
        assertThat(lastFetched).containsOnlyKeys(ACCEPTED_FQN);
    }

    private static DefaultPlcDriverManager driverManager(String address) throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection(address);
        MockDevice mockDevice = Mockito.mock(MockDevice.class);
        when(mockDevice.read("accepted"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.OK, new PlcSTRING("from the device")));
        when(mockDevice.read("rejected"))
            .thenReturn(new DefaultPlcResponseItem<>(PlcResponseCode.NOT_FOUND, null));
        connection.setDevice(mockDevice);
        return driverManager;
    }

    @PlcEntity
    public static class OneTagEntity {

        @PlcTag("rejected")
        private String rejected;

        public OneTagEntity() {
            // For OPM
        }
    }

    @PlcEntity
    public static class TwoTagEntity {

        @PlcTag("accepted")
        String accepted = "unchanged";

        @PlcTag("rejected")
        String rejected = "unchanged";

        public TwoTagEntity() {
            // For OPM
        }
    }
}
