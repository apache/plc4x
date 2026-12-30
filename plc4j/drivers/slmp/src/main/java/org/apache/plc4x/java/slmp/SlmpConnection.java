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
package org.apache.plc4x.java.slmp;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.api.messages.PlcReadRequest;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.messages.PlcWriteRequest;
import org.apache.plc4x.java.api.messages.PlcWriteResponse;
import org.apache.plc4x.java.api.types.ConnectionStateChangeType;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.slmp.config.SlmpConfiguration;
import org.apache.plc4x.java.slmp.readwrite.SlmpMessage;
import org.apache.plc4x.java.slmp.readwrite.SlmpReadRequest;
import org.apache.plc4x.java.slmp.readwrite.SlmpRequestFrame3E;
import org.apache.plc4x.java.slmp.readwrite.SlmpResponseFrame3E;
import org.apache.plc4x.java.slmp.readwrite.SlmpWriteRequest;
import org.apache.plc4x.java.slmp.tag.SlmpTag;
import org.apache.plc4x.java.slmp.tag.SlmpTagHandler;
import org.apache.plc4x.java.utils.subscriptionemulation.PollingSubscriptionConnectionBase;
import org.apache.plc4x.java.spi.drivers.exceptions.MessageCodecException;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcReadRequest;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcReadResponse;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcWriteRequest;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcWriteResponse;
import org.apache.plc4x.java.spi.drivers.messages.items.DefaultPlcResponseItem;
import org.apache.plc4x.java.spi.drivers.messages.items.PlcResponseItem;
import org.apache.plc4x.java.spi.drivers.tags.PlcTagHandler;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.values.DefaultPlcValueHandler;
import org.apache.plc4x.java.spi.values.PlcValueHandler;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicReference;

public class SlmpConnection extends PollingSubscriptionConnectionBase<SlmpConfiguration> {

    private static final Logger LOGGER = LoggerFactory.getLogger(SlmpConnection.class);

    private SlmpMessageCodec messageCodec;
    private final AtomicReference<CompletableFuture<SlmpResponseFrame3E>> pendingResponse = new AtomicReference<>();

    public SlmpConnection(SlmpConfiguration configuration, TransportInstance<?> transportInstance, AuditLog auditLog) {
        super(configuration, transportInstance, auditLog);
    }

    @Override
    protected void onConnect() throws PlcConnectionException {
        validateConfiguration();
        messageCodec = new SlmpMessageCodec(transportInstance, this::handleIncomingMessage);
        startReceiving(() -> {
            try {
                messageCodec.processIncomingData();
            } catch (MessageCodecException e) {
                LOGGER.error("Error processing incoming SLMP data", e);
            }
        });
        fireConnectionStateChanged(ConnectionStateChangeType.CONNECTED, null);
        LOGGER.info("SLMP connection established");
    }

    /**
     * Validates configuration values that are consumed later without their own range check.
     * A connection string is already checked when it is read (the @Specified ranges of the generated
     * SlmpConfiguration); this covers a configuration built in code through its setters, which check
     * nothing.
     */
    private void validateConfiguration() throws PlcConnectionException {
        SlmpConfiguration configuration = getConfiguration();
        int monitoringTimer = configuration.getMonitoringTimer();
        if (monitoringTimer < 0 || monitoringTimer > 0xFFFF) {
            throw new PlcConnectionException("monitoring-timer must be in [0, 65535] but was " + monitoringTimer
                + " (it is serialized as an unsigned 16-bit field in the 3E frame)");
        }
        int requestTimeout = configuration.getRequestTimeout();
        if (requestTimeout <= 0) {
            throw new PlcConnectionException("request-timeout-ms must be > 0 ms but was " + requestTimeout
                + " (a non-positive value would time out every request immediately)");
        }
    }

    @Override
    public boolean isConnected() {
        return messageCodec != null && messageCodec.isOpen();
    }

    @Override
    public void close() throws Exception {
        stopReceiving();
        if (messageCodec != null) {
            messageCodec.close();
        }
        failPending(new PlcRuntimeException("Connection closed"));
        super.close();
        fireConnectionStateChanged(ConnectionStateChangeType.DISCONNECTED, null);
    }

    @Override
    protected void onTransportDisconnected(Throwable cause) {
        super.onTransportDisconnected(cause);
        fireConnectionStateChanged(ConnectionStateChangeType.CONNECTION_LOST,
            cause != null ? cause.getMessage() : "Connection closed by remote");
        failPending(new PlcRuntimeException(
            cause != null ? "Connection lost: " + cause.getMessage() : "Connection closed by remote", cause));
    }

    @Override
    protected PlcTagHandler getTagHandler() {
        return new SlmpTagHandler();
    }

    @Override
    protected PlcValueHandler getValueHandler() {
        return new DefaultPlcValueHandler();
    }

    @Override
    protected int getMaxConcurrentRequests() {
        return 1;
    }

    private void handleIncomingMessage(SlmpMessage message) {
        CompletableFuture<SlmpResponseFrame3E> future = pendingResponse.getAndSet(null);
        if (future == null) {
            LOGGER.warn("Received unsolicited SLMP message");
            return;
        }
        if (message instanceof SlmpResponseFrame3E response) {
            if (!future.complete(response)) {
                LOGGER.warn("Late SLMP response for an already-completed request dropped");
            }
        } else {
            future.completeExceptionally(new PlcRuntimeException("Unexpected SLMP message type: " + message));
        }
    }

    private void failPending(Throwable cause) {
        CompletableFuture<SlmpResponseFrame3E> future = pendingResponse.getAndSet(null);
        if (future != null) {
            future.completeExceptionally(cause);
        }
    }

    /**
     * Sends one 3E request and returns a future for its response. Because the 3E frame carries
     * no transaction/correlation id and {@link #getMaxConcurrentRequests()} is 1 (so
     * {@code executeThrottled} serializes I/O), a single {@code pendingResponse} slot suffices.
     * <p>
     * Caveat: if a request times out, a late response for it may arrive on the receiver thread
     * after the next request has installed its own slot, and would then be mis-attributed to that
     * next request. 3E cannot prevent this (no correlation key), so a timed-out request should be
     * treated as unreliable by the caller. For a timed-out WRITE in particular the device may
     * nevertheless have applied the write — the driver cannot tell — so blindly retrying a write
     * that returned REMOTE_ERROR may apply it twice.
     * <p>
     * All slot clean-up is identity-checked (compare-and-clear): the timeout callback runs on the
     * delayer thread and may run after the throttle has already released the next request (OpenJDK
     * completes dependents LIFO), so an unconditional clear could wipe the successor's freshly
     * installed slot and spuriously time it out too. The compare-and-clear is correct regardless
     * of that ordering.
     */
    private CompletableFuture<SlmpResponseFrame3E> sendRequest(SlmpRequestFrame3E request) {
        CompletableFuture<SlmpResponseFrame3E> responseFuture = new CompletableFuture<>();
        pendingResponse.set(responseFuture);
        try {
            messageCodec.send(request);
        } catch (MessageCodecException e) {
            pendingResponse.compareAndSet(responseFuture, null);
            responseFuture.completeExceptionally(new PlcRuntimeException("Failed to send SLMP request", e));
            return responseFuture;
        }
        responseFuture.orTimeout(getConfiguration().getRequestTimeout(), TimeUnit.MILLISECONDS)
            .whenComplete((r, e) -> {
                if (e instanceof TimeoutException) {
                    pendingResponse.compareAndSet(responseFuture, null);
                }
            });
        return responseFuture;
    }

    @Override
    protected CompletableFuture<PlcReadResponse> onRead(PlcReadRequest readRequest) {
        DefaultPlcReadRequest request = (DefaultPlcReadRequest) readRequest;

        LinkedHashMap<String, CompletableFuture<PlcResponseItem<PlcValue>>> tagFutures = new LinkedHashMap<>();
        CompletableFuture<Void> chain = CompletableFuture.completedFuture(null);
        for (String tagName : request.getTagNames()) {
            PlcResponseCode buildCode = request.getTagResponseCode(tagName);
            if (buildCode != null && buildCode != PlcResponseCode.OK) {
                // The builder already rejected this tag (unparseable address): echo its code
                // instead of dereferencing the null tag. Nothing is sent for this tag.
                tagFutures.put(tagName,
                    CompletableFuture.completedFuture(new DefaultPlcResponseItem<>(buildCode, null)));
                continue;
            }
            SlmpTag tag = (SlmpTag) request.getTag(tagName);
            CompletableFuture<PlcResponseItem<PlcValue>> tagFuture =
                chain.thenComposeAsync(v -> readSingleTag(tag));
            tagFutures.put(tagName, tagFuture);
            chain = tagFuture.handle((r, e) -> null);
        }

        CompletableFuture<Void> allDone =
            CompletableFuture.allOf(tagFutures.values().toArray(new CompletableFuture[0]));
        // handle, not thenApply: allOf completes exceptionally if ANY tag failed, but a failed
        // tag must still yield a response with that tag mapped to an error code below.
        return allDone.handle((v, anyTagFailure) -> {
            Map<String, PlcResponseItem<PlcValue>> items = new LinkedHashMap<>();
            for (Map.Entry<String, CompletableFuture<PlcResponseItem<PlcValue>>> e : tagFutures.entrySet()) {
                try {
                    items.put(e.getKey(), e.getValue().join());
                } catch (Exception ex) {
                    // Partial-failure isolation (v0): a transport/timeout error on one tag fails
                    // only that tag's entry rather than the whole request. A timeout is surfaced as
                    // REMOTE_ERROR (the device did not answer in time); any other failure is an
                    // INTERNAL_ERROR. See sendRequest() for the timeout/correlation caveat.
                    Throwable cause = (ex instanceof CompletionException && ex.getCause() != null)
                        ? ex.getCause() : ex;
                    PlcResponseCode code = (cause instanceof TimeoutException)
                        ? PlcResponseCode.REMOTE_ERROR : PlcResponseCode.INTERNAL_ERROR;
                    items.put(e.getKey(), new DefaultPlcResponseItem<>(code, null));
                }
            }
            return (PlcReadResponse) new DefaultPlcReadResponse(request, items);
        });
    }

    private CompletableFuture<PlcResponseItem<PlcValue>> readSingleTag(SlmpTag tag) {
        SlmpReadRequest data = new SlmpReadRequest(
            tag.getDeviceNumber(), tag.getDeviceCode(), tag.getNumberOfPoints());
        SlmpRequestFrame3E frame = new SlmpRequestFrame3E(
            getConfiguration().getMonitoringTimer(), 0x0401, 0x0000, data);
        return executeThrottled(() ->
            sendRequest(frame).thenApply(response ->
                SlmpResponseMapper.mapTag(tag, response.getEndCode(), response.getResponseData())));
    }

    @Override
    protected CompletableFuture<PlcWriteResponse> onWrite(PlcWriteRequest writeRequest) {
        // Structural mirror of onRead; see there for the handle-vs-thenApply and per-tag partial-failure-isolation rationale.
        // A tag that maps to REMOTE_ERROR after a timeout may still have been applied by the device; see sendRequest().
        DefaultPlcWriteRequest request = (DefaultPlcWriteRequest) writeRequest;
        LinkedHashMap<String, CompletableFuture<PlcResponseCode>> tagFutures = new LinkedHashMap<>();
        CompletableFuture<Void> chain = CompletableFuture.completedFuture(null);
        for (String tagName : request.getTagNames()) {
            PlcResponseCode buildCode = request.getTagResponseCode(tagName);
            if (buildCode != null && buildCode != PlcResponseCode.OK) {
                // The builder already rejected this tag (bad address or un-coercible value):
                // echo its code instead of dereferencing the null tag/value. Nothing is sent
                // for this tag.
                tagFutures.put(tagName, CompletableFuture.completedFuture(buildCode));
                continue;
            }
            SlmpTag tag = (SlmpTag) request.getTag(tagName);
            PlcValue value = request.getPlcValue(tagName);
            CompletableFuture<PlcResponseCode> tagFuture =
                chain.thenComposeAsync(v -> writeSingleTag(tag, value));
            tagFutures.put(tagName, tagFuture);
            chain = tagFuture.handle((r, e) -> null);
        }
        CompletableFuture<Void> allDone =
            CompletableFuture.allOf(tagFutures.values().toArray(new CompletableFuture[0]));
        return allDone.handle((v, anyTagFailure) -> {
            Map<String, PlcResponseCode> responseCodes = new LinkedHashMap<>();
            for (Map.Entry<String, CompletableFuture<PlcResponseCode>> e : tagFutures.entrySet()) {
                try {
                    responseCodes.put(e.getKey(), e.getValue().join());
                } catch (Exception ex) {
                    Throwable cause = (ex instanceof CompletionException && ex.getCause() != null)
                        ? ex.getCause() : ex;
                    PlcResponseCode code = (cause instanceof TimeoutException)
                        ? PlcResponseCode.REMOTE_ERROR : PlcResponseCode.INTERNAL_ERROR;
                    responseCodes.put(e.getKey(), code);
                }
            }
            return (PlcWriteResponse) new DefaultPlcWriteResponse(request, responseCodes);
        });
    }

    private CompletableFuture<PlcResponseCode> writeSingleTag(SlmpTag tag, PlcValue value) {
        byte[] payload = tag.getDataType().encode(value, tag.getQuantity(), tag.isExplicitRange());
        if (payload == null) {
            return CompletableFuture.completedFuture(PlcResponseCode.INVALID_DATA);
        }
        // Invariant: encode() returns exactly quantity*wordsPerElement*2 == numberOfPoints*2 bytes,
        // so the SlmpWriteRequest header word-count and payload length always agree (the generated
        // serialize path derives length from writeData.length, so this must hold by construction).
        SlmpWriteRequest data = new SlmpWriteRequest(
            tag.getDeviceNumber(), tag.getDeviceCode(), tag.getNumberOfPoints(), payload);
        SlmpRequestFrame3E frame = new SlmpRequestFrame3E(
            getConfiguration().getMonitoringTimer(), 0x1401, 0x0000, data);
        return executeThrottled(() ->
            sendRequest(frame).thenApply(response ->
                SlmpResponseMapper.mapWriteTag(tag, response.getEndCode(), response.getResponseData())));
    }
}
