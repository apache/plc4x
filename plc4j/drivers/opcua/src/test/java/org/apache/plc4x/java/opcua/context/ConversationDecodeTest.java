/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.opcua.context;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.when;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.Consumer;
import java.util.function.Predicate;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.readwrite.BinaryPayload;
import org.apache.plc4x.java.opcua.readwrite.ChunkType;
import org.apache.plc4x.java.opcua.readwrite.CloseSessionRequest;
import org.apache.plc4x.java.opcua.readwrite.CloseSessionResponse;
import org.apache.plc4x.java.opcua.readwrite.MessagePDU;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAPU;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageResponse;
import org.apache.plc4x.java.opcua.readwrite.SecurityHeader;
import org.apache.plc4x.java.opcua.readwrite.SequenceHeader;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;
import org.mockito.MockedConstruction;
import org.mockito.Mockito;

/**
 * Every request in flight has a listener that looks at each incoming frame to see whether it is
 * the answer. Deciding that needs the frame decrypted, and it used to be decrypted once per
 * listener, so many requests in flight made every frame cost that many decryptions.
 */
class ConversationDecodeTest {

    private static final int REQUESTS_IN_FLIGHT = 50;

    @Test
    void aFrameIsDecodedOnceHoweverManyRequestsAreWaiting() {
        AtomicInteger decodes = new AtomicInteger();
        try (MockedConstruction<EncryptionHandler> ignored = Mockito.mockConstruction(EncryptionHandler.class,
            (handler, context) -> {
                when(handler.encodeMessage(any(), any())).thenAnswer(invocation -> List.of((MessagePDU) invocation.getArgument(0)));
                when(handler.decodeMessage(any())).thenAnswer(invocation -> {
                    decodes.incrementAndGet();
                    return invocation.getArgument(0);
                });
            })) {
            BroadcastWire wire = new BroadcastWire();
            Conversation conversation = conversation(wire);
            List<CompletableFuture<CloseSessionResponse>> responses = new ArrayList<>();
            for (int index = 0; index < REQUESTS_IN_FLIGHT; index++) {
                responses.add(conversation.submit(new CloseSessionRequest(conversation.createRequestHeader(), true),
                    CloseSessionResponse.class));
            }
            int lastRequestId = wire.sentRequestId(wire.sent.size() - 1);

            wire.deliver(chunk(lastRequestId));

            assertEquals(1, decodes.get(), "decoded once, not once per waiting request");
            assertTrue(responses.getLast().isDone(), "the answer reached its request");
            assertTrue(responses.subList(0, REQUESTS_IN_FLIGHT - 1).stream().noneMatch(CompletableFuture::isDone));
        }
    }

    @Test
    void eachFrameIsDecodedOnItsOwn() {
        AtomicInteger decodes = new AtomicInteger();
        try (MockedConstruction<EncryptionHandler> ignored = Mockito.mockConstruction(EncryptionHandler.class,
            (handler, context) -> {
                when(handler.encodeMessage(any(), any())).thenAnswer(invocation -> List.of((MessagePDU) invocation.getArgument(0)));
                when(handler.decodeMessage(any())).thenAnswer(invocation -> {
                    decodes.incrementAndGet();
                    return invocation.getArgument(0);
                });
            })) {
            BroadcastWire wire = new BroadcastWire();
            Conversation conversation = conversation(wire);
            CompletableFuture<CloseSessionResponse> first = conversation.submit(
                new CloseSessionRequest(conversation.createRequestHeader(), true), CloseSessionResponse.class);
            CompletableFuture<CloseSessionResponse> second = conversation.submit(
                new CloseSessionRequest(conversation.createRequestHeader(), true), CloseSessionResponse.class);

            wire.deliver(chunk(wire.sentRequestId(0), 1));
            wire.deliver(chunk(wire.sentRequestId(1), 2));

            assertEquals(2, decodes.get());
            assertTrue(first.isDone());
            assertTrue(second.isDone());
        }
    }

    /** A frame that cannot be decoded fails every request still waiting, as before. */
    @Test
    void aFrameThatCannotBeDecodedFailsEveryWaitingRequest() {
        AtomicInteger decodes = new AtomicInteger();
        try (MockedConstruction<EncryptionHandler> ignored = Mockito.mockConstruction(EncryptionHandler.class,
            (handler, context) -> {
                when(handler.encodeMessage(any(), any())).thenAnswer(invocation -> List.of((MessagePDU) invocation.getArgument(0)));
                when(handler.decodeMessage(any())).thenAnswer(invocation -> {
                    decodes.incrementAndGet();
                    throw new IllegalArgumentException("Malformed data detected");
                });
            })) {
            BroadcastWire wire = new BroadcastWire();
            Conversation conversation = conversation(wire);
            List<CompletableFuture<CloseSessionResponse>> responses = new ArrayList<>();
            for (int index = 0; index < 3; index++) {
                responses.add(conversation.submit(new CloseSessionRequest(conversation.createRequestHeader(), true),
                    CloseSessionResponse.class));
            }

            wire.deliver(chunk(wire.sentRequestId(0)));

            assertEquals(1, decodes.get());
            assertTrue(responses.stream().allMatch(CompletableFuture::isCompletedExceptionally));
        }
    }

    private static Conversation conversation(BroadcastWire wire) {
        OpcuaDriverContext driverContext = Mockito.mock(OpcuaDriverContext.class);
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://localhost:4840");
        OpcuaConfiguration configuration = new ConfigurationFactory().createConfiguration(OpcuaConfiguration.class,
            "security-policy=NONE");
        return new Conversation(wire, driverContext, configuration);
    }

    private static OpcuaAPU chunk(int requestId) {
        return chunk(requestId, 1);
    }

    private static OpcuaAPU chunk(int requestId, int sequenceNumber) {
        return new OpcuaAPU(new OpcuaMessageResponse(ChunkType.FINAL, new SecurityHeader(1L, 1L),
            new BinaryPayload(new SequenceHeader(sequenceNumber, requestId), new byte[16])));
    }

    /** Offers every frame to every listener, as the connection does. */
    private static final class BroadcastWire implements OpcuaWire {
        private final List<OpcuaAPU> sent = new ArrayList<>();
        private final List<Registration> subscriptions = new ArrayList<>();

        private record Registration(Predicate<OpcuaAPU> predicate, Consumer<OpcuaAPU> handler) {
        }

        @Override
        public void sendToWire(OpcuaAPU apu) {
            sent.add(apu);
        }

        @Override
        public CompletableFuture<OpcuaAPU> expect(Predicate<OpcuaAPU> predicate, Duration timeout) {
            return new CompletableFuture<>();
        }

        @Override
        public Subscription subscribe(Predicate<OpcuaAPU> predicate, Consumer<OpcuaAPU> handler) {
            Registration registration = new Registration(predicate, handler);
            subscriptions.add(registration);
            return () -> subscriptions.remove(registration);
        }

        @Override
        public void fireDisconnected() {
        }

        int sentRequestId(int index) {
            MessagePDU message = sent.get(index).getMessage();
            return ((OpcuaMessageRequest) message).getMessage().getSequenceHeader().getRequestId();
        }

        void deliver(OpcuaAPU apu) {
            for (Registration registration : List.copyOf(subscriptions)) {
                if (registration.predicate().test(apu)) {
                    registration.handler().accept(apu);
                }
            }
        }
    }
}
