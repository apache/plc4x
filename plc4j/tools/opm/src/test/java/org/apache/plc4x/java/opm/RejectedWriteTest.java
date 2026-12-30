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
import org.apache.plc4x.java.api.messages.PlcWriteRequest;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.mock.connection.MockConnection;
import org.apache.plc4x.java.mock.connection.MockDevice;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcWriteResponse;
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
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * A write of a whole entity has to fail when the device rejects a tag - see GH-2967.
 * {@code PlcEntityManager.write()} and {@code merge()} used to return normally and mark every
 * tag as written, whatever the response code.
 */
class RejectedWriteTest {

    private static final String ACCEPTED_FQN = TwoTagEntity.class.getName() + ".accepted";
    private static final String REJECTED_FQN = TwoTagEntity.class.getName() + ".rejected";

    @Test
    void writeOfARejectedTagThrows() throws Exception {
        PlcEntityManager entityManager = entityManager("mock:rejected-single");
        OneTagEntity entity = new OneTagEntity();

        OPMException exception = assertThrows(OPMException.class,
            () -> entityManager.write(OneTagEntity.class, "mock:rejected-single", entity));

        assertThat(exception.getMessage())
            .contains(OneTagEntity.class.getName() + ".rejected")
            .contains("INVALID_ADDRESS")
            .doesNotContain("Unexpected error during processing");
    }

    @Test
    void mergeOfARejectedTagThrows() throws Exception {
        PlcEntityManager entityManager = entityManager("mock:rejected-merge");
        OneTagEntity entity = new OneTagEntity();

        OPMException exception = assertThrows(OPMException.class,
            () -> entityManager.merge(OneTagEntity.class, "mock:rejected-merge", entity));

        assertThat(exception.getMessage()).contains(OneTagEntity.class.getName() + ".rejected");
    }

    /**
     * The accepted tag is written and cached all the same; only the rejected one is reported.
     */
    @Test
    void acceptedTagIsCachedAndOnlyTheRejectedOneIsReported() throws Exception {
        DefaultPlcDriverManager driverManager = driverManager("mock:rejected-mixed");
        Map<String, Instant> lastWritten = new HashMap<>();

        OPMException exception = assertThrows(OPMException.class,
            () -> PlcEntityInterceptor.writeAllFields(new TwoTagEntity() {}, driverManager,
                "mock:rejected-mixed", new SimpleAliasRegistry(), lastWritten));

        assertThat(exception.getMessage())
            .contains(REJECTED_FQN)
            .contains("INVALID_ADDRESS")
            .doesNotContain(ACCEPTED_FQN);
        assertThat(lastWritten).containsOnlyKeys(ACCEPTED_FQN);
    }

    /**
     * A requested tag without a response code was not confirmed by the device.
     */
    @Test
    void tagMissingFromTheResponseIsReported() throws Exception {
        PlcConnectionFactory connectionFactory = mock(PlcConnectionFactory.class);
        PlcConnection connection = mock(PlcConnection.class);
        PlcWriteRequest.Builder builder = mock(PlcWriteRequest.Builder.class, Mockito.RETURNS_SELF);
        PlcWriteRequest request = mock(PlcWriteRequest.class);
        when(connectionFactory.getConnection(anyString())).thenReturn(connection);
        when(connection.writeRequestBuilder()).thenReturn(builder);
        when(builder.build()).thenReturn(request);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of(ACCEPTED_FQN, REJECTED_FQN)));
        doReturn(CompletableFuture.completedFuture(
            new DefaultPlcWriteResponse(request, Map.of(ACCEPTED_FQN, PlcResponseCode.OK))))
            .when(request).execute();
        Map<String, Instant> lastWritten = new HashMap<>();

        OPMException exception = assertThrows(OPMException.class,
            () -> PlcEntityInterceptor.writeAllFields(new TwoTagEntity() {}, connectionFactory,
                "mock:missing", new SimpleAliasRegistry(), lastWritten));

        assertThat(exception.getMessage())
            .contains(REJECTED_FQN)
            .doesNotContain(ACCEPTED_FQN);
        assertThat(lastWritten).containsOnlyKeys(ACCEPTED_FQN);
    }

    private static PlcEntityManager entityManager(String address) throws Exception {
        return new PlcEntityManager(driverManager(address));
    }

    private static DefaultPlcDriverManager driverManager(String address) throws Exception {
        DefaultPlcDriverManager driverManager = new DefaultPlcDriverManager();
        MockConnection connection = (MockConnection) driverManager.getConnection(address);
        MockDevice mockDevice = Mockito.mock(MockDevice.class);
        when(mockDevice.write(eq("accepted"), any())).thenReturn(PlcResponseCode.OK);
        when(mockDevice.write(eq("rejected"), any())).thenReturn(PlcResponseCode.INVALID_ADDRESS);
        connection.setDevice(mockDevice);
        return driverManager;
    }

    @PlcEntity
    public static class OneTagEntity {

        @PlcTag("rejected")
        private String rejected = "value";

        public OneTagEntity() {
            // For OPM
        }
    }

    @PlcEntity
    public static class TwoTagEntity {

        @PlcTag("accepted")
        private String accepted = "first";

        @PlcTag("rejected")
        private String rejected = "second";

        public TwoTagEntity() {
            // For OPM
        }
    }
}
