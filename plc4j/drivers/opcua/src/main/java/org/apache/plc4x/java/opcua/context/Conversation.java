/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.opcua.context;

import static org.apache.plc4x.java.opcua.readwrite.ChunkType.ABORT;
import static org.apache.plc4x.java.opcua.readwrite.ChunkType.FINAL;

import java.security.GeneralSecurityException;
import java.security.PrivateKey;
import java.security.SecureRandom;
import java.security.cert.X509Certificate;
import java.time.Duration;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BiFunction;
import java.util.function.BiPredicate;
import java.util.function.Function;
import org.apache.plc4x.java.api.exceptions.PlcProtocolException;
import org.apache.plc4x.java.opcua.config.Limits;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.protocol.chunk.ChunkStorage;
import org.apache.plc4x.java.opcua.protocol.chunk.MemoryChunkStorage;
import org.apache.plc4x.java.opcua.readwrite.BinaryPayload;
import org.apache.plc4x.java.opcua.readwrite.ChunkType;
import org.apache.plc4x.java.opcua.readwrite.ExpandedNodeId;
import org.apache.plc4x.java.opcua.readwrite.ExtensiblePayload;
import org.apache.plc4x.java.opcua.readwrite.ExtensionObject;
import org.apache.plc4x.java.opcua.readwrite.ExtensionObjectDefinition;
import org.apache.plc4x.java.opcua.readwrite.ExtensionObjectEncodingMask;
import org.apache.plc4x.java.opcua.readwrite.MessagePDU;
import org.apache.plc4x.java.opcua.readwrite.NodeId;
import org.apache.plc4x.java.opcua.readwrite.NodeIdFourByte;
import org.apache.plc4x.java.opcua.readwrite.NodeIdTwoByte;
import org.apache.plc4x.java.opcua.readwrite.NodeIdTypeDefinition;
import org.apache.plc4x.java.opcua.readwrite.NullExtensionObjectWithMask;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAPU;
import org.apache.plc4x.java.opcua.readwrite.OpcuaAcknowledgeResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaCloseRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaConstants;
import org.apache.plc4x.java.opcua.readwrite.OpcuaHelloRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaMessageResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaOpenRequest;
import org.apache.plc4x.java.opcua.readwrite.OpcuaOpenResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaProtocolLimits;
import org.apache.plc4x.java.opcua.readwrite.OpcuaStatusCode;
import org.apache.plc4x.java.opcua.readwrite.PascalString;
import org.apache.plc4x.java.opcua.readwrite.Payload;
import org.apache.plc4x.java.opcua.readwrite.RequestHeader;
import org.apache.plc4x.java.opcua.readwrite.ResponseHeader;
import org.apache.plc4x.java.opcua.readwrite.RootExtensionObject;
import org.apache.plc4x.java.opcua.readwrite.SecurityHeader;
import org.apache.plc4x.java.opcua.readwrite.SequenceHeader;
import org.apache.plc4x.java.opcua.readwrite.ServiceFault;
import org.apache.plc4x.java.opcua.readwrite.SignatureData;
import org.apache.plc4x.java.opcua.security.MessageSecurity;
import org.apache.plc4x.java.opcua.security.SecurityPolicy;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.opcua.protocol.chunk.PayloadConverter;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * Owns the per-connection OPC UA conversation state: the security header /
 * token id, the sequence number cursor, and the encryption handler. Provides
 * three primitives on top of an {@link OpcuaWire}:
 *
 * <ul>
 *   <li>{@link #requestHello()} — the initial Hello/Acknowledge exchange</li>
 *   <li>{@link #requestChannelOpen(Function)} / {@link #requestChannelClose(Function)} —
 *       the {@code OPN}/{@code CLO} exchange that sets up / tears down the
 *       secure channel</li>
 *   <li>{@link #submit(ExtensionObjectDefinition, Class)} — every other service
 *       call (CreateSession, ActivateSession, Read, Write, Browse, Publish, ...)</li>
 * </ul>
 *
 * <p>Ported from the old SPI's fluent
 * {@code context.sendRequest(...).expectResponse(...).check(...).unwrap(...).handle(...)}
 * pattern to the new SPI's listener+future model: each request registers a
 * multi-fire listener (so multi-chunk responses can be accumulated) and
 * sends out its chunks, then unsubscribes once the FINAL chunk lands.</p>
 */
public class Conversation implements SecureChannelState {
    private static final long EPOCH_OFFSET = 116444736000000000L;         //Offset between OPC UA epoch time and linux epoch time.

    private static final ExpandedNodeId NULL_EXPANDED_NODE_ID = new ExpandedNodeId(false,
        false,
        new NodeIdTwoByte((short) 0),
        null,
        null
    );

    protected static final ExtensionObject NULL_EXTENSION_OBJECT = new NullExtensionObjectWithMask(
        NULL_EXPANDED_NODE_ID,
        new ExtensionObjectEncodingMask(false, false, false)
    );

    /** Empty PascalString — handy for request-header placeholders. */
    public static final PascalString NULL_STRING = new PascalString("");

    /**
     * Where channel and session nonces come from. They feed the key derivation and the session
     * signature, so they must be unpredictable; a SecureRandom of our own keeps that independent
     * of which commons-lang3 version an application ends up with (up to 3.14, RandomUtils drew
     * from a non-cryptographic Random, which is predictable).
     */
    private static final SecureRandom NONCE_SOURCE = new SecureRandom();

    private final Logger logger = LoggerFactory.getLogger(Conversation.class);
    private final AtomicReference<SecurityHeader> securityHeader = new AtomicReference<>(new SecurityHeader(1L, 1L));
    private final AtomicLong senderSequenceNumber = new AtomicLong(-1);

    private final AtomicReference<NodeIdTypeDefinition> authenticationToken = new AtomicReference<>(new NodeIdTwoByte((short) 0));

    private final OpcuaWire wire;
    private final SecureChannelTransactionManager tm;

    private final SecurityPolicy securityPolicy;
    private final MessageSecurity messageSecurity;
    private final EncryptionHandler encryptionHandler;
    private final OpcuaDriverContext driverContext;
    private final OpcuaConfiguration configuration;

    /**
     * The chunk sizes negotiated in Hello/Acknowledge and the client's own limits on what it
     * receives: the MaxMessageSize and MaxChunkCount of a response.
     */
    private OpcuaProtocolLimits limits;
    /** What the server accepts in a request, narrowed by its Acknowledge; 0 means no limit. */
    private long maxRequestMessageSize;
    private long maxRequestChunkCount;

    /** The frame decoded last, so the listeners it is offered to in turn share one decoding. */
    private final AtomicReference<DecodedFrame> lastDecoded = new AtomicReference<>();

    private X509Certificate localCertificate = null;
    private int localCertificateChainSize = 0;
    private X509Certificate remoteCertificate = null;
    private byte[] remoteNonce;
    private byte[] localNonce;

    /**
     * Validates the incoming sequence number for monotonic increase. The first
     * received sequence number anchors the counter; every subsequent number
     * must equal the previous one plus one.
     */
    private final BiPredicate<SequenceHeader, CompletableFuture<?>> sequenceValidator = (sequenceHeader, callback) -> {
        if (senderSequenceNumber.get() == -1L) {
            senderSequenceNumber.set(sequenceHeader.getSequenceNumber());
            return true;
        }
        int expectedSequence = sequenceHeader.getSequenceNumber() - 1;
        if (!senderSequenceNumber.compareAndSet(expectedSequence, sequenceHeader.getSequenceNumber())) {
            callback.completeExceptionally(
                new PlcProtocolException("Lost sequence, expected " + expectedSequence + " but received " + sequenceHeader.getSequenceNumber())
            );
            return false;
        }
        return true;
    };

    public Conversation(OpcuaWire wire, OpcuaDriverContext driverContext, OpcuaConfiguration configuration) {
        this.wire = wire;
        this.tm = new SecureChannelTransactionManager();
        this.driverContext = driverContext;
        this.configuration = configuration;

        this.securityPolicy = determineSecurityPolicy(configuration);
        CertificateKeyPair senderKeyPair = driverContext.getCertificateKeyPair();

        if (this.securityPolicy != SecurityPolicy.NONE) {
            // The remote certificate is the one of server-certificate-file: the channel is
            // opened to a certificate known in advance, with or without discovery.
            this.messageSecurity = configuration.getMessageSecurity();
            this.remoteCertificate = configuration.getServerCertificate();
            this.encryptionHandler = new EncryptionHandler(this, senderKeyPair.getPrivateKey());
            this.localCertificate = senderKeyPair.getCertificate();
            // The header is sized against what actually goes on the wire, which for a CA-signed
            // certificate is the whole chain rather than the certificate alone.
            this.localCertificateChainSize = senderKeyPair.getEncodedCertificateChain().length;
        } else {
            this.messageSecurity = MessageSecurity.NONE;
            this.encryptionHandler = new EncryptionHandler(this, null);
        }

        Limits encodingLimits = configuration.getEncodingLimits();
        limits = new OpcuaProtocolLimits(
            (long) encodingLimits.getReceiveBufferSize(),
            (long) encodingLimits.getSendBufferSize(),
            (long) encodingLimits.getMaxMessageSize(),
            (long) encodingLimits.getMaxChunkCount()
        );
        maxRequestMessageSize = limits.getMaxMessageSize();
        maxRequestChunkCount = limits.getMaxChunkCount();
    }

    public CompletableFuture<OpcuaAcknowledgeResponse> requestHello() {
        logger.debug("Sending hello message to {}", this.driverContext.getEndpoint());
        OpcuaHelloRequest request = new OpcuaHelloRequest(FINAL,
            (long) OpcuaConstants.PROTOCOLVERSION,
            new OpcuaProtocolLimits(
                limits.getReceiveBufferSize(),
                limits.getSendBufferSize(),
                limits.getMaxMessageSize(),
                limits.getMaxChunkCount()
            ),
            new PascalString(driverContext.getEndpoint())
        );

        CompletableFuture<OpcuaAcknowledgeResponse> future = new CompletableFuture<>();

        // Hello/Acknowledge is a simple single-frame exchange — no chunking,
        // no encryption — so the one-shot {@link OpcuaWire#expect} primitive
        // is enough.
        wire.expect(apu -> apu.getMessage() instanceof OpcuaAcknowledgeResponse,
                Duration.ofMillis(configuration.getNegotiationTimeout()))
            .whenComplete((apu, error) -> {
                if (error != null) {
                    future.completeExceptionally(error);
                    return;
                }
                OpcuaAcknowledgeResponse opcuaAcknowledgeResponse = (OpcuaAcknowledgeResponse) apu.getMessage();
                OpcuaProtocolLimits ackLimits = opcuaAcknowledgeResponse.getLimits();
                this.maxRequestMessageSize = stricterLimit(this.limits.getMaxMessageSize(), ackLimits.getMaxMessageSize());
                this.maxRequestChunkCount = stricterLimit(this.limits.getMaxChunkCount(), ackLimits.getMaxChunkCount());
                this.limits = negotiateLimits(this.limits, ackLimits);
                future.complete(opcuaAcknowledgeResponse);
            });

        wire.sendToWire(new OpcuaAPU(request));
        return future;
    }

    /**
     * Merges the limits the server acknowledged into the client's own:
     * <ul>
     *   <li>our receive buffer does not exceed the server's send buffer,</li>
     *   <li>our send buffer does not exceed the server's receive buffer,</li>
     *   <li>message size and chunk count stay the client's own.</li>
     * </ul>
     * The MaxMessageSize and MaxChunkCount of the Acknowledge say what the server accepts in a
     * request (OPC UA Part 6, Hello and Acknowledge); what the client accepts in a response is
     * what it announced in its Hello. They bound the memory a response may take up, and the
     * server is the very party they protect against, so the Acknowledge, which arrives before
     * anything is authenticated, does not touch them. What the server accepts narrows what the
     * client sends instead ({@link #getMaxRequestMessageSize()}). A send buffer the server sets to
     * 0 stays 0: there is no way to send into it, and {@link BaseEncryptionHandler} refuses to
     * encode a request for it.
     */
    static OpcuaProtocolLimits negotiateLimits(OpcuaProtocolLimits own, OpcuaProtocolLimits acknowledged) {
        return new OpcuaProtocolLimits(
            stricterLimit(own.getReceiveBufferSize(), acknowledged.getSendBufferSize()),
            Math.min(own.getSendBufferSize(), acknowledged.getReceiveBufferSize()),
            own.getMaxMessageSize(),
            own.getMaxChunkCount()
        );
    }

    /**
     * The stricter of two limits of which 0 means "no limit": a value of 0 from the server means it
     * sets no limit of its own and never lifts one of ours.
     */
    private static long stricterLimit(long own, long peer) {
        if (own == 0) {
            return peer;
        }
        if (peer == 0) {
            return own;
        }
        return Math.min(own, peer);
    }

    public CompletableFuture<OpcuaOpenResponse> requestChannelOpen(Function<CallContext, OpcuaOpenRequest> request) {
        return request(
            OpcuaOpenResponse.class, request,
            (rsp, chunk) -> new OpcuaOpenResponse(rsp.getChunk(), rsp.getOpenResponse(), chunk),
            (rsp) -> rsp.getMessage().getSequenceHeader(),
            OpcuaOpenResponse::getMessage
        );
    }

    public CompletableFuture<Void> requestChannelClose(Function<CallContext, OpcuaCloseRequest> request) {
        logger.trace("Got close secure channel request");
        return request(
            OpcuaMessageResponse.class, request,
            (rsp, chunk) -> new OpcuaMessageResponse(rsp.getChunk(), rsp.getSecurityHeader(), chunk),
            (rsp) -> rsp.getMessage().getSequenceHeader(),
            OpcuaMessageResponse::getMessage
        ).whenComplete((r, e) -> {
            wire.fireDisconnected();
        }).thenApply(r -> null);
    }

    /**
     * Generic request/response that handles encryption + multi-chunk response
     * accumulation. The caller supplies:
     * <ul>
     *   <li>{@code replyType} — the expected response PDU class</li>
     *   <li>{@code request} — given a {@link CallContext}, builds the outgoing PDU</li>
     *   <li>{@code chunkAssembler} — combines a partial reply + accumulated body
     *       bytes into a fully reassembled reply</li>
     *   <li>{@code sequenceHeaderExtractor} / {@code chunkExtractor} — pull the
     *       sequence header and payload out of an incoming chunk</li>
     * </ul>
     *
     * <p>The wire-level flow is: serialise the request, split into chunks via
     * the encryption handler, fire the first N-1 chunks with
     * {@link OpcuaWire#sendToWire}, then for the last chunk both send it and
     * wait for the response.</p>
     */
    private <T extends MessagePDU, R extends MessagePDU> CompletableFuture<R> request(
        Class<R> replyType, Function<CallContext, T> request,
        BiFunction<R, BinaryPayload, R> chunkAssembler,
        Function<R, SequenceHeader> sequenceHeaderExtractor,
        Function<R, Payload> chunkExtractor
    ) {
        int requestId = tm.getTransactionIdentifier();
        logger.debug("Firing request {}", requestId);
        T messagePDU = request.apply(
            new CallContext(securityHeader.get(), tm.getSequenceSupplier(), requestId)
        );

        MemoryChunkStorage chunkStorage = new MemoryChunkStorage();
        List<MessagePDU> chunks = encryptionHandler.encodeMessage(messagePDU, tm.getSequenceSupplier());
        CompletableFuture<R> future = new CompletableFuture<>();

        // Subscribe before sending the final chunk so we don't lose a fast reply.
        // The listener stays registered until either FINAL chunk arrives, an
        // error fires, or the timeout elapses.
        AtomicReference<OpcuaWire.Subscription> subRef = new AtomicReference<>();
        OpcuaWire.Subscription sub = wire.subscribe(
            apu -> {
                MessagePDU msg = apu.getMessage();
                if (!replyType.isInstance(msg)) {
                    return false;
                }
                MessagePDU decoded;
                try {
                    decoded = decodeOnce(replyType.cast(msg));
                } catch (Exception e) {
                    // Decryption failure isn't a "skip this packet" — surface it.
                    future.completeExceptionally(e);
                    return true;
                }
                if (!replyType.isInstance(decoded)) {
                    return false;
                }
                R reply = replyType.cast(decoded);
                return requestId == sequenceHeaderExtractor.apply(reply).getRequestId();
            },
            apu -> {
                try {
                    R reply = replyType.cast(decodeOnce(replyType.cast(apu.getMessage())));
                    if (!sequenceValidator.test(sequenceHeaderExtractor.apply(reply), future)) {
                        unsubscribeQuietly(subRef);
                        return;
                    }
                    boolean done = accumulateChunkUntilFinal(chunkStorage, reply.getChunk(), chunkExtractor.apply(reply));
                    if (done) {
                        unsubscribeQuietly(subRef);
                        R merged = mergeChunks(chunkStorage, reply, sequenceHeaderExtractor.apply(reply), chunkAssembler);
                        future.complete(merged);
                    }
                } catch (Exception e) {
                    unsubscribeQuietly(subRef);
                    future.completeExceptionally(e);
                }
            });
        subRef.set(sub);

        // If the caller never completes the future, fail it via timeout — and
        // make sure to drop the listener so we don't leak.
        future.orTimeout(configuration.getNegotiationTimeout(), java.util.concurrent.TimeUnit.MILLISECONDS)
            .exceptionally(error -> {
                if (error instanceof TimeoutException) {
                    unsubscribeQuietly(subRef);
                }
                return null;
            });

        for (MessagePDU chunk : chunks) {
            wire.sendToWire(new OpcuaAPU(chunk));
        }
        return future;
    }

    /**
     * Decrypts and verifies a received frame once, however many listeners look at it. Every
     * request in flight has a listener, each needs the decoded frame to see whether it is its
     * answer, and the connection offers every frame to all of them in turn: decoding per listener
     * cost one decryption per request in flight for every frame. A frame that fails to decode
     * fails the same way for each listener, as it did when each decoded it itself.
     */
    private MessagePDU decodeOnce(MessagePDU received) {
        synchronized (lastDecoded) {
            DecodedFrame frame = lastDecoded.get();
            if (frame == null || frame.received() != received) {
                try {
                    frame = new DecodedFrame(received, encryptionHandler.decodeMessage(received), null);
                } catch (RuntimeException e) {
                    frame = new DecodedFrame(received, null, e);
                }
                lastDecoded.set(frame);
            }
            if (frame.error() != null) {
                throw frame.error();
            }
            return frame.decoded();
        }
    }

    /** A received frame and what decoding it gave: the decoded frame or the error. */
    private record DecodedFrame(MessagePDU received, MessagePDU decoded, RuntimeException error) {
    }

    private static void unsubscribeQuietly(AtomicReference<OpcuaWire.Subscription> ref) {
        OpcuaWire.Subscription sub = ref.get();
        if (sub != null) {
            sub.unsubscribe();
        }
    }

    /**
     * Sends an OPC UA service request (Read, Write, Browse, Publish, ...) and
     * returns its response. Wraps the request as a {@link RootExtensionObject}
     * inside an {@link ExtensiblePayload}, applies symmetric encryption per the
     * current security context, and reassembles multi-chunk replies.
     */
    public <T extends ExtensionObjectDefinition, R extends ExtensionObjectDefinition> CompletableFuture<R> submit(T object, Class<R> replyType) {
        return submit(object, replyType, 0L);
    }

    /**
     * Sends a request the server may hold before it answers, as it holds a publish request until
     * it has notifications or a keep-alive is due. The client waits for the answer as long as the
     * server may hold the request, plus request-timeout-ms for the way there and back.
     *
     * @param heldMillis how long the server may hold the request, in milliseconds: its timeout hint
     */
    public <T extends ExtensionObjectDefinition, R extends ExtensionObjectDefinition> CompletableFuture<R> submit(T object, Class<R> replyType, long heldMillis) {
        long timeoutMillis = configuration.getRequestTimeout() + Math.max(heldMillis, 0L);
        if (timeoutMillis < 0) {
            // A request timeout near Long.MAX_VALUE: wait as long as it says.
            timeoutMillis = Long.MAX_VALUE;
        }
        return submit(object, timeoutMillis).thenApply(response -> {
            if (replyType.isInstance(response)) {
                return replyType.cast(response);
            }
            throw new IllegalStateException("Received reply of unexpected type " + response.getClass().getName() + " while " + replyType.getName() + " has been expected");
        });
    }

    private CompletableFuture<Object> submit(ExtensionObjectDefinition requestDefinition, long timeoutMillis) {
        Integer requestId = tm.getTransactionIdentifier();

        ExpandedNodeId expandedNodeId = new ExpandedNodeId(
            false,
            false,
            new NodeIdFourByte((short) 0, requestDefinition.getExtensionId()),
            null,
            null
        );
        RootExtensionObject body = new RootExtensionObject(expandedNodeId, requestDefinition);
        SecurityHeader securityHeaderValue = securityHeader.get();
        try {
            // Checked before the request takes a sequence number: one it took and never sent would
            // leave a gap in the sequence the server checks.
            encryptionHandler.checkRequestLimits(new OpcuaMessageRequest(FINAL, securityHeaderValue,
                new ExtensiblePayload(new SequenceHeader(0, requestId), body)));
        } catch (RuntimeException e) {
            return CompletableFuture.failedFuture(e);
        }
        ExtensiblePayload payload = new ExtensiblePayload(
            new SequenceHeader(tm.getSequenceSupplier().get(), requestId),
            body
        );

        MemoryChunkStorage chunkStorage = new MemoryChunkStorage();
        OpcuaMessageRequest request = new OpcuaMessageRequest(FINAL, securityHeaderValue, payload);

        logger.debug("Submitting Transaction to TransactionManager {}, security channel {}, token {}", requestId,
            securityHeaderValue.getSecureChannelId(), securityHeaderValue.getSecureTokenId());

        List<MessagePDU> chunks = encryptionHandler.encodeMessage(request, tm.getSequenceSupplier());
        CompletableFuture<Object> future = new CompletableFuture<>();

        BiFunction<OpcuaMessageResponse, BinaryPayload, OpcuaMessageResponse> chunkAssembler = (src, chunkPayload) ->
            new OpcuaMessageResponse(src.getChunk(), src.getSecurityHeader(), chunkPayload);

        AtomicReference<OpcuaWire.Subscription> subRef = new AtomicReference<>();
        OpcuaWire.Subscription sub = wire.subscribe(
            apu -> {
                MessagePDU msg = apu.getMessage();
                if (!(msg instanceof OpcuaMessageResponse)) {
                    return false;
                }
                try {
                    MessagePDU decoded = decodeOnce((OpcuaMessageResponse) msg);
                    if (!(decoded instanceof OpcuaMessageResponse)) {
                        return false;
                    }
                    return ((OpcuaMessageResponse) decoded).getMessage().getSequenceHeader().getRequestId() == requestId;
                } catch (Exception e) {
                    future.completeExceptionally(e);
                    return true;
                }
            },
            apu -> {
                try {
                    OpcuaMessageResponse response = (OpcuaMessageResponse) decodeOnce((OpcuaMessageResponse) apu.getMessage());
                    if (!sequenceValidator.test(response.getMessage().getSequenceHeader(), future)) {
                        unsubscribeQuietly(subRef);
                        return;
                    }
                    boolean done = accumulateChunkUntilFinal(chunkStorage, response.getChunk(), response.getMessage());
                    if (!done) {
                        return;
                    }
                    OpcuaMessageResponse merged = mergeChunks(chunkStorage, response, response.getMessage().getSequenceHeader(), chunkAssembler);
                    unsubscribeQuietly(subRef);

                    if (merged.getChunk().equals(FINAL)) {
                        logger.debug("Received response made of {} bytes for message id: {}, channel id:{}, token:{}",
                            merged.getLengthInBytes(), requestId, merged.getSecurityHeader().getSecureChannelId(),
                            merged.getSecurityHeader().getSecureTokenId()
                        );
                        securityHeader.set(merged.getSecurityHeader());

                        Payload message = merged.getMessage();
                        ExtensionObjectDefinition extensionObjectBody;
                        if (message instanceof ExtensiblePayload) {
                            extensionObjectBody = (((ExtensiblePayload) message).getPayload()).getBody();
                        } else {
                            try {
                                BinaryPayload binary = (BinaryPayload) message;
                                ReadBufferByteBased buffer = new ReadBufferByteBased(binary.getPayload(),
                                    PayloadConverter.LITTLE_ENDIAN);
                                extensionObjectBody = ExtensionObject.staticParse(buffer, false).getBody();
                            } catch (BufferException e) {
                                future.completeExceptionally(e);
                                return;
                            }
                        }

                        if (extensionObjectBody instanceof ServiceFault fault) {
                            future.completeExceptionally(toProtocolException(fault));
                        } else {
                            future.complete(extensionObjectBody);
                        }
                    }
                } catch (Exception e) {
                    unsubscribeQuietly(subRef);
                    future.completeExceptionally(e);
                }
            }
        );
        subRef.set(sub);

        future.orTimeout(timeoutMillis, java.util.concurrent.TimeUnit.MILLISECONDS)
            .exceptionally(error -> {
                if (error instanceof TimeoutException) {
                    unsubscribeQuietly(subRef);
                }
                return null;
            });

        for (MessagePDU chunk : chunks) {
            wire.sendToWire(new OpcuaAPU(chunk));
        }
        return future;
    }

    private <T> T mergeChunks(ChunkStorage chunkStorage, T source, SequenceHeader sequenceHeader, BiFunction<T, BinaryPayload, T> producer) {
        byte[] message = chunkStorage.get();
        return producer.apply(source,
            new BinaryPayload(
                sequenceHeader,
                message
            )
        );
    }

    private boolean accumulateChunkUntilFinal(ChunkStorage storage, ChunkType chunkType, Payload data) {
        if (ABORT.equals(chunkType)) {
            storage.reset();
            return true;
        }

        if (!(data instanceof BinaryPayload)) {
            throw new IllegalArgumentException("Unexpected payload type " + data.getClass());
        }
        storage.append(((BinaryPayload) data).getPayload());

        // Enforce the negotiated receive limits while accumulating chunks. Without this a malicious
        // or faulty server could stream an unbounded number of CONTINUE chunks (never sending a
        // FINAL), growing the in-memory buffer without bound until the client runs out of memory.
        // A limit of 0 means "no limit" per the OPC UA spec, so only enforce positive limits. It is
        // only 0 here when the operator switched it off: these are the client's own receive limits,
        // which the Acknowledge does not change (negotiateLimits).
        if (limits != null) {
            long maxChunkCount = limits.getMaxChunkCount();
            if (maxChunkCount > 0 && storage.count() > maxChunkCount) {
                storage.reset();
                throw new IllegalStateException("Received message exceeds the negotiated maximum chunk count of " + maxChunkCount);
            }
            long maxMessageSize = limits.getMaxMessageSize();
            if (maxMessageSize > 0 && storage.size() > maxMessageSize) {
                storage.reset();
                throw new IllegalStateException("Received message size " + storage.size()
                    + " exceeds the negotiated maximum message size of " + maxMessageSize + " bytes");
            }
        }

        return FINAL.equals(chunkType);
    }

    public void setLocalNonce(byte[] localNonce) {
        this.localNonce = localNonce;
    }

    // Generate a nonce used for setting up signing/encryption keys.
    byte[] createNonce() {
        return createNonce(securityPolicy.getNonceLength());
    }

    byte[] createNonce(int nonceLength) {
        byte[] nonce = new byte[nonceLength];
        NONCE_SOURCE.nextBytes(nonce);
        return nonce;
    }

    @Override
    public boolean isSymmetricEncryptionEnabled() {
        return messageSecurity == MessageSecurity.SIGN_ENCRYPT;
    }

    @Override
    public boolean isSymmetricSigningEnabled() {
        return (messageSecurity == MessageSecurity.SIGN_ENCRYPT || messageSecurity == MessageSecurity.SIGN);
    }

    static SecurityPolicy determineSecurityPolicy(OpcuaConfiguration configuration) {
        if (configuration.isDiscovery() && configuration.getServerCertificate() == null) {
            // Discovery is enabled and the sender certificate isn't known yet,
            // so the discovery phase always runs with security disabled.
            return SecurityPolicy.NONE;
        }

        return configuration.getSecurityPolicy();
    }

    static PlcProtocolException toProtocolException(ServiceFault fault) {
        if (fault.getResponseHeader() != null) {
            ResponseHeader responseHeader = fault.getResponseHeader();
            long statusCode = responseHeader.getServiceResult().getStatusCode();
            String statusName = OpcuaStatusCode.isDefined(statusCode) ? OpcuaStatusCode.enumForValue(statusCode).name() : "<unknown>";
            return new PlcProtocolException("Server returned error " + statusName + " (0x" + Long.toHexString(statusCode) + ")");
        }
        return new PlcProtocolException("Unexpected service fault");
    }

    @Override
    public OpcuaProtocolLimits getLimits() {
        return limits;
    }

    @Override
    public long getMaxRequestMessageSize() {
        return maxRequestMessageSize;
    }

    @Override
    public long getMaxRequestChunkCount() {
        return maxRequestChunkCount;
    }

    @Override
    public byte[] getLocalNonce() {
        return localNonce;
    }

    @Override
    public X509Certificate getLocalCertificate() {
        return localCertificate;
    }

    /**
     * Number of bytes the local certificate occupies in the asymmetric security header, i.e. the
     * whole certificate chain when there is one.
     */
    public int getLocalCertificateChainSize() {
        return localCertificateChainSize;
    }

    public void setRemoteNonce(byte[] remoteNonce) {
        this.remoteNonce = remoteNonce;
    }

    @Override
    public byte[] getRemoteNonce() {
        return remoteNonce;
    }

    @Override
    public X509Certificate getRemoteCertificate() {
        return remoteCertificate;
    }

    @Override
    public SecurityPolicy getSecurityPolicy() {
        return securityPolicy;
    }

    @Override
    public MessageSecurity getMessageSecurity() {
        return messageSecurity;
    }

    public byte[] encryptPassword(byte[] encodeablePassword, SecurityPolicy policy) {
        return encryptionHandler.encryptPassword(encodeablePassword, policy);
    }

    public void setSecurityHeader(SecurityHeader securityHeader) {
        this.securityHeader.set(securityHeader);
    }

    public SignatureData createUserTokenSignature(PrivateKey userPrivateKey, SecurityPolicy policy)
        throws GeneralSecurityException {
        return encryptionHandler.createUserTokenSignature(userPrivateKey, policy);
    }

    public SignatureData createClientSignature() throws GeneralSecurityException {
        return encryptionHandler.createClientSignature();
    }

    public void setRemoteCertificate(X509Certificate certificate) {
        this.remoteCertificate = certificate;
    }

    public RequestHeader createRequestHeader(long requestTimeout) {
        return createRequestHeader(requestTimeout, tm.getRequestHandle());
    }

    protected RequestHeader createRequestHeader(long requestTimeout, int requestHandle) {
        return new RequestHeader(
            new NodeId(authenticationToken.get()),
            getCurrentDateTime(),
            (long) requestHandle,
            0L,
            NULL_STRING,
            requestTimeout,
            NULL_EXTENSION_OBJECT
        );
    }

    public RequestHeader createRequestHeader() {
        return createRequestHeader(configuration.getRequestTimeout());
    }

    public static long getCurrentDateTime() {
        return (System.currentTimeMillis() * 10000) + EPOCH_OFFSET;
    }

    public void setAuthenticationToken(NodeIdTypeDefinition authenticationToken) {
        this.authenticationToken.set(authenticationToken);
    }

    public int getSecurityChannelId() {
        return Long.valueOf(securityHeader.get().getSecureChannelId()).intValue();
    }

    public int getRequestId() {
        return tm.getRequestHandle();
    }

}
