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
package org.apache.plc4x.java.s7;

import org.apache.plc4x.java.cotp.readwrite.COTPPacketTpduError;
import org.apache.plc4x.java.cotp.readwrite.TPKTPacket;
import org.apache.plc4x.java.spi.buffers.api.WriteBuffer;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.transport.cotp.CotpTransportInstance;
import org.apache.plc4x.java.transport.cotp.config.CotpTransportConfiguration;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.fail;

/**
 * A failed COTP handshake has to close the TCP connection it was made on - see GH-2907. The
 * constructor used to throw and leave the socket and its read thread open until the peer hung up.
 * <p>
 * The peer here never closes its own side, so the end of stream it reads can only come from the
 * transport under test.
 */
class CotpHandshakeFailureTest {

    /** The Connection Request the transport sends with the default TSAPs and TPDU size. */
    private static final int CONNECTION_REQUEST_LENGTH = 22;

    /** How long the peer waits for the end of stream before calling the socket leaked. */
    private static final int PEER_READ_TIMEOUT_MS = 5000;

    private ServerSocket serverSocket;
    private ExecutorService peerExecutor;
    /**
     * Held until tearDown: a Socket nobody references is closed by its cleaner on the next GC, and
     * the transport under test would then see the peer hang up, which is the very thing the tests
     * must not mistake for a close by the transport.
     */
    private final List<Socket> peerSockets = new CopyOnWriteArrayList<>();

    @BeforeEach
    void setUp() throws Exception {
        serverSocket = new ServerSocket();
        serverSocket.bind(new InetSocketAddress("127.0.0.1", 0));
        peerExecutor = Executors.newSingleThreadExecutor();
    }

    @AfterEach
    void tearDown() throws Exception {
        for (Socket peerSocket : peerSockets) {
            peerSocket.close();
        }
        serverSocket.close();
        peerExecutor.shutdownNow();
    }

    @Test
    void handshakeTimeoutClosesTheTcpConnection() throws Exception {
        CompletableFuture<Socket> peer = peerThatAnswers(null);
        CotpTransportConfiguration configuration = configuration();
        configuration.cotpConnectionTimeout = 200;

        assertThrows(TransportException.class, () -> new CotpTransportInstance(
            "127.0.0.1", serverSocket.getLocalPort(), configuration, AuditLog.builder().build()));

        assertPeerReadsEndOfStream(peer.get(PEER_READ_TIMEOUT_MS, TimeUnit.MILLISECONDS));
    }

    @Test
    void rejectedHandshakeClosesTheTcpConnection() throws Exception {
        CompletableFuture<Socket> peer = peerThatAnswers(tpduError());
        CotpTransportConfiguration configuration = configuration();
        configuration.cotpConnectionTimeout = PEER_READ_TIMEOUT_MS;

        TransportException exception = assertThrows(TransportException.class, () -> new CotpTransportInstance(
            "127.0.0.1", serverSocket.getLocalPort(), configuration, AuditLog.builder().build()));

        assertRootCauseMessage(exception, "COTP connection rejected by remote");
        assertPeerReadsEndOfStream(peer.get(PEER_READ_TIMEOUT_MS, TimeUnit.MILLISECONDS));
    }

    private static CotpTransportConfiguration configuration() {
        CotpTransportConfiguration configuration = new CotpTransportConfiguration();
        // The driver normally fills these in from the defaults.
        configuration.connectTimeout = 5000;
        configuration.receiveBufferSize = 8192;
        configuration.sendBufferSize = 8192;
        return configuration;
    }

    /**
     * Accepts the connection, reads the Connection Request and sends the given answer, if any.
     * The socket stays open: only the test's tearDown closes it.
     */
    private CompletableFuture<Socket> peerThatAnswers(byte[] answer) {
        CompletableFuture<Socket> accepted = new CompletableFuture<>();
        peerExecutor.submit(() -> {
            try {
                Socket socket = serverSocket.accept();
                peerSockets.add(socket);
                socket.setSoTimeout(PEER_READ_TIMEOUT_MS);
                byte[] request = socket.getInputStream().readNBytes(CONNECTION_REQUEST_LENGTH);
                assertEquals(CONNECTION_REQUEST_LENGTH, request.length, "connection request");
                if (answer != null) {
                    OutputStream out = socket.getOutputStream();
                    out.write(answer);
                    out.flush();
                }
                accepted.complete(socket);
            } catch (Throwable e) {
                accepted.completeExceptionally(e);
            }
        });
        return accepted;
    }

    /** An ER TPDU, the answer of a device that refuses the connection. */
    private static byte[] tpduError() throws Exception {
        TPKTPacket packet = new TPKTPacket(new COTPPacketTpduError(new ArrayList<>(), new byte[0], 0x000F, (short) 0));
        WriteBuffer writeBuffer = new WriteBufferByteBased(new byte[packet.getLengthInBytes()]);
        packet.serialize(writeBuffer);
        return writeBuffer.getBytes();
    }

    private static void assertPeerReadsEndOfStream(Socket peerSocket) throws Exception {
        InputStream in = peerSocket.getInputStream();
        try {
            assertEquals(-1, in.read(), "the transport sent more than the connection request");
        } catch (SocketTimeoutException e) {
            fail("the transport did not close the TCP connection within " + PEER_READ_TIMEOUT_MS + " ms");
        }
        assertFalse(peerSocket.isClosed(), "the peer closed its own side");
    }

    private static void assertRootCauseMessage(Throwable exception, String expected) {
        Throwable cause = exception;
        while (cause.getCause() != null) {
            cause = cause.getCause();
        }
        assertEquals(expected, cause.getMessage());
    }
}
