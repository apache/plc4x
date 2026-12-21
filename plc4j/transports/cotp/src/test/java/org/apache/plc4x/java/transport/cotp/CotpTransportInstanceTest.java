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
package org.apache.plc4x.java.transport.cotp;

import org.apache.plc4x.java.cotp.readwrite.COTPPacket;
import org.apache.plc4x.java.cotp.readwrite.COTPPacketConnectionRequest;
import org.apache.plc4x.java.cotp.readwrite.COTPPacketConnectionResponse;
import org.apache.plc4x.java.cotp.readwrite.COTPPacketData;
import org.apache.plc4x.java.cotp.readwrite.COTPPacketDisconnectRequest;
import org.apache.plc4x.java.cotp.readwrite.COTPPacketTpduError;
import org.apache.plc4x.java.cotp.readwrite.COTPParameterTpduSize;
import org.apache.plc4x.java.cotp.readwrite.COTPProtocolClass;
import org.apache.plc4x.java.cotp.readwrite.COTPTpduSize;
import org.apache.plc4x.java.cotp.readwrite.TPKTPacket;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.transport.cotp.config.CotpTransportConfiguration;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.Test;

import java.io.DataInputStream;
import java.io.InputStream;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;

class CotpTransportInstanceTest {

    private static final int SERVER_IO_TIMEOUT_MS = 3000;

    @Test
    void constructorClosesTcpSocketWhenHandshakeTimesOut() throws Exception {
        CotpTransportConfiguration config = newConfiguration(150);
        CountDownLatch requestReceived = new CountDownLatch(1);
        CompletableFuture<Integer> nextReadAfterFailure = new CompletableFuture<>();

        withLoopbackServer(clientSocket -> {
            TPKTPacket request = readTpktPacket(clientSocket.getInputStream());
            assertInstanceOf(COTPPacketConnectionRequest.class, request.getPayload());
            requestReceived.countDown();

            // Keep the server socket open without replying and wait for client TCP FIN.
            nextReadAfterFailure.complete(clientSocket.getInputStream().read());
        }, nextReadAfterFailure, (host, port) -> {
            TransportException thrown = assertThrows(TransportException.class, () ->
                new CotpTransportInstance(host, port, config, AuditLog.builder().build())
            );

            assertEquals("Failed to establish COTP connection", thrown.getMessage());
            assertTrue(hasCauseMessage(thrown, "COTP connection timeout"),
                "Original handshake timeout cause should be preserved");
            assertTrue(requestReceived.await(2, TimeUnit.SECONDS),
                "Server should receive COTP Connection Request");
            assertEquals(-1, nextReadAfterFailure.get(2, TimeUnit.SECONDS),
                "Client TCP socket should be closed (EOF on server socket) after handshake timeout");
        });
    }

    @Test
    void constructorClosesTcpSocketWhenRemoteRejectsWithTpduError() throws Exception {
        CotpTransportConfiguration config = newConfiguration(2000);
        CountDownLatch requestReceived = new CountDownLatch(1);
        CompletableFuture<Integer> nextReadAfterRejection = new CompletableFuture<>();

        byte[] tpduErrorBytes = serializeTpkt(new COTPPacketTpduError(
            List.of(),
            new byte[0],
            0x000F,
            (short) 0x01
        ));

        withLoopbackServer(clientSocket -> {
            TPKTPacket request = readTpktPacket(clientSocket.getInputStream());
            assertInstanceOf(COTPPacketConnectionRequest.class, request.getPayload());
            requestReceived.countDown();

            clientSocket.getOutputStream().write(tpduErrorBytes);
            clientSocket.getOutputStream().flush();

            // Keep the server socket open and wait for client TCP FIN.
            nextReadAfterRejection.complete(clientSocket.getInputStream().read());
        }, nextReadAfterRejection, (host, port) -> {
            TransportException thrown = assertThrows(TransportException.class, () ->
                new CotpTransportInstance(host, port, config, AuditLog.builder().build())
            );

            assertEquals("Failed to establish COTP connection", thrown.getMessage());
            assertTrue(hasCauseMessage(thrown, "COTP connection rejected by remote"),
                "Original TPDU rejection cause should be preserved");
            assertTrue(requestReceived.await(2, TimeUnit.SECONDS),
                "Server should receive COTP Connection Request");
            assertEquals(-1, nextReadAfterRejection.get(2, TimeUnit.SECONDS),
                "Client TCP socket should be closed (EOF on server socket) after TPDU rejection");
        });
    }

    @Test
    void successfulHandshakeLeavesTcpConnectionOpen() throws Exception {
        CotpTransportConfiguration config = newConfiguration(2000);
        CompletableFuture<TPKTPacket> dataPacketReceived = new CompletableFuture<>();
        CompletableFuture<TPKTPacket> disconnectPacketReceived = new CompletableFuture<>();
        CompletableFuture<Boolean> eofAfterClose = new CompletableFuture<>();

        byte[] connectionConfirmBytes = serializeTpkt(new COTPPacketConnectionResponse(
            List.of(new COTPParameterTpduSize(COTPTpduSize.SIZE_1024)),
            new byte[0],
            0x000F,
            0x0001,
            COTPProtocolClass.CLASS_0
        ));

        withLoopbackServer(clientSocket -> {
            InputStream in = clientSocket.getInputStream();

            TPKTPacket request = readTpktPacket(in);
            assertInstanceOf(COTPPacketConnectionRequest.class, request.getPayload());

            clientSocket.getOutputStream().write(connectionConfirmBytes);
            clientSocket.getOutputStream().flush();

            dataPacketReceived.complete(readTpktPacket(in));
            disconnectPacketReceived.complete(readTpktPacket(in));
            while (in.read() != -1) {
                // Drain any trailing bytes written before TCP FIN.
            }
            eofAfterClose.complete(true);
        }, eofAfterClose, (host, port) -> {
            CotpTransportInstance instance = new CotpTransportInstance(
                host,
                port,
                config,
                AuditLog.builder().build()
            );

            try {
                assertTrue(instance.isOpen(), "COTP transport should remain open after Connection Confirm");
                assertEquals(1024, config.cotpTpduSize);

                byte[] payload = new byte[]{0x12, 0x34};
                instance.write(payload);
                TPKTPacket receivedData = dataPacketReceived.get(2, TimeUnit.SECONDS);
                assertInstanceOf(COTPPacketData.class, receivedData.getPayload());
                assertArrayEquals(payload, receivedData.getPayload().getPayload());
                assertTrue(instance.isOpen(), "COTP transport should remain open during active session");
            } finally {
                instance.close();
            }

            assertFalse(instance.isOpen(), "COTP transport should report closed after close()");
            TPKTPacket receivedDisconnect = disconnectPacketReceived.get(2, TimeUnit.SECONDS);
            assertInstanceOf(COTPPacketDisconnectRequest.class, receivedDisconnect.getPayload());
            assertTrue(eofAfterClose.get(2, TimeUnit.SECONDS));
        });
    }

    @FunctionalInterface
    private interface ServerTask {
        void handle(Socket clientSocket) throws Exception;
    }

    @FunctionalInterface
    private interface ClientTask {
        void run(String host, int port) throws Exception;
    }

    private static void withLoopbackServer(
            ServerTask serverTask,
            CompletableFuture<?> serverOutcome,
            ClientTask clientTask) throws Exception {
        ServerSocket serverSocket = new ServerSocket(0, 1, InetAddress.getLoopbackAddress());
        ExecutorService serverExecutor = Executors.newSingleThreadExecutor();
        try {
            serverSocket.setSoTimeout(SERVER_IO_TIMEOUT_MS);
            serverExecutor.submit(() -> {
                try (Socket clientSocket = serverSocket.accept()) {
                    clientSocket.setSoTimeout(SERVER_IO_TIMEOUT_MS);
                    serverTask.handle(clientSocket);
                } catch (Throwable t) {
                    serverOutcome.completeExceptionally(t);
                }
            });

            clientTask.run(
                serverSocket.getInetAddress().getHostAddress(),
                serverSocket.getLocalPort()
            );
        } finally {
            serverSocket.close();
            serverExecutor.shutdownNow();
            assertTrue(serverExecutor.awaitTermination(2, TimeUnit.SECONDS));
        }
    }

    private static CotpTransportConfiguration newConfiguration(int cotpTimeoutMs) {
        CotpTransportConfiguration config = new CotpTransportConfiguration();
        config.connectTimeout = 2000;
        config.receiveBufferSize = 81920;
        config.cotpConnectionTimeout = cotpTimeoutMs;
        return config;
    }

    private static TPKTPacket readTpktPacket(InputStream in) throws Exception {
        DataInputStream dataIn = new DataInputStream(in);
        byte[] header = new byte[4];
        dataIn.readFully(header);
        int totalLength = ((header[2] & 0xFF) << 8) | (header[3] & 0xFF);
        byte[] packetBytes = new byte[totalLength];
        System.arraycopy(header, 0, packetBytes, 0, 4);
        dataIn.readFully(packetBytes, 4, totalLength - 4);
        return TPKTPacket.staticParse(new ReadBufferByteBased(packetBytes));
    }

    private static byte[] serializeTpkt(COTPPacket payload) throws Exception {
        TPKTPacket tpktPacket = new TPKTPacket(payload);
        WriteBufferByteBased writeBuffer = new WriteBufferByteBased(new byte[tpktPacket.getLengthInBytes()]);
        tpktPacket.serialize(writeBuffer);
        return writeBuffer.getBytes();
    }

    private static boolean hasCauseMessage(Throwable throwable, String substring) {
        Throwable current = throwable;
        while (current != null) {
            if (current.getMessage() != null && current.getMessage().contains(substring)) {
                return true;
            }
            current = current.getCause();
        }
        return false;
    }
}
