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
import org.apache.plc4x.java.ads.readwrite.AdsReadDeviceInfoResponse;
import org.apache.plc4x.java.ads.readwrite.AdsReadResponse;
import org.apache.plc4x.java.ads.readwrite.AmsNetId;
import org.apache.plc4x.java.ads.readwrite.AmsPacket;
import org.apache.plc4x.java.ads.readwrite.AmsTCPPacket;
import org.apache.plc4x.java.ads.readwrite.CommandId;
import org.apache.plc4x.java.ads.readwrite.ReturnCode;
import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.api.messages.PlcPingResponse;
import org.apache.plc4x.java.api.messages.PlcReadResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.transports.api.AsyncTransportInstance;
import org.apache.plc4x.java.spi.transports.api.config.TransportConfiguration;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BooleanSupplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;

/**
 * Regression tests for {@link AdsTcpConnection} request/response error handling,
 * specifically ensuring ADS/AMS response userdata (error code, command, invokeId,
 * and AMS routing addresses) is preserved rather than discarded on error (issue #2758).
 */
class AdsTcpConnectionTest {

    private static final String TARGET_NET_ID = "1.2.3.4.1.1";
    private static final int TARGET_PORT = 999;
    private static final String SOURCE_NET_ID = "5.6.7.8.1.1";
    private static final int SOURCE_PORT = 30000;

    @Test
    void connectHandshakeErrorPreservesUserdataAndErrorCode() throws Exception {
        ScriptedAsyncTransport transport = new ScriptedAsyncTransport();
        AdsConfiguration config = newConfig(true);
        AdsTcpConnection connection = new AdsTcpConnection(config, transport, AuditLog.builder().build());

        ExecutorService responder = Executors.newSingleThreadExecutor();
        try {
            responder.submit(() -> {
                try {
                    assertTrue(transport.awaitWrites(1, 2, TimeUnit.SECONDS), "expected handshake request on wire");
                    AmsTCPPacket request = parseAmsPacket(transport.lastWrittenFrame());
                    transport.deliver(errorResponseBytes(request.getUserdata(), ReturnCode.TARGET_PORT_NOT_FOUND.getValue()));
                    transport.runDataListener();
                } catch (Exception e) {
                    fail("Unexpected responder failure: " + e.getMessage(), e);
                }
            });

            PlcConnectionException ex = assertThrows(PlcConnectionException.class, connection::connect);
            Throwable cause = rootCause(ex);
            PlcRuntimeException runtimeException = assertInstanceOf(PlcRuntimeException.class, cause);
            String message = runtimeException.getMessage();

            assertTrue(message.contains("AdsErrorResponse"), "expected actual response type in message: " + message);
            assertTrue(message.contains("AdsReadDeviceInfoResponse"), "expected expected response type in message: " + message);
            assertTrue(message.contains("TARGET_PORT_NOT_FOUND"), "expected AMS error code name in message: " + message);
            assertTrue(message.contains("0x6"), "expected AMS error hex code in message: " + message);
            assertTrue(message.contains(CommandId.ADS_READ_DEVICE_INFO.name()), "expected commandId in message: " + message);
            assertTrue(message.contains("invokeId=" + parseAmsPacket(transport.lastWrittenFrame()).getUserdata().getInvokeId()),
                "expected invokeId in message: " + message);
            assertTrue(message.contains(TARGET_NET_ID + ":" + TARGET_PORT), "expected target address in message: " + message);
            assertTrue(message.contains(SOURCE_NET_ID + ":" + SOURCE_PORT), "expected source address in message: " + message);
        } finally {
            responder.shutdownNow();
            connection.close();
        }
    }

    @Test
    void readErrorResponsePreservesUserdataAndErrorCode() throws Exception {
        ScriptedAsyncTransport transport = new ScriptedAsyncTransport();
        AdsTcpConnection connection = newConnectedConnection(transport);
        try {
            CompletableFuture<? extends PlcReadResponse> readFuture = connection.readRequestBuilder()
                .addTagAddress("value", "0x0001/0x0002:UDINT")
                .build()
                .execute();

            awaitTrue(() -> transport.writeCount() == 1, 2, TimeUnit.SECONDS);
            AmsTCPPacket request = parseAmsPacket(transport.lastWrittenFrame());
            long invokeId = request.getUserdata().getInvokeId();

            transport.deliver(errorResponseBytes(request.getUserdata(), ReturnCode.TARGET_PORT_NOT_FOUND.getValue()));
            transport.runDataListener();

            ExecutionException ex = assertThrows(ExecutionException.class, () -> readFuture.get(2, TimeUnit.SECONDS));
            PlcRuntimeException cause = assertInstanceOf(PlcRuntimeException.class, ex.getCause());
            String message = cause.getMessage();

            assertTrue(message.contains("AdsErrorResponse"), "expected actual response type in message: " + message);
            assertTrue(message.contains("AdsReadResponse"), "expected expected response type in message: " + message);
            assertTrue(message.contains("TARGET_PORT_NOT_FOUND"), "expected AMS error code name in message: " + message);
            assertTrue(message.contains("0x6"), "expected AMS error hex code in message: " + message);
            assertTrue(message.contains(CommandId.ADS_READ.name()), "expected commandId in message: " + message);
            assertTrue(message.contains("invokeId=" + invokeId), "expected invokeId in message: " + message);
            assertTrue(message.contains(TARGET_NET_ID + ":" + TARGET_PORT), "expected target address in message: " + message);
            assertTrue(message.contains(SOURCE_NET_ID + ":" + SOURCE_PORT), "expected source address in message: " + message);
        } finally {
            connection.close();
        }
    }

    @Test
    void pingErrorResponseAndUnknownWireErrorCodePreserveUserdata() throws Exception {
        ScriptedAsyncTransport transport = new ScriptedAsyncTransport();
        AdsTcpConnection connection = newConnectedConnection(transport);
        try {
            CompletableFuture<? extends PlcPingResponse> pingFuture1 = connection.ping();
            awaitTrue(() -> transport.writeCount() == 1, 2, TimeUnit.SECONDS);
            AmsTCPPacket request1 = parseAmsPacket(transport.lastWrittenFrame());

            transport.deliver(errorResponseBytes(request1.getUserdata(), ReturnCode.TARGET_HOST_NOT_FOUND.getValue()));
            transport.runDataListener();

            ExecutionException ex1 = assertThrows(ExecutionException.class, () -> pingFuture1.get(2, TimeUnit.SECONDS));
            PlcRuntimeException cause1 = assertInstanceOf(PlcRuntimeException.class, ex1.getCause());
            assertTrue(cause1.getMessage().contains("TARGET_HOST_NOT_FOUND"), "expected error code in message: " + cause1.getMessage());
            assertTrue(cause1.getMessage().contains("0x7"), "expected error hex code in message: " + cause1.getMessage());
            assertTrue(cause1.getMessage().contains("invokeId=" + request1.getUserdata().getInvokeId()),
                "expected invokeId in message: " + cause1.getMessage());

            // Unknown wire error code parses to errorCode == null on AdsErrorResponse.
            CompletableFuture<? extends PlcPingResponse> pingFuture2 = connection.ping();
            awaitTrue(() -> transport.writeCount() == 2, 2, TimeUnit.SECONDS);
            AmsTCPPacket request2 = parseAmsPacket(transport.lastWrittenFrame());
            byte[] unknownErrorBytes = errorResponseBytes(request2.getUserdata(), 0xDEAD0001L);

            transport.deliver(unknownErrorBytes);
            transport.runDataListener();

            ExecutionException ex2 = assertThrows(ExecutionException.class, () -> pingFuture2.get(2, TimeUnit.SECONDS));
            PlcRuntimeException cause2 = assertInstanceOf(PlcRuntimeException.class, ex2.getCause());
            String message2 = cause2.getMessage();
            assertTrue(message2.contains("AdsErrorResponse"), "expected actual response type in message: " + message2);
            assertTrue(message2.contains("UNKNOWN"), "expected UNKNOWN error label when enum is null: " + message2);
            assertTrue(message2.contains("invokeId=" + request2.getUserdata().getInvokeId()), "expected invokeId in message: " + message2);
        } finally {
            connection.close();
        }
    }

    @Test
    void successfulReadAndPingPreserveNormalBehavior() throws Exception {
        ScriptedAsyncTransport transport = new ScriptedAsyncTransport();
        AdsTcpConnection connection = newConnectedConnection(transport);
        try {
            CompletableFuture<? extends PlcPingResponse> pingFuture = connection.ping();
            awaitTrue(() -> transport.writeCount() == 1, 2, TimeUnit.SECONDS);
            AmsTCPPacket pingRequest = parseAmsPacket(transport.lastWrittenFrame());
            AmsPacket reqUserdata = pingRequest.getUserdata();

            byte[] deviceName = new byte[16];
            byte[] ascii = "TwinCAT".getBytes(StandardCharsets.US_ASCII);
            System.arraycopy(ascii, 0, deviceName, 0, ascii.length);
            AmsTCPPacket pingResponse = new AmsTCPPacket(new AdsReadDeviceInfoResponse(
                reqUserdata.getSourceAmsNetId(),
                reqUserdata.getSourceAmsPort(),
                reqUserdata.getTargetAmsNetId(),
                reqUserdata.getTargetAmsPort(),
                ReturnCode.OK,
                reqUserdata.getInvokeId(),
                ReturnCode.OK,
                (short) 3,
                (short) 1,
                4024,
                deviceName
            ));
            transport.deliver(wireBytes(pingResponse));
            transport.runDataListener();

            PlcPingResponse resolvedPing = pingFuture.get(2, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, resolvedPing.getResponseCode());

            CompletableFuture<? extends PlcReadResponse> readFuture = connection.readRequestBuilder()
                .addTagAddress("value", "0x0001/0x0002:UDINT")
                .build()
                .execute();
            awaitTrue(() -> transport.writeCount() == 2, 2, TimeUnit.SECONDS);
            AmsTCPPacket readRequest = parseAmsPacket(transport.lastWrittenFrame());
            AmsPacket readReqUserdata = readRequest.getUserdata();

            // UDINT 42 in little-endian wire encoding.
            AmsTCPPacket readResponse = new AmsTCPPacket(new AdsReadResponse(
                readReqUserdata.getSourceAmsNetId(),
                readReqUserdata.getSourceAmsPort(),
                readReqUserdata.getTargetAmsNetId(),
                readReqUserdata.getTargetAmsPort(),
                ReturnCode.OK,
                readReqUserdata.getInvokeId(),
                ReturnCode.OK,
                new byte[]{0x2A, 0x00, 0x00, 0x00}
            ));
            transport.deliver(wireBytes(readResponse));
            transport.runDataListener();

            PlcReadResponse resolvedRead = readFuture.get(2, TimeUnit.SECONDS);
            assertEquals(PlcResponseCode.OK, resolvedRead.getResponseCode("value"));
            assertEquals(42, resolvedRead.getInteger("value"));
        } finally {
            connection.close();
        }
    }

    private static AdsConfiguration newConfig(boolean loadTables) {
        AdsConfiguration config = new AdsConfiguration();
        config.setTargetAmsNetId(amsNetId(TARGET_NET_ID));
        config.setTargetAmsPort(TARGET_PORT);
        config.setSourceAmsNetId(amsNetId(SOURCE_NET_ID));
        config.setSourceAmsPort(SOURCE_PORT);
        config.setTimeoutRequest(2000);
        config.setLoadSymbolAndDataTypeTables(loadTables);
        return config;
    }

    private static AdsTcpConnection newConnectedConnection(ScriptedAsyncTransport transport) throws Exception {
        AdsTcpConnection connection = new AdsTcpConnection(newConfig(false), transport, AuditLog.builder().build());
        connection.connect();
        return connection;
    }

    private static AmsNetId amsNetId(String netId) {
        String[] parts = netId.split("\\.");
        return new AmsNetId(
            Short.parseShort(parts[0]),
            Short.parseShort(parts[1]),
            Short.parseShort(parts[2]),
            Short.parseShort(parts[3]),
            Short.parseShort(parts[4]),
            Short.parseShort(parts[5])
        );
    }

    private static byte[] errorResponseBytes(AmsPacket request, long rawErrorCode) throws Exception {
        byte[] template = wireBytes(new AmsTCPPacket(new AdsReadResponse(
            request.getSourceAmsNetId(),
            request.getSourceAmsPort(),
            request.getTargetAmsNetId(),
            request.getTargetAmsPort(),
            ReturnCode.OK,
            request.getInvokeId(),
            ReturnCode.OK,
            new byte[0]
        )));
        byte[] packet = Arrays.copyOf(template, 38);
        // AmsTCPPacket.length (bytes 2..5 LE) = 32 bytes (AmsPacket header with 0 payload bytes).
        writeUint32Le(packet, 2, 32L);
        // Copy commandId from the originating request (bytes 22..23 LE).
        int commandId = request.getCommandId().getValue();
        packet[22] = (byte) (commandId & 0xFF);
        packet[23] = (byte) ((commandId >>> 8) & 0xFF);
        // Payload length (bytes 26..29 LE) = 0 for AdsErrorResponse.
        writeUint32Le(packet, 26, 0L);
        // AMS header errorCode (bytes 30..33 LE).
        writeUint32Le(packet, 30, rawErrorCode);
        return packet;
    }

    private static void writeUint32Le(byte[] dst, int offset, long value) {
        dst[offset] = (byte) (value & 0xFF);
        dst[offset + 1] = (byte) ((value >>> 8) & 0xFF);
        dst[offset + 2] = (byte) ((value >>> 16) & 0xFF);
        dst[offset + 3] = (byte) ((value >>> 24) & 0xFF);
    }

    private static AmsTCPPacket parseAmsPacket(byte[] frame) throws Exception {
        return AmsTCPPacket.staticParse(new ReadBufferByteBased(frame));
    }

    private static byte[] wireBytes(AmsTCPPacket packet) throws Exception {
        WriteBufferByteBased writeBuffer = new WriteBufferByteBased(new byte[packet.getLengthInBytes()]);
        packet.serialize(writeBuffer);
        return writeBuffer.getBytes();
    }

    private static Throwable rootCause(Throwable throwable) {
        Throwable current = throwable;
        while (current.getCause() != null) {
            current = current.getCause();
        }
        return current;
    }

    private static void awaitTrue(BooleanSupplier condition, long timeout, TimeUnit unit) throws InterruptedException {
        long deadline = System.currentTimeMillis() + unit.toMillis(timeout);
        while (!condition.getAsBoolean()) {
            if (System.currentTimeMillis() > deadline) {
                fail("condition not met within timeout");
            }
            Thread.sleep(10);
        }
    }

    /**
     * Deterministic in-memory transport double implementing the async data-listener contract.
     */
    static final class ScriptedAsyncTransport implements AsyncTransportInstance<TransportConfiguration> {
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private int readPosition;
        private boolean open = true;
        private final AtomicInteger writeCount = new AtomicInteger();
        private final List<byte[]> writtenFrames = new CopyOnWriteArrayList<>();
        private final CountDownLatch firstWriteLatch = new CountDownLatch(1);
        private final AtomicReference<Runnable> dataListener = new AtomicReference<>();

        synchronized void deliver(byte[] bytes) {
            buffer.writeBytes(bytes);
        }

        int writeCount() {
            return writeCount.get();
        }

        boolean awaitWrites(int expectedCount, long timeout, TimeUnit unit) throws InterruptedException {
            if (expectedCount <= 1) {
                return firstWriteLatch.await(timeout, unit);
            }
            long deadline = System.currentTimeMillis() + unit.toMillis(timeout);
            while (writeCount.get() < expectedCount) {
                if (System.currentTimeMillis() > deadline) {
                    return false;
                }
                Thread.sleep(10);
            }
            return true;
        }

        byte[] lastWrittenFrame() {
            return writtenFrames.isEmpty() ? null : writtenFrames.get(writtenFrames.size() - 1);
        }

        void runDataListener() {
            Runnable listener = dataListener.get();
            if (listener == null) {
                throw new IllegalStateException("No data listener registered");
            }
            listener.run();
        }

        @Override
        public TransportConfiguration getConfiguration() {
            return null;
        }

        @Override
        public boolean isOpen() {
            return open;
        }

        @Override
        public synchronized int getNumBytesAvailable() {
            return buffer.size() - readPosition;
        }

        @Override
        public synchronized byte[] peekReadableBytes(int numBytes) throws TransportException {
            if (numBytes > getNumBytesAvailable()) {
                throw new TransportException("peek beyond available: " + numBytes);
            }
            byte[] all = buffer.toByteArray();
            byte[] result = new byte[numBytes];
            System.arraycopy(all, readPosition, result, 0, numBytes);
            return result;
        }

        @Override
        public synchronized byte[] read(int numBytes) throws TransportException {
            byte[] result = peekReadableBytes(numBytes);
            readPosition += numBytes;
            return result;
        }

        @Override
        public void write(byte[] bytes) throws TransportException {
            writtenFrames.add(bytes.clone());
            writeCount.incrementAndGet();
            firstWriteLatch.countDown();
        }

        @Override
        public void close() {
            open = false;
        }

        @Override
        public void registerDataListener(Runnable listener) {
            dataListener.set(listener);
        }

        @Override
        public void removeDataListener() {
            dataListener.set(null);
        }
    }
}
