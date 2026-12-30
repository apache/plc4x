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
package org.apache.plc4x.java.opcua.context;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.when;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.function.Consumer;
import java.util.function.Predicate;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.readwrite.BinaryPayload;
import org.apache.plc4x.java.opcua.readwrite.BrowseNextRequest;
import org.apache.plc4x.java.opcua.readwrite.BrowseNextResponse;
import org.apache.plc4x.java.opcua.readwrite.ChunkType;
import org.apache.plc4x.java.opcua.readwrite.CloseSessionRequest;
import org.apache.plc4x.java.opcua.readwrite.CloseSessionResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAPU;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAcknowledgeResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaProtocolLimits;
import org.apache.plc4x.java.opcua.readwrite.PascalByteString;
import org.apache.plc4x.java.opcua.readwrite.SecurityHeader;
import org.apache.plc4x.java.opcua.readwrite.SequenceHeader;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

/**
 * The limits exchanged in Hello/Acknowledge. In both messages a MaxMessageSize or MaxChunkCount of
 * 0 means "no limit" from the side that sends it; it says nothing about what the other side is
 * willing to accept, so the driver's own receive limits must survive any Acknowledge.
 */
class ConversationLimitsTest {

    private static final int CHUNK_PAYLOAD = 1024;

    /**
     * An Acknowledge announcing no limits leaves the client's own in place, and a response streamed
     * in more chunks than those allow is refused at the first chunk over the limit.
     */
    @Test
    void anAcknowledgeWithoutLimitsKeepsTheClientsOwnReceiveLimits() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "encoding.max-chunk-count=4");

        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 0L, 0L));

        assertEquals(4L, conversation.getLimits().getMaxChunkCount());
        assertEquals(2097152L, conversation.getLimits().getMaxMessageSize());

        CompletableFuture<CloseSessionResponse> response = submit(conversation, wire);
        int requestId = wire.sentRequestId();
        for (int index = 1; index <= 4; index++) {
            wire.deliver(chunk(ChunkType.CONTINUE, index, requestId, CHUNK_PAYLOAD));
            assertFalse(response.isDone(), "chunk " + index + " is within the limit");
        }
        wire.deliver(chunk(ChunkType.CONTINUE, 5, requestId, CHUNK_PAYLOAD));

        ExecutionException thrown = assertThrows(ExecutionException.class, response::get);
        assertInstanceOf(IllegalStateException.class, thrown.getCause());
        assertTrue(thrown.getCause().getMessage().contains("maximum chunk count of 4"),
            thrown.getCause().getMessage());
        assertTrue(wire.subscriptions.isEmpty(), "the listener is dropped with the refusal");
    }

    @Test
    void anAcknowledgeWithoutLimitsKeepsTheClientsOwnMessageSizeLimit() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "encoding.max-message-size=3000");

        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 0L, 0L));

        CompletableFuture<CloseSessionResponse> response = submit(conversation, wire);
        int requestId = wire.sentRequestId();
        wire.deliver(chunk(ChunkType.CONTINUE, 1, requestId, CHUNK_PAYLOAD));
        wire.deliver(chunk(ChunkType.CONTINUE, 2, requestId, CHUNK_PAYLOAD));
        assertFalse(response.isDone());
        wire.deliver(chunk(ChunkType.CONTINUE, 3, requestId, CHUNK_PAYLOAD));

        ExecutionException thrown = assertThrows(ExecutionException.class, response::get);
        assertTrue(thrown.getCause().getMessage().contains("maximum message size of 3000"),
            thrown.getCause().getMessage());
    }

    /**
     * The MaxMessageSize and MaxChunkCount of an Acknowledge say what the server accepts in a
     * request (OPC UA Part 6, 7.1.2.4). They narrow what the client sends, not what it receives:
     * those limits are the client's own, announced in its Hello.
     */
    @Test
    void anAcknowledgeNarrowsWhatTheClientSendsAndLeavesWhatItReceives() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");

        hello(conversation, wire, new OpcuaProtocolLimits(8192L, 16384L, 100000L, 16L));

        OpcuaProtocolLimits limits = conversation.getLimits();
        assertEquals(16384L, limits.getReceiveBufferSize(), "bounded by what the server sends");
        assertEquals(8192L, limits.getSendBufferSize(), "bounded by what the server receives");
        assertEquals(2097152L, limits.getMaxMessageSize(), "the client's own receive limit");
        assertEquals(64L, limits.getMaxChunkCount(), "the client's own receive limit");
        assertEquals(100000L, conversation.getMaxRequestMessageSize());
        assertEquals(16L, conversation.getMaxRequestChunkCount());
    }

    /**
     * A server that accepts only small requests used to make the client refuse any response larger
     * than that, although the server may send responses up to the client's own limits.
     */
    @Test
    void aServerAcceptingOnlySmallRequestsCanStillSendLargeResponses() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 1000L, 2L));

        CompletableFuture<CloseSessionResponse> response = submit(conversation, wire);
        int requestId = wire.sentRequestId();
        for (int index = 1; index <= 4; index++) {
            wire.deliver(chunk(ChunkType.CONTINUE, index, requestId, CHUNK_PAYLOAD));
        }

        assertFalse(response.isDone(), "4 chunks of 1024 bytes are within the client's limits");
    }

    /** A request larger than the server accepts is refused before anything is sent. */
    @Test
    void aRequestLargerThanTheServerAcceptsIsRefusedBeforeSending() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 10L, 0L));

        ExecutionException thrown = assertThrows(ExecutionException.class, () -> submit(conversation, wire).get());

        assertTrue(thrown.getCause().getMessage().contains("maximum request size of 10 bytes"),
            thrown.getCause().getMessage());
        assertEquals(1, wire.sent.size(), "only the Hello went out");
    }

    /**
     * A refused request takes no sequence number: the server checks that they follow each other
     * without a gap, and one taken but never sent would break the channel.
     */
    @Test
    void aRefusedRequestLeavesNoGapInTheSequenceNumbers() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 200L, 0L));

        submit(conversation, wire);
        long first = wire.sentSequenceNumber();
        CompletableFuture<BrowseNextResponse> refused = conversation.submit(new BrowseNextRequest(
                conversation.createRequestHeader(), false, List.of(new PascalByteString(500, new byte[500]))),
            BrowseNextResponse.class);
        submit(conversation, wire);

        assertTrue(refused.isCompletedExceptionally());
        assertEquals(3, wire.sent.size(), "the Hello and the two small requests");
        assertEquals(first + 1, wire.sentSequenceNumber());
    }

    @Test
    void aRequestInMoreChunksThanTheServerAcceptsIsRefusedBeforeSending() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        // A receive buffer of 34 leaves 14 bytes of body per chunk; the request needs several.
        hello(conversation, wire, new OpcuaProtocolLimits(34L, 65535L, 0L, 2L));

        ExecutionException thrown = assertThrows(ExecutionException.class, () -> submit(conversation, wire).get());

        assertTrue(thrown.getCause().getMessage().contains("maximum request chunk count of 2"),
            thrown.getCause().getMessage());
        assertEquals(1, wire.sent.size(), "only the Hello went out");
    }

    /** Requests within what the server accepts go out as before. */
    @Test
    void aRequestWithinWhatTheServerAcceptsIsSent() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 1000L, 1L));

        submit(conversation, wire);

        assertEquals(2, wire.sent.size());
    }

    /** Larger values from the server never widen what the client accepts. */
    @Test
    void aGenerousAcknowledgeDoesNotWidenTheClientsLimits() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");

        hello(conversation, wire, new OpcuaProtocolLimits(1L << 24, 1L << 24, 1L << 30, 4096L));

        OpcuaProtocolLimits limits = conversation.getLimits();
        assertEquals(65535L, limits.getReceiveBufferSize());
        assertEquals(65535L, limits.getSendBufferSize());
        assertEquals(2097152L, limits.getMaxMessageSize());
        assertEquals(64L, limits.getMaxChunkCount());
    }

    /**
     * A receive limit the operator switched off (0) stays off, whatever the server accepts in a
     * request; for what the client sends, the server's limit applies where it names one.
     */
    @Test
    void aLimitTheClientSwitchedOffStaysOffForResponsesAndFollowsTheServerForRequests() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "encoding.max-chunk-count=0&encoding.max-message-size=0");

        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 65535L, 0L, 32L));

        assertEquals(0L, conversation.getLimits().getMaxChunkCount());
        assertEquals(0L, conversation.getLimits().getMaxMessageSize());
        assertEquals(32L, conversation.getMaxRequestChunkCount());
        assertEquals(0L, conversation.getMaxRequestMessageSize());
    }

    /** A receive buffer of 0 from the server says nothing either; the client's own stays. */
    @Test
    void aZeroSendBufferFromTheServerKeepsTheClientsReceiveBuffer() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");

        hello(conversation, wire, new OpcuaProtocolLimits(65535L, 0L, 0L, 0L));

        assertEquals(65535L, conversation.getLimits().getReceiveBufferSize());
    }

    /**
     * A server announcing a receive buffer too small to carry any message body used to make the
     * client split a request into an endless series of empty chunks. It is refused instead, before
     * anything is sent.
     */
    @Test
    void aReceiveBufferTooSmallForAnyBodyIsRefusedRatherThanChunkedForever() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        // 8 message header + 4 security header + 8 sequence header + 0 signature: no room left.
        hello(conversation, wire, new OpcuaProtocolLimits(24L, 65535L, 0L, 0L));

        RuntimeException thrown = assertTimeoutPreemptively(Duration.ofSeconds(10),
            () -> assertThrows(RuntimeException.class, () -> submit(conversation, wire)));

        assertTrue(thrown.getMessage().contains("send buffer size of 24 bytes"), thrown.getMessage());
        assertEquals(1, wire.sent.size(), "only the Hello went out");
    }

    @Test
    void aReceiveBufferOfZeroIsRefusedTheSameWay() throws Exception {
        FakeWire wire = new FakeWire();
        Conversation conversation = conversation(wire, "");
        hello(conversation, wire, new OpcuaProtocolLimits(0L, 65535L, 0L, 0L));

        RuntimeException thrown = assertThrows(RuntimeException.class, () -> submit(conversation, wire));

        assertTrue(thrown.getMessage().contains("send buffer size of 0 bytes"), thrown.getMessage());
    }

    private static Conversation conversation(FakeWire wire, String options) {
        OpcuaDriverContext driverContext = Mockito.mock(OpcuaDriverContext.class);
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://localhost:4840");
        OpcuaConfiguration configuration = new ConfigurationFactory().createConfiguration(OpcuaConfiguration.class,
            "security-policy=NONE" + (options.isEmpty() ? "" : "&" + options));
        return new Conversation(wire, driverContext, configuration);
    }

    private static void hello(Conversation conversation, FakeWire wire, OpcuaProtocolLimits ackLimits)
        throws Exception {
        wire.nextExpected = new OpcuaAPU(new OpcuaAcknowledgeResponse(ChunkType.FINAL, 0L, ackLimits));
        conversation.requestHello().get();
    }

    private static CompletableFuture<CloseSessionResponse> submit(Conversation conversation, FakeWire wire) {
        return conversation.submit(new CloseSessionRequest(conversation.createRequestHeader(), true),
            CloseSessionResponse.class);
    }

    private static OpcuaAPU chunk(ChunkType type, int sequenceNumber, int requestId, int payloadSize) {
        return new OpcuaAPU(new OpcuaMessageResponse(type, new SecurityHeader(1L, 1L),
            new BinaryPayload(new SequenceHeader(sequenceNumber, requestId), new byte[payloadSize])));
    }

    /** Records what the conversation sends and hands it the frames a test delivers. */
    private static final class FakeWire implements OpcuaWire {
        private final List<OpcuaAPU> sent = new ArrayList<>();
        private final List<Registration> subscriptions = new ArrayList<>();
        private OpcuaAPU nextExpected;

        private record Registration(Predicate<OpcuaAPU> predicate, Consumer<OpcuaAPU> handler) {
        }

        @Override
        public void sendToWire(OpcuaAPU apu) {
            sent.add(apu);
        }

        @Override
        public CompletableFuture<OpcuaAPU> expect(Predicate<OpcuaAPU> predicate, Duration timeout) {
            return CompletableFuture.completedFuture(nextExpected);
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

        long sentSequenceNumber() {
            OpcuaMessageRequest request = (OpcuaMessageRequest) sent.get(sent.size() - 1).getMessage();
            return request.getMessage().getSequenceHeader().getSequenceNumber();
        }

        int sentRequestId() {
            OpcuaMessageRequest request = (OpcuaMessageRequest) sent.get(sent.size() - 1).getMessage();
            return request.getMessage().getSequenceHeader().getRequestId();
        }

        void deliver(OpcuaAPU apu) {
            for (Registration registration : List.copyOf(subscriptions)) {
                if (registration.predicate().test(apu)) {
                    registration.handler().accept(apu);
                    return;
                }
            }
        }
    }
}
