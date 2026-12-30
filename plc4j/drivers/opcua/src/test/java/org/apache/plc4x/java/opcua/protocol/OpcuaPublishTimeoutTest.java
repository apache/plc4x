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
package org.apache.plc4x.java.opcua.protocol;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import java.time.Duration;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.function.Consumer;
import java.util.function.Predicate;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.opcua.OpcuaConnection;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.context.OpcuaDriverContext;
import org.apache.plc4x.java.opcua.context.OpcuaWire;
import org.apache.plc4x.java.opcua.readwrite.ChunkType;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAPU;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAcknowledgeResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaProtocolLimits;
import org.apache.plc4x.java.opcua.readwrite.PublishRequest;
import org.apache.plc4x.java.opcua.readwrite.PublishResponse;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.Test;

/**
 * The server holds a publish request until it has notifications or a subscription's keep-alive
 * interval is up. A publish request used to get request-timeout-ms as its client-side timeout
 * whatever its timeout hint, so with a publishing interval above about 6 s (a keep-alive above
 * the default 30 s) an idle subscription's request timed out on the client first, and an answer
 * the server sent later found no one waiting for it.
 */
class OpcuaPublishTimeoutTest {

    private static final long REQUEST_TIMEOUT_MS = 100;

    @Test
    void aPublishRequestWaitsForItsTimeoutHintNotTheRequestTimeout() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire);
        OpcuaPublishPool pool = new OpcuaPublishPool(conversation, id -> null);
        PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of("value-1")));
        OpcuaSubscriptionHandle handle = new OpcuaSubscriptionHandle(
            new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class)), conversation, pool, request,
            1L, 1000L);

        pool.startPublishing(handle);
        assertEquals(1, wire.listeners.size(), "the publish request waits for its answer");

        // Ten request timeouts, well within the timeout hint of ten publishing intervals (10 s).
        long deadline = System.nanoTime() + Duration.ofMillis(REQUEST_TIMEOUT_MS * 10).toNanos();
        while (System.nanoTime() < deadline) {
            assertEquals(1, pool.outstanding(), "the publish request gave up before its timeout hint");
            Thread.sleep(10);
        }
        assertEquals(1, wire.listeners.size(), "the answer would find no one waiting for it");
    }

    /** A request the server holds still ends: after it may be held, plus request-timeout-ms. */
    @Test
    void aHeldRequestStillTimesOutAfterItsHoldAndTheRequestTimeout() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire);

        CompletableFuture<PublishResponse> answer = conversation.submit(
            new PublishRequest(conversation.createRequestHeader(50L), List.of()), PublishResponse.class, 50L);

        ExecutionException thrown = assertThrows(ExecutionException.class, () -> answer.get(5, TimeUnit.SECONDS));
        assertInstanceOf(TimeoutException.class, thrown.getCause());
        // The future fails first and its listener is taken off the wire right after, on the timer's thread.
        long deadline = System.nanoTime() + Duration.ofSeconds(5).toNanos();
        while (!wire.listeners.isEmpty() && System.nanoTime() < deadline) {
            Thread.onSpinWait();
        }
        assertEquals(0, wire.listeners.size());
    }

    private static Conversation conversation(FakeWire wire) throws Exception {
        OpcuaDriverContext driverContext = mock(OpcuaDriverContext.class);
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://localhost:4840");
        OpcuaConfiguration configuration = new ConfigurationFactory().createConfiguration(OpcuaConfiguration.class,
            "security-policy=NONE&request-timeout-ms=" + REQUEST_TIMEOUT_MS);
        Conversation conversation = new Conversation(wire, driverContext, configuration);
        wire.acknowledge = new OpcuaAPU(new OpcuaAcknowledgeResponse(ChunkType.FINAL, 0L,
            new OpcuaProtocolLimits(65535L, 65535L, 0L, 0L)));
        conversation.requestHello().get();
        return conversation;
    }

    /** Takes what the conversation sends and never answers, but for the Hello. */
    private static final class FakeWire implements OpcuaWire {
        private final List<Object> listeners = new CopyOnWriteArrayList<>();
        private OpcuaAPU acknowledge;

        @Override
        public void sendToWire(OpcuaAPU apu) {
        }

        @Override
        public CompletableFuture<OpcuaAPU> expect(Predicate<OpcuaAPU> predicate, Duration timeout) {
            return CompletableFuture.completedFuture(acknowledge);
        }

        @Override
        public Subscription subscribe(Predicate<OpcuaAPU> predicate, Consumer<OpcuaAPU> handler) {
            Object registration = new Object();
            listeners.add(registration);
            return () -> listeners.remove(registration);
        }

        @Override
        public void fireDisconnected() {
        }
    }
}
