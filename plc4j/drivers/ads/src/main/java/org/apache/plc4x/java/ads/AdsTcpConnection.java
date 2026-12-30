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
package org.apache.plc4x.java.ads;

import org.apache.plc4x.java.ads.configuration.AdsConfiguration;
import org.apache.plc4x.java.ads.discovery.readwrite.*;
import org.apache.plc4x.java.ads.discovery.readwrite.AmsNetId;
import org.apache.plc4x.java.ads.discovery.readwrite.Constants;
import org.apache.plc4x.java.ads.model.AdsSubscriptionHandle;
import org.apache.plc4x.java.ads.readwrite.*;
import org.apache.plc4x.java.ads.readwrite.AdsDataTypeArrayInfo;
import org.apache.plc4x.java.ads.resolution.ResolvedAdsTag;
import org.apache.plc4x.java.ads.resolution.TagResolver;
import org.apache.plc4x.java.ads.resolution.ValueDecoder;
import org.apache.plc4x.java.ads.resolution.ValueEncoder;
import org.apache.plc4x.java.ads.tag.AdsTag;
import org.apache.plc4x.java.ads.tag.AdsTagHandler;
import org.apache.plc4x.java.ads.tag.DirectAdsStringTag;
import org.apache.plc4x.java.ads.tag.DirectAdsTag;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.authentication.PlcUsernamePasswordAuthentication;
import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.api.exceptions.PlcException;
import org.apache.plc4x.java.api.exceptions.PlcInvalidTagException;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.api.messages.*;
import org.apache.plc4x.java.api.model.*;
import org.apache.plc4x.java.api.model.ArrayInfo;
import org.apache.plc4x.java.api.types.ConnectionStateChangeType;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.api.types.PlcSubscriptionType;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.drivers.ConnectionBase;
import org.apache.plc4x.java.spi.drivers.exceptions.MessageCodecException;
import org.apache.plc4x.java.spi.drivers.messages.*;
import org.apache.plc4x.java.spi.drivers.messages.items.DefaultPlcResponseItem;
import org.apache.plc4x.java.spi.drivers.messages.items.PlcResponseItem;
import org.apache.plc4x.java.spi.drivers.model.DefaultArrayInfo;
import org.apache.plc4x.java.spi.drivers.tags.PlcTagHandler;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.values.DefaultPlcValueHandler;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.apache.plc4x.java.spi.values.PlcUDINT;
import org.apache.plc4x.java.spi.values.PlcValueHandler;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.apache.plc4x.java.utils.auditlog.api.AuditLogEventType;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.*;
import java.util.ArrayList;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Consumer;
import java.util.stream.Collectors;

/**
 * ADS over TCP connection.
 *
 * <p>This is a direct port of the original Netty/SPI1-based AdsProtocolLogic to the SPI3
 * connection model — request/response correlation now happens via the invoke-id keyed
 * pendingRequests map, single-flight throttling via {@code executeThrottled} (max-concurrent = 1),
 * and unsolicited AdsDeviceNotificationRequest packets are dispatched directly to registered
 * subscription consumers.
 *
 * <p>Logic semantics (table loading, sum-up reads/writes, recursive subscribe/unsubscribe,
 * symbol/datatype invalidation on online-/symbol-version change, browse, route-setup) are
 * preserved from the original implementation, including its known TODOs around symbolic-tag
 * resolution.
 */
public class AdsTcpConnection extends ConnectionBase<AdsConfiguration> {

    private static final Logger LOGGER = LoggerFactory.getLogger(AdsTcpConnection.class);

    private final AtomicLong invokeIdGenerator = new AtomicLong(1);
    private AdsTcpMessageCodec messageCodec;
    private final Map<Long, CompletableFuture<AmsTCPPacket>> pendingRequests = new ConcurrentHashMap<>();

    private final Map<DefaultPlcConsumerRegistration, Consumer<PlcSubscriptionEvent>> consumers = new ConcurrentHashMap<>();
    private final ConcurrentHashMap<SymbolicAdsTag, CompletableFuture<Void>> pendingResolutionRequests = new ConcurrentHashMap<>();

    private String adsVersion;
    private String deviceName;
    /**
     * How many times in a row the tables are loaded again because the device changed its program
     * while they were being loaded, before the driver stops and reports it.
     */
    static final int MAX_RELOAD_ROUNDS = 5;

    // The versions the loaded tables belong to, the versions the device last reported, and the
    // state of a reload; all guarded by versionLock.
    private final Object versionLock = new Object();
    private int symbolVersion;
    private long onlineVersion;
    private int reportedSymbolVersion;
    private long reportedOnlineVersion;
    private boolean reloading;
    private int reloadRounds;
    // The tables are replaced as a whole when they are loaded again, never changed in place.
    private volatile Map<String, AdsSymbolTableEntry> symbolTable = new HashMap<>();
    private volatile Map<String, AdsDataTypeTableEntry> dataTypeTable = new HashMap<>();

    public AdsTcpConnection(AdsConfiguration configuration, TransportInstance<?> transportInstance, AuditLog auditLog) {
        super(configuration, transportInstance, auditLog);
    }

    @Override
    protected PlcTagHandler getTagHandler() {
        return new AdsTagHandler();
    }

    @Override
    protected PlcValueHandler getValueHandler() {
        return new DefaultPlcValueHandler();
    }

    @Override
    protected int getMaxConcurrentRequests() {
        return 1;
    }

    @Override
    public boolean isConnected() {
        return messageCodec != null && messageCodec.isOpen();
    }

    @Override
    protected void onConnect() throws PlcConnectionException {
        // chunk() rejects a non-positive group size, and onRead/onWrite call it on the caller's
        // thread - so an unusable cap would surface as an unchecked exception out of read()
        // rather than as a failed future. Reject it here, where the caller expects to be told.
        if (getConfiguration().getMaxSumCommandItems() < 1) {
            throw new PlcConnectionException("max-sum-command-items must be at least 1, got "
                + getConfiguration().getMaxSumCommandItems());
        }
        messageCodec = new AdsTcpMessageCodec(transportInstance, this::handleIncomingMessage);

        startReceiving(() -> {
            try {
                messageCodec.processIncomingData();
            } catch (MessageCodecException e) {
                LOGGER.error("Error processing incoming ADS data", e);
            }
        });

        // Step 1: optional AMS route setup if username/password authentication is provided.
        // (The original implementation triggered this from onConnect; we don't have access to
        //  authentication here as ConnectionBase doesn't propagate it. Skipping unless needed.)
        // If auth needed: see setupAmsRoute() — currently disabled because authentication is
        // not surfaced through the SPI3 ConnectionBase.

        // Step 2: when the configuration asks us to load the symbol/data-type tables, do so;
        //         otherwise mark the connection as connected immediately.
        if (!getConfiguration().isLoadSymbolAndDataTypeTables()) {
            fireConnectedAuditAndState();
            return;
        }

        try {
            doConnectHandshake().get(getConfiguration().getTimeoutRequest() * 5L, TimeUnit.MILLISECONDS);
        } catch (Exception e) {
            try {
                close();
            } catch (Exception ignored) {
                // ignore
            }
            throw new PlcConnectionException("Error during ADS connect handshake", e);
        }

        fireConnectedAuditAndState();
    }

    private void fireConnectedAuditAndState() {
        LOGGER.info("ADS TCP connection established");
        if (auditLog.isEnabled()) {
            auditLog.write(AuditLogEventType.CONNECT, "ADS TCP connection established");
        }
        fireConnectionStateChanged(ConnectionStateChangeType.CONNECTED, null);
    }

    private CompletableFuture<Void> doConnectHandshake() {
        // ReadDeviceInfo
        AmsPacket readDeviceInfoRequest = new AdsReadDeviceInfoRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId());

        return sendAmsRequest(readDeviceInfoRequest, AdsReadDeviceInfoResponse.class).thenCompose(readDeviceInfoResponse -> {
            if (readDeviceInfoResponse.getResult() != ReturnCode.OK) {
                return CompletableFuture.failedFuture(new PlcConnectionException(
                    "Error reading device info. Got: " + readDeviceInfoResponse.getResult()));
            }
            adsVersion = String.format("%d.%d.%d", readDeviceInfoResponse.getMajorVersion(),
                readDeviceInfoResponse.getMinorVersion(), readDeviceInfoResponse.getVersion());
            deviceName = new String(readDeviceInfoResponse.getDevice()).trim();

            // Read online version (sym-by-name "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt")
            AmsPacket readOnlineVersionRequest = new AdsReadWriteRequest(
                getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
                ReservedIndexGroups.ADSIGRP_SYM_VALBYNAME.getValue(), 0L, 4L, null,
                "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt".getBytes(StandardCharsets.UTF_8));
            return sendAmsRequest(readOnlineVersionRequest, AdsReadWriteResponse.class);
        }).thenCompose(readOnlineVersionResponse -> {
            if (readOnlineVersionResponse.getResult() != ReturnCode.OK) {
                return CompletableFuture.failedFuture(new PlcConnectionException(
                    "Error reading online version number. Got: " + readOnlineVersionResponse.getResult()));
            }
            try {
                long version = decodeOnlineVersion(readOnlineVersionResponse.getData());
                synchronized (versionLock) {
                    onlineVersion = version;
                    reportedOnlineVersion = version;
                }
            } catch (BufferException e) {
                return CompletableFuture.failedFuture(new PlcConnectionException(
                    "Error parsing online version number response.", e));
            }
            // Read symbol version (Group 0xF008, Offset 0, length 1)
            AmsPacket readSymbolVersionRequest = new AdsReadRequest(
                getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
                ReservedIndexGroups.ADSIGRP_SYM_VERSION.getValue(), 0L, 1L);
            return sendAmsRequest(readSymbolVersionRequest, AdsReadResponse.class);
        }).thenCompose(readSymbolVersionResponse -> {
            if (readSymbolVersionResponse.getResult() != ReturnCode.OK) {
                return CompletableFuture.failedFuture(new PlcConnectionException(
                    "Error reading symbol version number. Got: " + readSymbolVersionResponse.getResult()));
            }
            try {
                ReadBuffer rb = new ReadBufferByteBased(readSymbolVersionResponse.getData());
                int version = rb.readUnsignedInt(8, WithOption.WithUnsignedIntegerEncoding("unsigned-binary"));
                synchronized (versionLock) {
                    symbolVersion = version;
                    reportedSymbolVersion = version;
                }
            } catch (BufferException e) {
                return CompletableFuture.failedFuture(new PlcConnectionException(
                    "Error parsing symbol version number response.", e));
            }
            LOGGER.debug("Fetching sizes of symbol and datatype table sizes.");
            return readSymbolTableAndDatatypeTable().thenCompose(unused -> subscribeToVersionChanges());
        });
    }

    static long decodeOnlineVersion(byte[] data) throws BufferException {
        ReadBuffer rb = new ReadBufferByteBased(data, WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        return rb.readUnsignedLong(32, WithOption.WithUnsignedIntegerEncoding("unsigned-binary"));
    }

    private CompletableFuture<Void> readSymbolTableAndDatatypeTable() {
        // Read sizes
        AmsPacket sizesRequest = new AdsReadRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
            ReservedIndexGroups.ADSIGRP_SYMBOL_AND_DATA_TYPE_SIZES.getValue(), 0L, 24L);

        return sendAmsRequest(sizesRequest, AdsReadResponse.class).thenCompose(sizesResponse -> {
            if (sizesResponse.getResult() != ReturnCode.OK) {
                return CompletableFuture.failedFuture(new PlcException(
                    "Reading data type and symbol table sizes failed: " + sizesResponse.getResult()));
            }
            final AdsTableSizes sizes;
            try {
                ReadBuffer readBuffer = new ReadBufferByteBased(sizesResponse.getData());
                sizes = AdsTableSizes.staticParse(readBuffer);
            } catch (BufferException e) {
                return CompletableFuture.failedFuture(new PlcException("Error loading the table sizes", e));
            }
            LOGGER.debug("PLC contains {} symbols and {} data-types", sizes.getSymbolCount(), sizes.getDataTypeCount());

            // Read data type table
            AmsPacket dataTypeRequest = new AdsReadRequest(
                getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
                ReservedIndexGroups.ADSIGRP_DATA_TYPE_TABLE_UPLOAD.getValue(), 0L, sizes.getDataTypeLength());
            return sendAmsRequest(dataTypeRequest, AdsReadResponse.class).thenCompose(dataTypeResponse -> {
                if (dataTypeResponse.getResult() != ReturnCode.OK) {
                    return CompletableFuture.failedFuture(new PlcException(
                        "Reading data type table failed: " + dataTypeResponse.getResult()));
                }
                ReadBuffer rb = new ReadBufferByteBased(dataTypeResponse.getData());
                Map<String, AdsDataTypeTableEntry> newDataTypeTable = new HashMap<>();
                for (int i = 0; i < sizes.getDataTypeCount(); i++) {
                    try {
                        AdsDataTypeTableEntry entry = AdsDataTypeTableEntry.staticParse(
                            rb, getConfiguration().getMaxDataTypeTableDepth());
                        newDataTypeTable.put(entry.getMainName(), entry);
                    } catch (BufferException e) {
                        return CompletableFuture.failedFuture(new RuntimeException(e));
                    }
                }

                // Read symbol table
                AmsPacket symbolRequest = new AdsReadRequest(
                    getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                    getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
                    ReservedIndexGroups.ADSIGRP_SYM_UPLOAD.getValue(), 0L, sizes.getSymbolLength());
                return sendAmsRequest(symbolRequest, AdsReadResponse.class).thenCompose(symbolResponse -> {
                    if (symbolResponse.getResult() != ReturnCode.OK) {
                        return CompletableFuture.failedFuture(new PlcException(
                            "Reading symbol table failed: " + symbolResponse.getResult()));
                    }
                    ReadBuffer rb2 = new ReadBufferByteBased(symbolResponse.getData());
                    Map<String, AdsSymbolTableEntry> newSymbolTable = new HashMap<>();
                    for (int i = 0; i < sizes.getSymbolCount(); i++) {
                        try {
                            AdsSymbolTableEntry entry = AdsSymbolTableEntry.staticParse(rb2);
                            newSymbolTable.put(entry.getName(), entry);
                        } catch (BufferException e) {
                            return CompletableFuture.failedFuture(new RuntimeException(e));
                        }
                    }
                    // Replaced as a whole: what the device no longer declares is gone.
                    dataTypeTable = newDataTypeTable;
                    symbolTable = newSymbolTable;
                    return CompletableFuture.completedFuture(null);
                });
            });
        });
    }

    /**
     * Subscribes, once per connection, to the online version (counting online changes) and the
     * symbol version (counting downloads) of the device, which tell when the tables are to be
     * loaded again.
     */
    private CompletableFuture<Void> subscribeToVersionChanges() {
        LinkedHashMap<String, PlcSubscriptionTag> subTags = new LinkedHashMap<>();
        subTags.put("onlineVersion", new DefaultPlcSubscriptionTag(
            PlcSubscriptionType.CHANGE_OF_STATE,
            new SymbolicAdsTag("TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt",
                PlcValueType.UDINT, Collections.emptyList()),
            java.time.Duration.ofMillis(1000)));
        subTags.put("symbolVersion", new DefaultPlcSubscriptionTag(
            PlcSubscriptionType.CHANGE_OF_STATE,
            new DirectAdsTag(0xF008, 0x0000, "USINT", 1),
            java.time.Duration.ofMillis(1000)));

        Consumer<PlcSubscriptionEvent> consumer = ev -> {
            for (String tagName : ev.getTagNames()) {
                if (ev.getResponseCode(tagName) != PlcResponseCode.OK) {
                    continue;
                }
                long version = ev.getPlcValue(tagName).getLong();
                onVersionReported(tagName.equals("onlineVersion"), version);
            }
        };

        DefaultPlcSubscriptionRequest bootstrapReq = new DefaultPlcSubscriptionRequest(
            this, subTags, consumer, Collections.emptyMap());
        return subscribe(bootstrapReq).thenAccept(resp -> {
            // Wire up the global consumer to the returned handles.
            registerConsumer(consumer, resp.getSubscriptionHandles());
        });
    }

    /**
     * Notes a version the device reported and loads the tables again when it is not the one they
     * belong to. A version reported while they are loaded is taken up when that load is done.
     */
    private void onVersionReported(boolean online, long version) {
        synchronized (versionLock) {
            if (online) {
                reportedOnlineVersion = version;
            } else {
                reportedSymbolVersion = (int) version;
            }
            if (reloading || !tablesOutdated()) {
                return;
            }
            LOGGER.info("Detected change of the '{}', reloading the data type and symbol tables.",
                online ? "online-version" : "symbol-version");
            reloading = true;
            reloadRounds = 0;
            startReloadRound();
        }
    }

    private boolean tablesOutdated() {
        synchronized (versionLock) {
            return reportedOnlineVersion != onlineVersion || reportedSymbolVersion != symbolVersion;
        }
    }

    private void startReloadRound() {
        synchronized (versionLock) {
            reloadRounds++;
            long targetOnlineVersion = reportedOnlineVersion;
            int targetSymbolVersion = reportedSymbolVersion;
            readSymbolTableAndDatatypeTable().whenComplete((unused, error) ->
                reloadRoundDone(targetOnlineVersion, targetSymbolVersion, error));
        }
    }

    /**
     * Ends a reload round. The tables now belong to the versions reported when it started; when the
     * device reported others meanwhile, they are loaded again - at most {@link #MAX_RELOAD_ROUNDS}
     * times in a row, so that a device that keeps changing does not keep the driver loading.
     */
    private void reloadRoundDone(long targetOnlineVersion, int targetSymbolVersion, Throwable error) {
        synchronized (versionLock) {
            if (error != null) {
                LOGGER.error("Error reloading data type and symbol data", error);
                reloading = false;
                return;
            }
            onlineVersion = targetOnlineVersion;
            symbolVersion = targetSymbolVersion;
            if (!tablesOutdated()) {
                reloading = false;
                return;
            }
            if (reloadRounds >= MAX_RELOAD_ROUNDS) {
                LOGGER.error("The device changed its program each of the {} times its data type and symbol tables"
                    + " were loaded: stopped loading them. They may not match the device until it reports its next"
                    + " change.", reloadRounds);
                reloading = false;
                return;
            }
            startReloadRound();
        }
    }

    @Override
    public void close() throws Exception {
        stopReceiving();
        if (messageCodec != null) {
            messageCodec.close();
        }
        pendingRequests.values().forEach(future ->
            future.completeExceptionally(new PlcRuntimeException("Connection closed")));
        pendingRequests.clear();
        super.close();
        LOGGER.info("ADS TCP connection closed");
        fireConnectionStateChanged(ConnectionStateChangeType.DISCONNECTED, null);
    }

    @Override
    protected void onTransportDisconnected(Throwable cause) {
        super.onTransportDisconnected(cause);
        fireConnectionStateChanged(ConnectionStateChangeType.CONNECTION_LOST,
            cause != null ? cause.getMessage() : "Connection closed by remote");

        PlcRuntimeException exception = new PlcRuntimeException(
            cause != null ? "Connection lost: " + cause.getMessage() : "Connection closed by remote", cause);
        if (!pendingRequests.isEmpty()) {
            LOGGER.warn("Failing {} pending requests due to transport disconnect", pendingRequests.size());
            pendingRequests.values().forEach(f -> f.completeExceptionally(exception));
            pendingRequests.clear();
        }
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Request/response correlation
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    private long getInvokeId() {
        long invokeId = invokeIdGenerator.getAndIncrement();
        if (invokeIdGenerator.get() == 0xFFFFFFFFL) {
            invokeIdGenerator.set(1);
        }
        return invokeId;
    }

    private void handleIncomingMessage(AmsTCPPacket packet) {
        AmsPacket userdata = packet.getUserdata();

        // Unsolicited device-notification: dispatch to consumers.
        if (userdata instanceof AdsDeviceNotificationRequest notification) {
            try {
                dispatchDeviceNotification(notification);
            } catch (Exception e) {
                LOGGER.error("Error dispatching ADS device notification", e);
            }
            return;
        }

        long invokeId = userdata.getInvokeId();
        if (auditLog.isEnabled()) {
            auditLog.write(AuditLogEventType.INCOMING_MESSAGE, "Received ADS response, invokeId=" + invokeId);
        }
        CompletableFuture<AmsTCPPacket> future = pendingRequests.remove(invokeId);
        // (An answer with error code OK but a command id the mspec does not list is parsed as an
        // AdsErrorResponse too; it carries no error and is left to the caller's type check.)
        if (future != null && userdata instanceof AdsErrorResponse errorResponse
            && errorResponse.getErrorCode() != ReturnCode.OK) {
            // An AMS router that cannot deliver a request (unknown target net id or port, ...)
            // answers it with an AMS error code instead of an ADS response; every answer with
            // an AMS error code is parsed as an AdsErrorResponse. The code is what tells the user
            // what is wrong, so the request fails with it.
            future.completeExceptionally(new PlcException(describeAmsError(errorResponse.getErrorCode())));
        } else if (future != null) {
            future.complete(packet);
        } else {
            LOGGER.warn("Received response for unknown invoke ID: {}", invokeId);
        }
    }

    private static String describeAmsError(ReturnCode errorCode) {
        if (errorCode == null) {
            // The parser keeps no raw value for a code the ReturnCode enum does not list.
            return "The request was answered with an AMS error code PLC4X does not know";
        }
        return String.format("The request was answered with AMS error %s (0x%X)", errorCode.name(), errorCode.getValue());
    }

    private CompletableFuture<AmsTCPPacket> sendAmsTCPPacket(AmsTCPPacket request, long invokeId) {
        CompletableFuture<AmsTCPPacket> response = new CompletableFuture<>();
        pendingRequests.put(invokeId, response);
        try {
            if (auditLog.isEnabled()) {
                auditLog.write(AuditLogEventType.OUTGOING_MESSAGE, "Sending ADS request, invokeId=" + invokeId);
            }
            messageCodec.send(request);
        } catch (MessageCodecException e) {
            pendingRequests.remove(invokeId);
            response.completeExceptionally(new PlcRuntimeException("Failed to send request", e));
            return response;
        }
        long timeoutMs = getConfiguration().getTimeoutRequest();
        response.orTimeout(timeoutMs, TimeUnit.MILLISECONDS).whenComplete((r, e) -> {
            if (e instanceof TimeoutException) {
                pendingRequests.remove(invokeId);
            }
        });
        return response;
    }

    @SuppressWarnings("unchecked")
    private <T extends AmsPacket> CompletableFuture<T> sendAmsRequest(AmsPacket request, Class<T> expectedResponseType) {
        long invokeId = request.getInvokeId();
        AmsTCPPacket tcpPacket = new AmsTCPPacket(request);
        return executeThrottled(() -> sendAmsTCPPacket(tcpPacket, invokeId).thenApply(resp -> {
            AmsPacket userdata = resp.getUserdata();
            if (!expectedResponseType.isInstance(userdata)) {
                throw new PlcRuntimeException("Unexpected response type: " + userdata.getClass().getSimpleName()
                    + " (expected " + expectedResponseType.getSimpleName() + ")");
            }
            return (T) userdata;
        }));
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Ping
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @Override
    protected CompletableFuture<PlcPingResponse> onPing(PlcPingRequest pingRequest) {
        AmsPacket pingPacket = new AdsReadDeviceInfoRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId());
        return sendAmsRequest(pingPacket, AdsReadDeviceInfoResponse.class)
            .thenApply(r -> (PlcPingResponse) new DefaultPlcPingResponse(pingRequest, PlcResponseCode.OK));
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Read
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @Override
    protected CompletableFuture<PlcReadResponse> onRead(PlcReadRequest readRequest) {
        // Resolve every tag against the currently-loaded symbol/data-type tables. We don't go
        // through the legacy ADSIGRP_SYM_HNDBYNAME round-trip — direct (group, offset, size)
        // resolution from the locally-cached tables is enough and lets us support the full
        // path syntax (".field", "[i]", multi-dim, mixed).
        TagResolver resolver = new TagResolver(symbolTable, dataTypeTable,
            getConfiguration().isLoadSymbolAndDataTypeTables());
        Map<String, ResolvedAdsTag> resolved = new LinkedHashMap<>();
        Map<String, PlcResponseCode> initialFailures = new HashMap<>();
        for (String tagName : readRequest.getTagNames()) {
            PlcTag tag = readRequest.getTag(tagName);
            try {
                resolved.put(tagName, resolveForReadOrWrite(resolver, tag));
            } catch (PlcInvalidTagException e) {
                LOGGER.debug("Cannot resolve tag {}: {}", tagName, e.getMessage());
                initialFailures.put(tagName, PlcResponseCode.INVALID_ADDRESS);
            } catch (Exception e) {
                LOGGER.warn("Error resolving tag {}", tagName, e);
                initialFailures.put(tagName, PlcResponseCode.INTERNAL_ERROR);
            }
        }
        if (resolved.isEmpty()) {
            return CompletableFuture.completedFuture(buildFailureReadResponse(readRequest, initialFailures));
        }
        return executeRead(readRequest, resolved, initialFailures);
    }

    private ResolvedAdsTag resolveForReadOrWrite(TagResolver resolver, PlcTag tag) {
        return switch (tag) {
            case null -> throw new PlcInvalidTagException("Tag could not be parsed");
            case SymbolicAdsTag s -> resolver.resolve(s);
            case DirectAdsStringTag s -> TagResolver.withDirectSelection(new ResolvedAdsTag(s.getIndexGroup(), s.getIndexOffset(),
                computeDirectSize(s.getPlcDataType(), s.getStringLength(), s.getNumberOfElements()),
                s.getPlcDataType(), TagResolver.plcValueTypeForName(s.getPlcDataType(), null),
                s.getStringLength(), Collections.emptyList()), s.getArrayInfo());
            case DirectAdsTag d -> TagResolver.withDirectSelection(new ResolvedAdsTag(d.getIndexGroup(), d.getIndexOffset(),
                computeDirectSize(d.getPlcDataType(), 0, d.getNumberOfElements()),
                d.getPlcDataType(), TagResolver.plcValueTypeForName(d.getPlcDataType(), null),
                0, Collections.emptyList()), d.getArrayInfo());
            default -> throw new PlcInvalidTagException("Unsupported tag type: " + tag.getClass().getName());
        };
    }

    private long computeDirectSize(String typeName, int stringLength, int numberOfElements) {
        Optional<AdsDataTypeTableEntry> dt = getDataTypeTableEntry(typeName);
        long size = dt.map(AdsDataTypeTableEntry::getSize).orElseGet(() -> {
            if ("STRING".equals(typeName)) return (long) (stringLength + 1);
            if ("WSTRING".equals(typeName)) return (long) (stringLength + 1) * 2;
            try {
                return (long) AdsDataType.valueOf(typeName).getNumBytes();
            } catch (IllegalArgumentException ignored) {
                return 0L;
            }
        });
        return size * Math.max(1, numberOfElements);
    }

    private PlcReadResponse buildFailureReadResponse(PlcReadRequest req, Map<String, PlcResponseCode> codes) {
        Map<String, PlcResponseItem<PlcValue>> values = new LinkedHashMap<>();
        for (String name : req.getTagNames()) {
            PlcResponseCode code = codes.getOrDefault(name, PlcResponseCode.INTERNAL_ERROR);
            values.put(name, new DefaultPlcResponseItem<>(code, null));
        }
        return new DefaultPlcReadResponse(req, values);
    }

    private CompletableFuture<PlcReadResponse> executeRead(PlcReadRequest readRequest,
                                                           Map<String, ResolvedAdsTag> resolved,
                                                           Map<String, PlcResponseCode> initialFailures) {
        if (resolved.size() == 1) {
            Map.Entry<String, ResolvedAdsTag> only = resolved.entrySet().iterator().next();
            return singleRead(readRequest, only.getKey(), only.getValue(), initialFailures);
        }
        return multiRead(readRequest, resolved, initialFailures);
    }

    private CompletableFuture<PlcReadResponse> singleRead(PlcReadRequest readRequest,
                                                          String tagName, ResolvedAdsTag tag,
                                                          Map<String, PlcResponseCode> initialFailures) {
        AmsPacket request = new AdsReadRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(),
            ReturnCode.OK, getInvokeId(),
            tag.indexGroup(), tag.indexOffset(), tag.sizeInBytes());

        return sendAmsRequest(request, AdsReadResponse.class).thenApply(response -> {
            Map<String, PlcResponseItem<PlcValue>> values = new LinkedHashMap<>();
            for (String name : readRequest.getTagNames()) {
                if (initialFailures.containsKey(name)) {
                    values.put(name, new DefaultPlcResponseItem<>(initialFailures.get(name), null));
                    continue;
                }
                if (!name.equals(tagName)) {
                    // Shouldn't happen — single-read path means exactly one resolved tag.
                    values.put(name, new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null));
                    continue;
                }
                if (response.getResult() != ReturnCode.OK) {
                    values.put(name, new DefaultPlcResponseItem<>(parsePlcResponseCode(response.getResult()), null));
                    continue;
                }
                values.put(name, decodePayload(tag, response.getData()));
            }
            return new DefaultPlcReadResponse(readRequest, values);
        });
    }

    private CompletableFuture<PlcReadResponse> multiRead(PlcReadRequest readRequest,
                                                         Map<String, ResolvedAdsTag> resolved,
                                                         Map<String, PlcResponseCode> initialFailures) {
        // Tags participating in the sum-up read, in request order.
        List<String> orderedNames = readRequest.getTagNames().stream()
            .filter(resolved::containsKey).toList();

        // Cap the number of sub-commands per sum command: send consecutive groups of at most
        // max-sum-command-items sequentially and merge the per-group results.
        // thenComposeAsync, not thenCompose: the previous group's stage completes on the driver's
        // receive thread, so composing synchronously would build and write the next sum command
        // from that callback. The throttle itself no longer blocks the caller, so this is about
        // where the work runs, not about a parked permit.
        // Failure granularity: a group-level ReturnCode != OK fails only that group's tags; the
        // other groups still return their real results. For a single group the outcome is the
        // previous all-or-nothing behaviour, except that an unparseable sum response no longer
        // overwrites tags that had already failed to resolve with INTERNAL_ERROR.
        CompletableFuture<Map<String, PlcResponseItem<PlcValue>>> merged =
            CompletableFuture.completedFuture(new LinkedHashMap<>());
        for (List<String> groupNames : chunk(orderedNames, getConfiguration().getMaxSumCommandItems())) {
            merged = merged.thenComposeAsync(accumulated ->
                multiReadChunk(groupNames, resolved).thenApply(groupValues -> {
                    accumulated.putAll(groupValues);
                    return accumulated;
                }));
        }

        return merged.thenApply(accumulated -> assembleReadResponse(readRequest, initialFailures, accumulated));
    }

    private CompletableFuture<Map<String, PlcResponseItem<PlcValue>>> multiReadChunk(List<String> groupNames,
                                                                                     Map<String, ResolvedAdsTag> resolved) {
        long expectedDataSize = groupNames.stream()
            .mapToLong(n -> 4L + resolved.get(n).sizeInBytes())  // 4-byte per-item return code + data
            .sum();

        AmsPacket request = new AdsReadWriteRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(),
            ReturnCode.OK, getInvokeId(),
            ReservedIndexGroups.ADSIGRP_MULTIPLE_READ.getValue(), (long) groupNames.size(),
            expectedDataSize,
            groupNames.stream().map(n -> {
                ResolvedAdsTag t = resolved.get(n);
                return new AdsMultiRequestItemRead(t.indexGroup(), t.indexOffset(), t.sizeInBytes());
            }).collect(Collectors.toList()),
            null);

        return sendAmsRequest(request, AdsReadWriteResponse.class).thenApply(response -> {
            Map<String, PlcResponseItem<PlcValue>> values = new LinkedHashMap<>();
            if (response.getResult() != ReturnCode.OK) {
                PlcResponseCode code = parsePlcResponseCode(response.getResult());
                for (String name : groupNames) {
                    values.put(name, new DefaultPlcResponseItem<>(code, null));
                }
                return values;
            }

            // Sum-up response layout: N x ReturnCode (4 bytes each), then concatenated data.
            byte[] data = response.getData();
            ReadBufferByteBased rb = newLittleEndianBuffer(data);
            // Read per-item return codes.
            Map<String, ReturnCode> resultPerTag = new LinkedHashMap<>();
            try {
                for (String n : groupNames) {
                    resultPerTag.put(n, ReturnCode.enumForValue(rb.readUnsignedLong(32)));
                }
            } catch (BufferException e) {
                for (String name : groupNames) {
                    values.put(name, new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null));
                }
                return values;
            }
            // Now decode each item's payload — for items whose result wasn't OK, we still need
            // to advance the cursor by sizeInBytes to keep alignment for the rest.
            for (String name : groupNames) {
                ResolvedAdsTag tag = resolved.get(name);
                ReturnCode code = resultPerTag.get(name);
                if (code != ReturnCode.OK) {
                    skipBytes(rb, tag.sizeInBytes());
                    values.put(name, new DefaultPlcResponseItem<>(parsePlcResponseCode(code), null));
                    continue;
                }
                try {
                    int posBefore = rb.getPositionInBits() / 8;
                    // Each item decodes out of its own slot: the data of the items after it does
                    // not let it decode more.
                    PlcValue v = new ValueDecoder(dataTypeTable).decode(rb, tag, tag.sizeInBytes());
                    int consumed = (rb.getPositionInBits() / 8) - posBefore;
                    long expected = tag.sizeInBytes();
                    if (consumed < expected) {
                        // Top up to match the per-item size to stay aligned.
                        skipBytes(rb, expected - consumed);
                    }
                    values.put(name, new DefaultPlcResponseItem<>(PlcResponseCode.OK, v));
                } catch (Exception e) {
                    LOGGER.warn("Error decoding tag {}", name, e);
                    skipBytes(rb, tag.sizeInBytes());
                    values.put(name, new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null));
                }
            }
            return values;
        });
    }

    /**
     * Merges the per-group read results into one response. A tag that failed before the request
     * went out keeps that failure code, a tag that was sent but came back in no group is reported
     * as {@code INTERNAL_ERROR}, and the response follows the order the caller asked in rather
     * than the order the groups completed.
     */
    static PlcReadResponse assembleReadResponse(PlcReadRequest readRequest,
                                                Map<String, PlcResponseCode> initialFailures,
                                                Map<String, PlcResponseItem<PlcValue>> accumulated) {
        Map<String, PlcResponseItem<PlcValue>> values = new LinkedHashMap<>();
        for (String name : readRequest.getTagNames()) {
            if (initialFailures.containsKey(name)) {
                values.put(name, new DefaultPlcResponseItem<>(initialFailures.get(name), null));
                continue;
            }
            values.put(name, accumulated.getOrDefault(name,
                new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null)));
        }
        return new DefaultPlcReadResponse(readRequest, values);
    }

    /** The write side of {@link #assembleReadResponse}, with the same three rules. */
    static PlcWriteResponse assembleWriteResponse(PlcWriteRequest writeRequest,
                                                  Map<String, PlcResponseCode> initialFailures,
                                                  Map<String, PlcResponseCode> accumulated) {
        Map<String, PlcResponseCode> codes = new LinkedHashMap<>();
        for (String name : writeRequest.getTagNames()) {
            if (initialFailures.containsKey(name)) {
                codes.put(name, initialFailures.get(name));
            } else {
                codes.put(name, accumulated.getOrDefault(name, PlcResponseCode.INTERNAL_ERROR));
            }
        }
        return new DefaultPlcWriteResponse(writeRequest, codes);
    }

    /**
     * Partitions {@code items} into consecutive sub-lists of at most {@code maxPerChunk}
     * elements, preserving order. An empty input yields an empty list of chunks. The chunks are
     * copies rather than {@code subList} views because they outlive the loop in the async chain;
     * both current call sites pass a list nobody mutates, so that is belt and braces.
     */
    static <T> List<List<T>> chunk(List<T> items, int maxPerChunk) {
        if (maxPerChunk <= 0) {
            throw new IllegalArgumentException("maxPerChunk must be positive, got " + maxPerChunk);
        }
        List<List<T>> chunks = new ArrayList<>(Math.ceilDiv(items.size(), maxPerChunk));
        for (int i = 0; i < items.size(); i += maxPerChunk) {
            // Defensive copy rather than a subList view: the chunks are captured in async
            // lambdas and outlive this loop. Both call sites pass a list nobody mutates, so
            // this is belt and braces.
            chunks.add(new ArrayList<>(items.subList(i, Math.min(i + maxPerChunk, items.size()))));
        }
        return chunks;
    }

    private PlcResponseItem<PlcValue> decodePayload(ResolvedAdsTag tag, byte[] data) {
        try {
            ReadBufferByteBased rb = newLittleEndianBuffer(data);
            PlcValue v = new ValueDecoder(dataTypeTable).decode(rb, tag);
            return new DefaultPlcResponseItem<>(PlcResponseCode.OK, v);
        } catch (Exception e) {
            LOGGER.warn("Error decoding response", e);
            return new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null);
        }
    }

    private static ReadBufferByteBased newLittleEndianBuffer(byte[] data) {
        return new ReadBufferByteBased(data,
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
    }

    private static void skipBytes(ReadBuffer rb, long bytes) {
        try {
            if (bytes > 0) rb.readBits((int) bytes * 8);
        } catch (BufferException ignored) {
            // best-effort; cursor remains where it was
        }
    }

    private PlcResponseCode parsePlcResponseCode(ReturnCode adsResult) {
        if (adsResult == ReturnCode.OK) return PlcResponseCode.OK;
        if (adsResult == ReturnCode.ADSERR_DEVICE_SYMBOLNOTFOUND) return PlcResponseCode.INVALID_ADDRESS;
        return PlcResponseCode.INTERNAL_ERROR;
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Write
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @Override
    protected CompletableFuture<PlcWriteResponse> onWrite(PlcWriteRequest writeRequest) {
        TagResolver resolver = new TagResolver(symbolTable, dataTypeTable,
            getConfiguration().isLoadSymbolAndDataTypeTables());
        Map<String, ResolvedAdsTag> resolved = new LinkedHashMap<>();
        Map<String, PlcResponseCode> initialFailures = new HashMap<>();
        for (String tagName : writeRequest.getTagNames()) {
            PlcTag tag = writeRequest.getTag(tagName);
            try {
                resolved.put(tagName, resolveForReadOrWrite(resolver, tag));
            } catch (PlcInvalidTagException e) {
                LOGGER.debug("Cannot resolve tag {}: {}", tagName, e.getMessage());
                initialFailures.put(tagName, PlcResponseCode.INVALID_ADDRESS);
            } catch (Exception e) {
                LOGGER.warn("Error resolving tag {}", tagName, e);
                initialFailures.put(tagName, PlcResponseCode.INTERNAL_ERROR);
            }
        }
        if (resolved.isEmpty()) {
            Map<String, PlcResponseCode> codes = new LinkedHashMap<>();
            for (String name : writeRequest.getTagNames()) {
                codes.put(name, initialFailures.getOrDefault(name, PlcResponseCode.INTERNAL_ERROR));
            }
            return CompletableFuture.completedFuture(new DefaultPlcWriteResponse(writeRequest, codes));
        }
        return executeWrite(writeRequest, resolved, initialFailures);
    }

    private CompletableFuture<PlcWriteResponse> executeWrite(PlcWriteRequest writeRequest,
                                                             Map<String, ResolvedAdsTag> resolved,
                                                             Map<String, PlcResponseCode> initialFailures) {
        // Serialize each tag's payload up-front so we can size the request accurately and
        // surface serialization failures cleanly before going on the wire.
        Map<String, byte[]> serialized = new LinkedHashMap<>();
        for (Map.Entry<String, ResolvedAdsTag> e : resolved.entrySet()) {
            String name = e.getKey();
            ResolvedAdsTag tag = e.getValue();
            try {
                serialized.put(name, serializeValue(dataTypeTable, tag, writeRequest.getPlcValue(name)));
            } catch (Exception ex) {
                LOGGER.warn("Error serializing tag {}", name, ex);
                initialFailures.put(name, PlcResponseCode.INVALID_DATA);
            }
        }
        // Drop any that failed to serialize.
        serialized.keySet().forEach(name -> {
            if (initialFailures.containsKey(name)) {
                serialized.remove(name);
            }
        });
        if (serialized.isEmpty()) {
            Map<String, PlcResponseCode> codes = new LinkedHashMap<>();
            for (String name : writeRequest.getTagNames()) {
                codes.put(name, initialFailures.getOrDefault(name, PlcResponseCode.INTERNAL_ERROR));
            }
            return CompletableFuture.completedFuture(new DefaultPlcWriteResponse(writeRequest, codes));
        }
        if (serialized.size() == 1) {
            Map.Entry<String, byte[]> only = serialized.entrySet().iterator().next();
            return singleWrite(writeRequest, only.getKey(), resolved.get(only.getKey()), only.getValue(), initialFailures);
        }
        return multiWrite(writeRequest, resolved, serialized, initialFailures);
    }

    static byte[] serializeValue(Map<String, AdsDataTypeTableEntry> dataTypeTable, ResolvedAdsTag tag,
                                 PlcValue value) throws BufferException {
        if (value == null) {
            throw new BufferException("Null PlcValue for tag");
        }
        // The size comes from the device's symbol or data type table: it is checked against what
        // a value can take before the buffer is allocated.
        if (tag.sizeInBytes() < 0 || tag.sizeInBytes() > ValueEncoder.MAX_VALUE_SIZE) {
            throw new BufferException("A value of " + tag.sizeInBytes() + " bytes does not fit in one AMS/TCP frame of "
                + ValueEncoder.MAX_VALUE_SIZE + " bytes");
        }
        WriteBufferByteBased wb = new WriteBufferByteBased(new byte[(int) tag.sizeInBytes()],
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        new ValueEncoder(dataTypeTable).encode(wb, tag, value);
        return wb.getBytes();
    }

    private CompletableFuture<PlcWriteResponse> singleWrite(PlcWriteRequest writeRequest,
                                                            String tagName, ResolvedAdsTag tag, byte[] data,
                                                            Map<String, PlcResponseCode> initialFailures) {
        AmsPacket request = new AdsWriteRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(),
            ReturnCode.OK, getInvokeId(),
            tag.indexGroup(), tag.indexOffset(), data);
        return sendAmsRequest(request, AdsWriteResponse.class).thenApply(response -> {
            Map<String, PlcResponseCode> codes = new LinkedHashMap<>();
            for (String name : writeRequest.getTagNames()) {
                if (initialFailures.containsKey(name)) {
                    codes.put(name, initialFailures.get(name));
                } else if (name.equals(tagName)) {
                    codes.put(name, parsePlcResponseCode(response.getResult()));
                } else {
                    codes.put(name, PlcResponseCode.INTERNAL_ERROR);
                }
            }
            return new DefaultPlcWriteResponse(writeRequest, codes);
        });
    }

    private CompletableFuture<PlcWriteResponse> multiWrite(PlcWriteRequest writeRequest,
                                                           Map<String, ResolvedAdsTag> resolved,
                                                           Map<String, byte[]> serialized,
                                                           Map<String, PlcResponseCode> initialFailures) {
        List<String> names = new ArrayList<>(serialized.keySet());

        // Cap the number of sub-commands per sum command: send consecutive groups of at most
        // max-sum-command-items sequentially and merge the per-group results.
        // thenComposeAsync for the same reason as the read side: the next group must not be built
        // and written from the receive-thread callback that completed the previous one.
        // A group that fails outright fails the whole request, so in a multi-group write that fails
        // midway the earlier groups' writes may already have taken effect; they are not rolled back.
        CompletableFuture<Map<String, PlcResponseCode>> merged =
            CompletableFuture.completedFuture(new LinkedHashMap<>());
        for (List<String> groupNames : chunk(names, getConfiguration().getMaxSumCommandItems())) {
            merged = merged.thenComposeAsync(accumulated ->
                multiWriteChunk(groupNames, resolved, serialized).thenApply(groupCodes -> {
                    accumulated.putAll(groupCodes);
                    return accumulated;
                }));
        }

        return merged.thenApply(accumulated -> assembleWriteResponse(writeRequest, initialFailures, accumulated));
    }

    private CompletableFuture<Map<String, PlcResponseCode>> multiWriteChunk(List<String> groupNames,
                                                                            Map<String, ResolvedAdsTag> resolved,
                                                                            Map<String, byte[]> serialized) {
        // Concatenate per-tag payloads in request order.
        int totalDataBytes = groupNames.stream().mapToInt(n -> serialized.get(n).length).sum();
        byte[] payload = new byte[totalDataBytes];
        int p = 0;
        for (String name : groupNames) {
            byte[] b = serialized.get(name);
            System.arraycopy(b, 0, payload, p, b.length);
            p += b.length;
        }

        AmsPacket request = new AdsReadWriteRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(),
            ReturnCode.OK, getInvokeId(),
            ReservedIndexGroups.ADSIGRP_MULTIPLE_WRITE.getValue(), (long) groupNames.size(),
            (long) groupNames.size() * 4L,
            groupNames.stream().map(n -> {
                ResolvedAdsTag t = resolved.get(n);
                return new AdsMultiRequestItemWrite(t.indexGroup(), t.indexOffset(), t.sizeInBytes());
            }).collect(Collectors.toList()),
            payload);

        return sendAmsRequest(request, AdsReadWriteResponse.class).thenApply(response -> {
            Map<String, PlcResponseCode> codes = new LinkedHashMap<>();
            if (response.getResult() != ReturnCode.OK) {
                PlcResponseCode code = parsePlcResponseCode(response.getResult());
                for (String n : groupNames) {
                    codes.put(n, code);
                }
                return codes;
            }
            ReadBufferByteBased rb = newLittleEndianBuffer(response.getData());
            try {
                for (String n : groupNames) {
                    codes.put(n, parsePlcResponseCode(ReturnCode.enumForValue(rb.readUnsignedLong(32))));
                }
            } catch (BufferException e) {
                for (String n : groupNames) {
                    codes.put(n, PlcResponseCode.INTERNAL_ERROR);
                }
            }
            return codes;
        });
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Subscribe / Unsubscribe
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @Override
    protected CompletableFuture<PlcSubscriptionResponse> onSubscribe(PlcSubscriptionRequest subscriptionRequest) {
        List<PlcTag> innerTags = subscriptionRequest.getTags().stream()
            .map(t -> ((PlcSubscriptionTag) t).getTag())
            .collect(Collectors.toList());

        return getDirectAddresses(innerTags).thenCompose(resolvedTags -> {
            if (resolvedTags == null) {
                return CompletableFuture.failedFuture(new PlcException("Tags are null"));
            }
            return executeSubscribe(subscriptionRequest, resolvedTags);
        });
    }

    private CompletableFuture<PlcSubscriptionResponse> executeSubscribe(PlcSubscriptionRequest subscriptionRequest, Map<AdsTag, DirectAdsTag> resolvedTags) {
        // One packet per tag, in the order of the tag names; a tag that cannot be subscribed to
        // keeps its place with null and the response code it gets, so the tags after it are
        // matched with their own packets.
        List<AmsTCPPacket> amsTCPPackets = new ArrayList<>();
        Map<String, PlcResponseCode> notSubscribed = new HashMap<>();
        for (String tagName : subscriptionRequest.getTagNames()) {
            PlcSubscriptionTag t = subscriptionRequest.getTag(tagName);
            long cycleTime;
            try {
                cycleTime = toNotificationTime(tagName, t.getDuration().orElse(java.time.Duration.ZERO));
            } catch (PlcException e) {
                return CompletableFuture.failedFuture(e);
            }
            // The address the tag was resolved to, looked up once: a table loaded meanwhile does
            // not make the type and the address disagree.
            DirectAdsTag directAdsTag = resolvedTags.get((AdsTag) t.getTag());
            if (directAdsTag == null) {
                amsTCPPackets.add(null);
                notSubscribed.put(tagName, PlcResponseCode.INVALID_ADDRESS);
                continue;
            }
            Optional<AdsDataTypeTableEntry> dataTypeOpt = getDataTypeTableEntry(directAdsTag.getPlcDataType());
            if (dataTypeOpt.isEmpty()) {
                amsTCPPackets.add(null);
                notSubscribed.put(tagName, PlcResponseCode.INTERNAL_ERROR);
                continue;
            }
            AdsDataTypeTableEntry dataType = dataTypeOpt.get();
            // TODO: We should implement multi-dimensional arrays here ...
            int numberOfElements = (t.getArrayInfo().isEmpty()) ? 1 : t.getArrayInfo().getFirst().getSize();
            amsTCPPackets.add(new AmsTCPPacket(new AdsAddDeviceNotificationRequest(
                getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
                directAdsTag.getIndexGroup(), directAdsTag.getIndexOffset(),
                dataType.getSize() * numberOfElements,
                t.getPlcSubscriptionType() == PlcSubscriptionType.CYCLIC ? AdsTransMode.CYCLIC : AdsTransMode.ON_CHANGE,
                0L,
                cycleTime)));
        }

        Map<String, PlcResponseItem<PlcSubscriptionHandle>> responses = new LinkedHashMap<>();
        CompletableFuture<PlcSubscriptionResponse> future = new CompletableFuture<>();
        Iterator<String> nameIt = subscriptionRequest.getTagNames().iterator();
        Iterator<AmsTCPPacket> packetIt = amsTCPPackets.iterator();
        subscribeRecursively(subscriptionRequest, nameIt, resolvedTags, notSubscribed, responses, future, packetIt);
        return future;
    }

    /** The longest time an AddDeviceNotification can carry: a 32-bit field in units of 100 ns, about 429 s. */
    private static final java.time.Duration MAX_NOTIFICATION_TIME = java.time.Duration.ofNanos(0xFFFF_FFFFL * 100);

    /**
     * Converts a time into the units of the cycle time and the maximum delay of an
     * AddDeviceNotification: 100 ns, as TwinCAT 2 and 3 read them (GH-2917), not milliseconds.
     * Both fields are times in the transmission modes this driver sends, CYCLIC and ON_CHANGE; in
     * the two "in context" modes the cycle time field carries a task context number instead.
     *
     * @throws PlcException if the field cannot hold the time
     */
    static long toNotificationTime(String tagName, java.time.Duration time) throws PlcException {
        if (time.isNegative() || time.compareTo(MAX_NOTIFICATION_TIME) > 0) {
            throw new PlcException("The interval " + time + " of tag '" + tagName
                + "' does not fit into an ADS notification: it must be between 0 and " + MAX_NOTIFICATION_TIME);
        }
        return time.toNanos() / 100;
    }

    private void subscribeRecursively(PlcSubscriptionRequest subscriptionRequest,
                                      Iterator<String> tagNames,
                                      Map<AdsTag, DirectAdsTag> resolvedTags,
                                      Map<String, PlcResponseCode> notSubscribed,
                                      Map<String, PlcResponseItem<PlcSubscriptionHandle>> responses,
                                      CompletableFuture<PlcSubscriptionResponse> future,
                                      Iterator<AmsTCPPacket> amsTCPPackets) {
        if (!amsTCPPackets.hasNext()) {
            future.complete(new DefaultPlcSubscriptionResponse(subscriptionRequest, responses));
            return;
        }
        AmsTCPPacket packet = amsTCPPackets.next();
        boolean hasMorePackets = amsTCPPackets.hasNext();
        String tagName = tagNames.next();
        if (packet == null) {
            responses.put(tagName, new DefaultPlcResponseItem<>(notSubscribed.get(tagName), null));
            subscribeRecursively(subscriptionRequest, tagNames, resolvedTags, notSubscribed, responses, future, amsTCPPackets);
            return;
        }
        long invokeId = packet.getUserdata().getInvokeId();
        executeThrottled(() -> sendAmsTCPPacket(packet, invokeId)).thenAccept(resp -> {
            AmsPacket userdata = resp.getUserdata();
            if (!(userdata instanceof AdsAddDeviceNotificationResponse response)) {
                future.completeExceptionally(new PlcException("Unexpected response type: " + userdata.getClass().getSimpleName()));
                return;
            }
            if (response.getResult() == ReturnCode.OK) {
                PlcSubscriptionTag subscriptionTag = subscriptionRequest.getTag(tagName);
                String dataTypeName = resolvedTags.get((AdsTag) subscriptionTag.getTag()).getPlcDataType();
                Optional<AdsDataTypeTableEntry> dt = getDataTypeTableEntry(dataTypeName);
                if (dt.isEmpty()) {
                    future.completeExceptionally(new PlcRuntimeException("Could not find data type: " + dataTypeName));
                    return;
                }
                responses.put(tagName, new DefaultPlcResponseItem<>(
                    parsePlcResponseCode(response.getResult()),
                    new AdsSubscriptionHandle(this, tagName, dt.get(), response.getNotificationHandle())));
                if (!hasMorePackets) {
                    future.complete(new DefaultPlcSubscriptionResponse(subscriptionRequest, responses));
                    return;
                }
                subscribeRecursively(subscriptionRequest, tagNames, resolvedTags, notSubscribed, responses, future, amsTCPPackets);
            } else {
                if (response.getResult() == ReturnCode.ADSERR_DEVICE_INVALIDSIZE) {
                    future.completeExceptionally(new PlcException("The parameter size was not correct (Internal error)"));
                } else {
                    future.completeExceptionally(new PlcException("Unexpected result " + response.getResult()));
                }
            }
        }).exceptionally(t -> {
            future.completeExceptionally(t);
            return null;
        });
    }

    @Override
    protected CompletableFuture<PlcUnsubscriptionResponse> onUnsubscribe(PlcUnsubscriptionRequest unsubscriptionRequest) {
        List<Long> notificationHandles = new ArrayList<>();
        unsubscriptionRequest.getSubscriptionHandles().stream()
            .filter(handle -> handle instanceof AdsSubscriptionHandle)
            .map(handle -> (AdsSubscriptionHandle) handle)
            .forEach(adsHandle -> {
                notificationHandles.add(adsHandle.getNotificationHandle());
                consumers.keySet().stream()
                    .filter(reg -> reg.getSubscriptionHandles().contains(adsHandle))
                    .forEach(DefaultPlcConsumerRegistration::unregister);
            });

        List<AmsTCPPacket> amsTCPPackets = notificationHandles.stream().map(handle -> new AmsTCPPacket(
            new AdsDeleteDeviceNotificationRequest(
                getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
                getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(), handle)))
            .collect(Collectors.toList());

        CompletableFuture<PlcUnsubscriptionResponse> future = new CompletableFuture<>();
        Iterator<AmsTCPPacket> it = amsTCPPackets.iterator();
        unsubscribeRecursively(unsubscriptionRequest, future, it);
        return future;
    }

    private void unsubscribeRecursively(PlcUnsubscriptionRequest unsubscriptionRequest,
                                        CompletableFuture<PlcUnsubscriptionResponse> future,
                                        Iterator<AmsTCPPacket> amsTCPPackets) {
        if (!amsTCPPackets.hasNext()) {
            future.complete(new DefaultPlcUnsubscriptionResponse(unsubscriptionRequest));
            return;
        }
        AmsTCPPacket packet = amsTCPPackets.next();
        boolean hasMorePackets = amsTCPPackets.hasNext();
        long invokeId = packet.getUserdata().getInvokeId();
        executeThrottled(() -> sendAmsTCPPacket(packet, invokeId)).thenAccept(resp -> {
            AmsPacket userdata = resp.getUserdata();
            if (!(userdata instanceof AdsDeleteDeviceNotificationResponse response)) {
                future.completeExceptionally(new PlcException("Unexpected response type: " + userdata.getClass().getSimpleName()));
                return;
            }
            if (response.getResult() == ReturnCode.OK) {
                if (!hasMorePackets) {
                    future.complete(new DefaultPlcUnsubscriptionResponse(unsubscriptionRequest));
                    return;
                }
                unsubscribeRecursively(unsubscriptionRequest, future, amsTCPPackets);
            } else if (response.getResult() == ReturnCode.ADSERR_DEVICE_NOTIFYHNDINVALID) {
                future.completeExceptionally(new PlcException("The notification handle is invalid (Internal error)"));
            } else {
                future.completeExceptionally(new PlcException("Unexpected result " + response.getResult()));
            }
        }).exceptionally(t -> {
            future.completeExceptionally(t);
            return null;
        });
    }

    @Override
    protected PlcConsumerRegistration onRegisterConsumer(Consumer<PlcSubscriptionEvent> consumer, Collection<PlcSubscriptionHandle> handles) {
        DefaultPlcConsumerRegistration registration = new DefaultPlcConsumerRegistration(
            this, consumer, handles.toArray(new PlcSubscriptionHandle[0]));
        consumers.put(registration, consumer);
        return registration;
    }

    @Override
    protected void onUnregisterConsumer(PlcConsumerRegistration registration) {
        if (registration instanceof DefaultPlcConsumerRegistration r) {
            consumers.remove(r);
        }
    }

    private void dispatchDeviceNotification(AdsDeviceNotificationRequest notification) throws BufferException {
        long receiveTs = System.currentTimeMillis();
        for (AdsStampHeader stamp : notification.getAdsStampHeaders()) {
            // Convert Windows FILETIME to unix epoch ms.
            long unixEpochTimestamp = stamp.getTimestamp().divide(java.math.BigInteger.valueOf(10000L)).longValue() - 11644473600000L;
            for (AdsNotificationSample sample : stamp.getAdsNotificationSamples()) {
                long handle = sample.getNotificationHandle();
                for (DefaultPlcConsumerRegistration registration : consumers.keySet()) {
                    for (PlcSubscriptionHandle subscriptionHandle : registration.getSubscriptionHandles()) {
                        if (subscriptionHandle instanceof AdsSubscriptionHandle adsHandle
                            && adsHandle.getNotificationHandle() == handle) {
                            Map<String, PlcResponseItem<PlcValue>> values = convertSampleToPlc4XResult(adsHandle, sample.getData());
                            DefaultPlcSubscriptionEvent event = new DefaultPlcSubscriptionEvent(Instant.ofEpochMilli(unixEpochTimestamp), values);
                            consumers.get(registration).accept(event);
                        }
                    }
                }
            }
        }
    }

    private Map<String, PlcResponseItem<PlcValue>> convertSampleToPlc4XResult(AdsSubscriptionHandle subscriptionHandle, byte[] data) {
        Map<String, PlcResponseItem<PlcValue>> values = new HashMap<>();
        values.put(subscriptionHandle.getTagName(),
            decodeSample(dataTypeTable, subscriptionHandle.getTagName(), subscriptionHandle.getAdsDataType(), data));
        return values;
    }

    /**
     * Decodes the data of one notification sample. A value that cannot be decoded fails only its
     * own tag, as a read does, and not the other samples of the same notification.
     */
    static PlcResponseItem<PlcValue> decodeSample(Map<String, AdsDataTypeTableEntry> dataTypeTable,
                                                  String tagName, AdsDataTypeTableEntry dataType, byte[] data) {
        ReadBufferByteBased rb = new ReadBufferByteBased(data, WithOption.WithUnsignedIntegerEncoding("unsigned-binary"), WithOption.WithSignedIntegerEncoding("twos-complement"), WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        try {
            return new DefaultPlcResponseItem<>(PlcResponseCode.OK,
                new ValueDecoder(dataTypeTable).decodeValueOf(rb, dataType));
        } catch (BufferException e) {
            LOGGER.warn("Error decoding notification for tag {}", tagName, e);
            return new DefaultPlcResponseItem<>(PlcResponseCode.INTERNAL_ERROR, null);
        }
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Browse
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @Override
    protected CompletableFuture<PlcBrowseResponse> onBrowse(PlcBrowseRequest browseRequest) {
        return onBrowseWithInterceptor(browseRequest, (queryName, query, item) -> true);
    }

    @Override
    protected CompletableFuture<PlcBrowseResponse> onBrowseWithInterceptor(PlcBrowseRequest browseRequest, PlcBrowseRequestInterceptor interceptor) {
        Map<String, PlcResponseCode> responseCodes = new HashMap<>();
        Map<String, List<PlcBrowseItem>> values = new HashMap<>();
        if (!getConfiguration().isLoadSymbolAndDataTypeTables()) {
            // Browsing lists the symbol table, so without it there is nothing to browse. Report
            // that instead of answering with an empty result, which would look like a PLC without
            // any symbols - see GH-1626.
            LOGGER.warn("Cannot browse: the symbol and data-type tables were not loaded because"
                + " 'load-symbol-and-data-type-tables' is disabled.");
            for (String queryName : browseRequest.getQueryNames()) {
                responseCodes.put(queryName, PlcResponseCode.UNSUPPORTED);
                values.put(queryName, Collections.emptyList());
            }
            return CompletableFuture.completedFuture(
                new DefaultPlcBrowseResponse(browseRequest, responseCodes, values));
        }
        for (String queryName : browseRequest.getQueryNames()) {
            PlcQuery query = browseRequest.getQuery(queryName);
            List<PlcBrowseItem> resultsForQuery = new ArrayList<>();
            AdsBrowser browser = new AdsBrowser(this::getDataTypeTableEntry,
                getConfiguration().getMaxDataTypeTableDepth(), AdsBrowser.MAX_COST);
            for (AdsSymbolTableEntry symbol : symbolTable.values()) {
                Optional<AdsDataTypeTableEntry> dataTypeOpt = getDataTypeTableEntry(symbol.getDataTypeName());
                if (dataTypeOpt.isEmpty()) {
                    LOGGER.warn("couldn't find datatype: {}", symbol.getDataTypeName());
                    continue;
                }
                PlcBrowseItem item = browser.symbolItem(symbol, dataTypeOpt.get());
                if (interceptor.intercept(queryName, query, item)) {
                    resultsForQuery.add(item);
                }
            }
            if (browser.isExhausted()) {
                LOGGER.warn("The browse result of query '{}' lists every symbol but only the first members:"
                    + " listing them all would take more than {} bytes.", queryName, AdsBrowser.MAX_COST);
            }
            responseCodes.put(queryName, PlcResponseCode.OK);
            values.put(queryName, resultsForQuery);
        }
        return CompletableFuture.completedFuture(new DefaultPlcBrowseResponse(browseRequest, responseCodes, values));
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // Symbolic resolution
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    private CompletableFuture<Map<AdsTag, DirectAdsTag>> getDirectAddresses(List<PlcTag> tags) {
        CompletableFuture<Map<AdsTag, DirectAdsTag>> future = new CompletableFuture<>();

        List<SymbolicAdsTag> referencedSymbolicTags = tags.stream()
            .filter(SymbolicAdsTag.class::isInstance)
            .map(SymbolicAdsTag.class::cast)
            .toList();

        List<SymbolicAdsTag> symbolicTagsNeedingResolution = referencedSymbolicTags.stream()
            .filter(t -> getDirectAdsTagForSymbolicName(t) == null)
            .toList();

        if (!symbolicTagsNeedingResolution.isEmpty()) {
            List<SymbolicAdsTag> requiredResolutionTags = symbolicTagsNeedingResolution.stream()
                .filter(t -> !pendingResolutionRequests.containsKey(t))
                .collect(Collectors.toList());
            if (!requiredResolutionTags.isEmpty()) {
                CompletableFuture<Void> resolutionFuture;
                if (requiredResolutionTags.size() == 1) {
                    SymbolicAdsTag t = requiredResolutionTags.getFirst();
                    resolutionFuture = resolveSingleSymbolicAddress(t);
                    pendingResolutionRequests.put(t, resolutionFuture);
                } else {
                    resolutionFuture = resolveMultipleSymbolicAddresses(requiredResolutionTags);
                    for (SymbolicAdsTag t : requiredResolutionTags) {
                        pendingResolutionRequests.put(t, resolutionFuture);
                    }
                }
            }

            CompletableFuture<Void> resolutionComplete = CompletableFuture.allOf(symbolicTagsNeedingResolution.stream()
                .map(pendingResolutionRequests::get)
                .toArray(CompletableFuture[]::new));

            resolutionComplete.handleAsync((unused, throwable) -> {
                Map<AdsTag, DirectAdsTag> mapping = new HashMap<>(tags.size());
                for (PlcTag tag : tags) {
                    if (tag instanceof SymbolicAdsTag) {
                        if (pendingResolutionRequests.containsKey(tag) && pendingResolutionRequests.get(tag).isCompletedExceptionally()) {
                            mapping.put((AdsTag) tag, null);
                        } else {
                            mapping.put((AdsTag) tag, getDirectAdsTagForSymbolicName(tag));
                        }
                    } else {
                        mapping.put((AdsTag) tag, (DirectAdsTag) tag);
                    }
                }
                return future.complete(mapping);
            });
        } else {
            Map<AdsTag, DirectAdsTag> mapping = new HashMap<>(tags.size());
            for (PlcTag tag : tags) {
                if (tag instanceof SymbolicAdsTag) {
                    mapping.put((AdsTag) tag, getDirectAdsTagForSymbolicName(tag));
                } else {
                    mapping.put((AdsTag) tag, (DirectAdsTag) tag);
                }
            }
            future.complete(mapping);
        }
        return future;
    }

    private CompletableFuture<Void> resolveSingleSymbolicAddress(SymbolicAdsTag symbolicAdsTag) {
        AmsPacket request = new AdsReadWriteRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
            ReservedIndexGroups.ADSIGRP_SYM_HNDBYNAME.getValue(), 0L, 4L, null,
            getNullByteTerminatedArray(symbolicAdsTag.getSymbolicAddress()));

        return sendAmsRequest(request, AdsReadWriteResponse.class).thenCompose(response -> {
            if (response.getResult() != ReturnCode.OK) {
                return CompletableFuture.failedFuture(new PlcException(
                    "Couldn't retrieve handle for symbolic tag " + symbolicAdsTag.getSymbolicAddress()
                        + " got return code " + response.getResult().name()));
            }
            try {
                ReadBuffer rb = new ReadBufferByteBased(response.getData(), WithOption.WithUnsignedIntegerEncoding("unsigned-binary"), WithOption.WithSignedIntegerEncoding("twos-complement"), WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
                long handle = rb.readUnsignedLong(32);
                // TODO: Find out how to read the datatype for the given symbolic tag
                //       (the original implementation doesn't actually populate the symbolic→direct
                //        mapping after retrieving the handle, so subscribe-on-symbolic isn't fully
                //        functional — preserved as-is.)
                return CompletableFuture.completedFuture(null);
            } catch (BufferException e) {
                return CompletableFuture.failedFuture(e);
            }
        });
    }

    private CompletableFuture<Void> resolveMultipleSymbolicAddresses(List<SymbolicAdsTag> symbolicAdsTags) {
        long expectedResponseDataSize = (long) symbolicAdsTags.size() * 12;
        byte[] addressData = symbolicAdsTags.stream()
            .map(SymbolicAdsTag::getSymbolicAddress).collect(Collectors.joining("")).getBytes();

        AmsPacket request = new AdsReadWriteRequest(
            getConfiguration().getTargetAmsNetId(), getConfiguration().getTargetAmsPort(),
            getConfiguration().getSourceAmsNetId(), getConfiguration().getSourceAmsPort(), ReturnCode.OK, getInvokeId(),
            ReservedIndexGroups.ADSIGRP_MULTIPLE_READ_WRITE.getValue(),
            (long) symbolicAdsTags.size(), expectedResponseDataSize,
            symbolicAdsTags.stream().map(t -> new AdsMultiRequestItemReadWrite(
                ReservedIndexGroups.ADSIGRP_SYM_HNDBYNAME.getValue(), 0L, 4L, (long) t.getSymbolicAddress().length()))
                .collect(Collectors.toList()),
            addressData);

        return sendAmsRequest(request, AdsReadWriteResponse.class).thenAccept(response -> {
            ReadBuffer rb = new ReadBufferByteBased(response.getData(), WithOption.WithUnsignedIntegerEncoding("unsigned-binary"), WithOption.WithSignedIntegerEncoding("twos-complement"), WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
            Map<SymbolicAdsTag, Long> returnCodes = new HashMap<>();
            symbolicAdsTags.forEach(t -> {
                try {
                    long returnCode = rb.readUnsignedLong(32);
                    long itemLength = rb.readUnsignedLong(32);
                    assert itemLength == 4;
                    returnCodes.put(t, returnCode);
                } catch (BufferException e) {
                    throw new PlcRuntimeException(e);
                }
            });
            symbolicAdsTags.forEach(t -> {
                try {
                    ReturnCode returnCode = ReturnCode.enumForValue(returnCodes.get(t));
                    if (returnCode == ReturnCode.OK) {
                        long handle = rb.readUnsignedLong(32);
                        // TODO: Finish parsing of the response and possibly the reading of
                        //       datatype information for the current tag (preserved as-is).
                    } else if (returnCode == ReturnCode.ADSERR_DEVICE_SYMBOLNOTFOUND) {
                        pendingResolutionRequests.put(t, CompletableFuture.failedFuture(
                            new PlcInvalidTagException("Could not resolve tag " + t.getSymbolicAddress())));
                    }
                } catch (BufferException e) {
                    throw new PlcRuntimeException(e);
                }
            });
        });
    }

    private DirectAdsTag getDirectAdsTagForSymbolicName(PlcTag tag) {
        if (tag instanceof DirectAdsTag d) {
            return d;
        }
        SymbolicAdsTag symbolicAdsTag = (SymbolicAdsTag) tag;
        String symbolicAddress = symbolicAdsTag.getSymbolicAddress();
        String[] addressParts = symbolicAddress.split("\\.");

        Map<String, AdsSymbolTableEntry> symbols = symbolTable;
        if (addressParts.length < 2) {
            AdsSymbolTableEntry entry = symbols.get(symbolicAddress);
            if (entry == null) return null;
            Optional<AdsDataTypeTableEntry> opt = getDataTypeTableEntry(entry.getDataTypeName());
            if (opt.isEmpty()) return null;
            AdsDataTypeTableEntry dataType = opt.get();
            return new DirectAdsTag(entry.getGroup(), entry.getOffset(),
                dataType.getMainName(), dataType.getArrayDimensions());
        } else {
            String symbolName = addressParts[0] + "." + addressParts[1];
            AdsSymbolTableEntry entry = symbols.get(symbolName);
            if (entry == null) return null;
            Optional<AdsDataTypeTableEntry> opt = getDataTypeTableEntry(entry.getDataTypeName());
            if (opt.isEmpty()) return null;
            AdsDataTypeTableEntry dataType = opt.get();
            return resolveDirectAdsTagForSymbolicNameFromDataType(
                Arrays.asList(addressParts).subList(2, addressParts.length),
                entry.getGroup(), entry.getOffset(), dataType);
        }
    }

    private DirectAdsTag resolveDirectAdsTagForSymbolicNameFromDataType(List<String> remainingAddressParts, long currentGroup, long currentOffset, AdsDataTypeTableEntry adsDataTypeTableEntry) {
        if (remainingAddressParts.isEmpty()) {
            // TODO: Implement Array support
            if (adsDataTypeTableEntry.getDataType().getValue() == AdsDataType.CHAR.getValue()) {
                int stringLength = (int) adsDataTypeTableEntry.getSize() - 1;
                return new DirectAdsStringTag(currentGroup, currentOffset, adsDataTypeTableEntry.getMainName(), stringLength, 1);
            } else if (adsDataTypeTableEntry.getDataType().getValue() == AdsDataType.WCHAR.getValue()) {
                int stringLength = (int) (adsDataTypeTableEntry.getSize() - 2) / 2;
                return new DirectAdsStringTag(currentGroup, currentOffset, adsDataTypeTableEntry.getMainName(), stringLength, 1);
            } else {
                return new DirectAdsTag(currentGroup, currentOffset, adsDataTypeTableEntry.getMainName(), 1);
            }
        }
        for (AdsDataTypeTableEntry child : adsDataTypeTableEntry.getChildren()) {
            if (child.getMainName().equals(remainingAddressParts.getFirst())) {
                Optional<AdsDataTypeTableEntry> opt = getDataTypeTableEntry(child.getSecondaryName());
                if (opt.isEmpty()) {
                    throw new PlcRuntimeException("Could not resolve data type " + child.getSecondaryName());
                }
                return resolveDirectAdsTagForSymbolicNameFromDataType(
                    remainingAddressParts.subList(1, remainingAddressParts.size()),
                    currentGroup, currentOffset + child.getOffset(), opt.get());
            }
        }
        throw new PlcRuntimeException(String.format("Couldn't find child with name '%s' for type '%s'",
            remainingAddressParts.getFirst(), adsDataTypeTableEntry.getMainName()));
    }

    private Optional<AdsDataTypeTableEntry> getDataTypeTableEntry(String name) {
        AdsDataTypeTableEntry entry = dataTypeTable.get(name);
        if (entry != null) {
            return Optional.of(entry);
        }
        return synthesizePrimitiveEntry(name);
    }

    /**
     * The entry of a primitive type the data type table does not list, such as a STRING(n) a
     * symbol is declared with. The name comes from the device: a STRING(n) or WSTRING(n) that is
     * malformed or longer than a value can hold has no entry.
     */
    static Optional<AdsDataTypeTableEntry> synthesizePrimitiveEntry(String name) {
        try {
            AdsDataType adsDataType;
            int numBytes;
            if (name.startsWith("STRING(") || name.startsWith("WSTRING(")) {
                int length = TagResolver.extractStringLength(name);
                if (length < 0 || (length == 0 && !name.endsWith("(0)"))) {
                    return Optional.empty();
                }
                boolean wide = name.startsWith("W");
                adsDataType = wide ? AdsDataType.WCHAR : AdsDataType.CHAR;
                numBytes = wide ? (length + 1) * 2 : length + 1;
            } else {
                adsDataType = AdsDataType.valueOf(name);
                numBytes = adsDataType.getNumBytes();
            }
            return Optional.of(new AdsDataTypeTableEntry(
                128L, 1L, 0L, 0L, (long) numBytes, 0L,
                AdsDatatypeId.enumForValue(adsDataType.getValue()),
                false, false, false, false, false, false, false, false, false, false, false, false,
                false, false, false, false, false, false, false, false, false, false, false,
                0, 0,
                name, "", "",
                Collections.emptyList(), Collections.emptyList(), new byte[0],
                null, null, null, new byte[0]));
        } catch (IllegalArgumentException e) {
            return Optional.empty();
        }
    }

    private byte[] getNullByteTerminatedArray(String value) {
        byte[] valueBytes = value.getBytes();
        byte[] nullTerminatedBytes = new byte[valueBytes.length + 1];
        System.arraycopy(valueBytes, 0, nullTerminatedBytes, 0, valueBytes.length);
        return nullTerminatedBytes;
    }

    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////
    // AMS route setup (preserved from original; not currently invoked because authentication
    // is not surfaced through ConnectionBase). Kept here for reference / future re-enablement.
    ////////////////////////////////////////////////////////////////////////////////////////////////////////////////////

    @SuppressWarnings("unused")
    private CompletableFuture<Void> setupAmsRoute(PlcUsernamePasswordAuthentication authentication, InetAddress remoteAddress) {
        CompletableFuture<Void> future = new CompletableFuture<>();
        new Thread(() -> {
            try {
                // The local address determination is no longer trivially available here; if the
                // transport layer can supply a SocketAddress in future versions, plug it in here.
                AmsNetId sourceAmsNetId = new AmsNetId(
                    getConfiguration().getSourceAmsNetId().getOctet1(), getConfiguration().getSourceAmsNetId().getOctet2(),
                    getConfiguration().getSourceAmsNetId().getOctet3(), getConfiguration().getSourceAmsNetId().getOctet4(),
                    getConfiguration().getSourceAmsNetId().getOctet5(), getConfiguration().getSourceAmsNetId().getOctet6());
                String routeName = String.format("PLC4X-%d.%d.%d.%d.%d.%d",
                    sourceAmsNetId.getOctet1(), sourceAmsNetId.getOctet2(), sourceAmsNetId.getOctet3(),
                    sourceAmsNetId.getOctet4(), sourceAmsNetId.getOctet5(), sourceAmsNetId.getOctet6());

                AdsDiscovery req = new AdsDiscovery(getInvokeId(), Operation.ADD_OR_UPDATE_ROUTE_REQUEST,
                    sourceAmsNetId, AdsPortNumbers.SYSTEM_SERVICE,
                    Arrays.asList(new AdsDiscoveryBlockRouteName(new AmsString(routeName)),
                        new AdsDiscoveryBlockAmsNetId(sourceAmsNetId),
                        new AdsDiscoveryBlockUserName(new AmsString(authentication.getUsername())),
                        new AdsDiscoveryBlockPassword(new AmsString(authentication.getPassword())),
                        new AdsDiscoveryBlockHostName(new AmsString(remoteAddress.getHostAddress()))));

                try (DatagramSocket socket = new DatagramSocket(Constants.ADSDISCOVERYUDPDEFAULTPORT)) {
                    WriteBufferByteBased wb = new WriteBufferByteBased(new byte[req.getLengthInBytes()],
                        WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
                    req.serialize(wb);

                    DatagramPacket pkt = new DatagramPacket(wb.getBytes(), wb.getBytes().length,
                        remoteAddress, Constants.ADSDISCOVERYUDPDEFAULTPORT);
                    socket.send(pkt);

                    byte[] buf = new byte[100];
                    DatagramPacket responsePacket = new DatagramPacket(buf, buf.length);
                    socket.setSoTimeout(getConfiguration().getTimeoutRequest());
                    socket.receive(responsePacket);

                    ReadBuffer rb = new ReadBufferByteBased(responsePacket.getData(),
                        WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
                    AdsDiscovery resp = AdsDiscovery.staticParse(rb);
                    if (resp.getRequestId() == 1) {
                        for (AdsDiscoveryBlock block : resp.getBlocks()) {
                            if (block.getBlockType() == AdsDiscoveryBlockType.STATUS) {
                                AdsDiscoveryBlockStatus status = (AdsDiscoveryBlockStatus) block;
                                if (status.getStatus() != Status.SUCCESS) {
                                    future.completeExceptionally(new PlcException("Error adding AMS route"));
                                    return;
                                }
                            }
                        }
                    }
                    future.complete(null);
                }
            } catch (Exception e) {
                future.completeExceptionally(new PlcException("Error adding AMS route", e));
            }
        }).start();
        return future;
    }

}
