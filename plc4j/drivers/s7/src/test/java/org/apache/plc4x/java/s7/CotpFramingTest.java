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

import org.apache.plc4x.java.transport.cotp.CotpTransportInstance;

import org.apache.plc4x.java.transport.cotp.config.CotpTransportConfiguration;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The peer writes the TPKT length field, so it decides how the transport frames what follows. A
 * length that cannot describe a packet has to be reported, not waited on, and a packet taken off
 * the TCP stream has to be accounted for whether or not there is room for its payload.
 */
class CotpFramingTest {

    /** A real Connection Confirm from the S7 parser testsuite, so the handshake completes. */
    private static final byte[] CONNECTION_CONFIRM = decodeHex("0300001611d0000f000b00c0010ac1020311c2020100");

    private ServerSocket serverSocket;
    private ExecutorService serverExecutor;
    private int port;
    /**
     * Held until tearDown: a Socket nobody references is closed by its cleaner on the next GC, and
     * the transport under test then sees the peer hang up in the middle of the test.
     */
    private final List<Socket> peerSockets = new CopyOnWriteArrayList<>();

    private static byte[] decodeHex(String hex) {
        byte[] out = new byte[hex.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }

    @BeforeEach
    void setUp() throws Exception {
        serverSocket = new ServerSocket();
        serverSocket.bind(new InetSocketAddress("127.0.0.1", 0));
        port = serverSocket.getLocalPort();
        serverExecutor = Executors.newSingleThreadExecutor();
    }

    @AfterEach
    void tearDown() throws Exception {
        for (Socket peerSocket : peerSockets) {
            peerSocket.close();
        }
        if (serverSocket != null && !serverSocket.isClosed()) {
            serverSocket.close();
        }
        if (serverExecutor != null) {
            serverExecutor.shutdownNow();
        }
    }

    private CotpTransportConfiguration config() {
        CotpTransportConfiguration configuration = new CotpTransportConfiguration();
        configuration.cotpConnectionTimeout = 3000;
        // The driver normally fills these in from the defaults.
        configuration.connectTimeout = 5000;
        configuration.receiveBufferSize = 8192;
        configuration.sendBufferSize = 8192;
        return configuration;
    }

    /**
     * Answers the connection request, then writes whatever the test wants to send afterwards.
     */
    private CompletableFuture<Socket> peerThatConfirmsThenSends(byte[] afterHandshake) {
        return peerThatConfirmsThenSends(afterHandshake, null);
    }

    /**
     * Same, but sends what follows the handshake only once {@code release} completes, so a test
     * can wait for the transport to be connected rather than guess how long that takes.
     */
    private CompletableFuture<Socket> peerThatConfirmsThenSends(byte[] afterHandshake,
                                                                CompletableFuture<Void> release) {
        CompletableFuture<Socket> accepted = new CompletableFuture<>();
        serverExecutor.submit(() -> {
            try {
                Socket socket = serverSocket.accept();
                peerSockets.add(socket);
                InputStream in = socket.getInputStream();
                // Read the connection request (22 bytes) before answering.
                byte[] request = new byte[22];
                int read = 0;
                while (read < request.length) {
                    int n = in.read(request, read, request.length - read);
                    if (n < 0) {
                        break;
                    }
                    read += n;
                }
                OutputStream out = socket.getOutputStream();
                out.write(CONNECTION_CONFIRM);
                out.flush();
                if (afterHandshake != null && afterHandshake.length > 0) {
                    if (release != null) {
                        release.get(5, TimeUnit.SECONDS);
                    } else {
                        Thread.sleep(150);
                    }
                    out.write(afterHandshake);
                    out.flush();
                }
                accepted.complete(socket);
            } catch (Exception e) {
                accepted.completeExceptionally(e);
            }
            return null;
        });
        return accepted;
    }

    /** A real TPKT+COTP data packet from the testsuite, carrying an 18-byte S7 payload. */
    private static final byte[] GOOD_DATA_PACKET =
        decodeHex("0300001902f08132010000000000080000f0000008000803f0");

    /**
     * A TPKT header declaring a length of zero describes no packet at all, and reading zero bytes
     * consumes nothing - so the same header was framed again on the next pass, and the one after.
     * The packet queued behind it never got a turn.
     */
    @Test
    void aTpktLengthThatDescribesNoPacketDoesNotStall() throws Exception {
        byte[] crafted = new byte[4 + GOOD_DATA_PACKET.length];
        // Length 0x0000, then a packet that is perfectly readable.
        crafted[0] = 0x03;
        crafted[1] = 0x00;
        crafted[2] = 0x00;
        crafted[3] = 0x00;
        System.arraycopy(GOOD_DATA_PACKET, 0, crafted, 4, GOOD_DATA_PACKET.length);
        peerThatConfirmsThenSends(crafted);

        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, config(),
            AuditLog.builder().build());
        try {
            long deadline = System.currentTimeMillis() + 4000;
            int available = 0;
            while (available == 0 && System.currentTimeMillis() < deadline) {
                try {
                    available = instance.getNumBytesAvailable();
                } catch (RuntimeException e) {
                    // Reporting the bad header is fine; never getting past it is not.
                }
                Thread.sleep(20);
            }
            assertTrue(available > 0,
                "the packet behind an unusable TPKT header must still be delivered");
        } finally {
            instance.close();
        }
    }

    /**
     * The connect phase waits for the Connection Confirm. It used to do so by asking the transport
     * how many bytes were available, over and over, with nothing between the asks.
     */
    @Test
    void waitingForTheConnectionConfirmDoesNotBurnACore() throws Exception {
        CompletableFuture<Socket> accepted = new CompletableFuture<>();
        serverExecutor.submit(() -> {
            try {
                Socket socket = serverSocket.accept();
                peerSockets.add(socket);
                InputStream in = socket.getInputStream();
                byte[] request = new byte[22];
                int read = 0;
                while (read < request.length) {
                    int n = in.read(request, read, request.length - read);
                    if (n < 0) {
                        break;
                    }
                    read += n;
                }
                // Make the connect phase wait a while before answering.
                Thread.sleep(1200);
                OutputStream out = socket.getOutputStream();
                out.write(CONNECTION_CONFIRM);
                out.flush();
                accepted.complete(socket);
            } catch (Exception e) {
                accepted.completeExceptionally(e);
            }
            return null;
        });

        long cpuBefore = threadCpuTimeOfThisProcess();
        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, config(),
            AuditLog.builder().build());
        long cpuSpent = threadCpuTimeOfThisProcess() - cpuBefore;
        try {
            accepted.get(5, TimeUnit.SECONDS);
            // A spin burns the whole 1200 ms wait; not spinning costs whatever loading the
            // connect path's classes happens to cost on this machine, measured at ~170 ms on a
            // fast laptop and ~510 ms on a loaded CI agent. The bound sits between the two rather
            // than close to the fast figure, which is what made this fail for 508 ms of a 500 ms
            // budget without anything having regressed.
            assertTrue(cpuSpent < 800_000_000L,
                "waiting for the confirm spent " + (cpuSpent / 1_000_000) + " ms of CPU on a 1200 ms wait");
        } finally {
            instance.close();
        }
    }

    private static long threadCpuTimeOfThisProcess() {
        java.lang.management.ThreadMXBean bean = java.lang.management.ManagementFactory.getThreadMXBean();
        long total = 0;
        for (long id : bean.getAllThreadIds()) {
            long cpu = bean.getThreadCpuTime(id);
            if (cpu > 0) {
                total += cpu;
            }
        }
        return total;
    }

    /** Polls for payload until there is some or four seconds have passed. */
    private static int awaitPayload(CotpTransportInstance instance, int atLeast) throws Exception {
        long deadline = System.currentTimeMillis() + 4000;
        int available = instance.getNumBytesAvailable();
        while (available < atLeast && System.currentTimeMillis() < deadline) {
            Thread.sleep(20);
            available = instance.getNumBytesAvailable();
        }
        return available;
    }

    /** The 18 byte S7 payload GOOD_DATA_PACKET carries behind its 7 bytes of TPKT and COTP header. */
    private static byte[] goodPayload() {
        return java.util.Arrays.copyOfRange(GOOD_DATA_PACKET, 7, GOOD_DATA_PACKET.length);
    }

    /** A packet declaring the given length, its body all zeros, followed by GOOD_DATA_PACKET. */
    private static byte[] oversizedPacketThenGoodOne(int declaredLength) {
        byte[] bytes = new byte[declaredLength + GOOD_DATA_PACKET.length];
        bytes[0] = 0x03;
        bytes[2] = (byte) (declaredLength >> 8);
        bytes[3] = (byte) declaredLength;
        System.arraycopy(GOOD_DATA_PACKET, 0, bytes, declaredLength, GOOD_DATA_PACKET.length);
        return bytes;
    }

    /**
     * A packet longer than the TCP buffer can hold never arrives in full. It used to be waited for
     * all the same, and every packet behind it waited with it.
     */
    @Test
    void aPacketLongerThanTheConnectionCanHoldIsDroppedAndTheNextOneDelivered() throws Exception {
        CompletableFuture<Void> connected = new CompletableFuture<>();
        peerThatConfirmsThenSends(oversizedPacketThenGoodOne(8193), connected);

        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, config(),
            AuditLog.builder().build());
        connected.complete(null);
        try {
            assertEquals(18, awaitPayload(instance, 18), "the packet behind the over-long one is delivered");
            assertArrayEquals(goodPayload(), instance.read(18));
        } finally {
            instance.close();
        }
    }

    /**
     * A packet longer than any TPDU used to wait for room in the payload buffer it could never
     * fit in, with every packet behind it queued as well.
     */
    @Test
    void aPacketLongerThanAnyTpduIsDroppedAndTheNextOneDelivered() throws Exception {
        CompletableFuture<Void> connected = new CompletableFuture<>();
        peerThatConfirmsThenSends(oversizedPacketThenGoodOne(9000), connected);

        CotpTransportConfiguration configuration = config();
        configuration.receiveBufferSize = 65536;
        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, configuration,
            AuditLog.builder().build());
        connected.complete(null);
        try {
            assertEquals(18, awaitPayload(instance, 18), "the packet behind the over-long one is delivered");
            assertArrayEquals(goodPayload(), instance.read(18));
        } finally {
            instance.close();
        }
    }

    /**
     * The largest packet a connection can negotiate, a TPDU of 8192 bytes, used to wait for 8196
     * bytes of room in a payload buffer of 8192.
     */
    @Test
    void theLargestPacketThereIsIsDelivered() throws Exception {
        int payloadLength = 8192 - 3;
        byte[] packet = new byte[4 + 8192];
        packet[0] = 0x03;
        packet[2] = (byte) (packet.length >> 8);
        packet[3] = (byte) packet.length;
        // COTP data: header length 2, type 0xF0, last data unit with TPDU number 0.
        packet[4] = 0x02;
        packet[5] = (byte) 0xF0;
        packet[6] = (byte) 0x80;
        java.util.Arrays.fill(packet, 7, packet.length, (byte) 0x5A);
        CompletableFuture<Void> connected = new CompletableFuture<>();
        peerThatConfirmsThenSends(packet, connected);

        CotpTransportConfiguration configuration = config();
        configuration.receiveBufferSize = 65536;
        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, configuration,
            AuditLog.builder().build());
        connected.complete(null);
        try {
            assertEquals(payloadLength, awaitPayload(instance, payloadLength));
        } finally {
            instance.close();
        }
    }

    /**
     * Packets that arrive while the payload buffer is full wait in the TCP buffer. They used to
     * wait there until the peer sent something more, which a peer waiting for the answer they
     * carry never does.
     */
    @Test
    void packetsQueuedForWantOfRoomAreDeliveredOnceTheListenerMakesRoom() throws Exception {
        int packets = 5;
        int payloadLength = 4000;
        byte[] stream = new byte[packets * (7 + payloadLength)];
        for (int p = 0; p < packets; p++) {
            int offset = p * (7 + payloadLength);
            int length = 7 + payloadLength;
            stream[offset] = 0x03;
            stream[offset + 2] = (byte) (length >> 8);
            stream[offset + 3] = (byte) length;
            stream[offset + 4] = 0x02;
            stream[offset + 5] = (byte) 0xF0;
            stream[offset + 6] = (byte) 0x80;
            java.util.Arrays.fill(stream, offset + 7, offset + length, (byte) p);
        }
        CompletableFuture<Void> listenerRegistered = new CompletableFuture<>();
        serverExecutor.submit(() -> {
            Socket socket = serverSocket.accept();
            peerSockets.add(socket);
            socket.getInputStream().readNBytes(22);
            OutputStream out = socket.getOutputStream();
            out.write(CONNECTION_CONFIRM);
            out.flush();
            listenerRegistered.get(5, TimeUnit.SECONDS);
            out.write(stream);
            out.flush();
            return null;
        });

        CotpTransportConfiguration configuration = config();
        configuration.receiveBufferSize = 65536;
        CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, configuration,
            AuditLog.builder().build());
        java.io.ByteArrayOutputStream received = new java.io.ByteArrayOutputStream();
        CompletableFuture<Void> all = new CompletableFuture<>();
        try {
            // Takes everything there is, as a codec does with the complete messages it finds.
            instance.registerDataListener(() -> {
                try {
                    received.writeBytes(instance.read(instance.getNumBytesAvailable()));
                    if (received.size() == packets * payloadLength) {
                        all.complete(null);
                    }
                } catch (Exception e) {
                    all.completeExceptionally(e);
                }
            });
            listenerRegistered.complete(null);
            all.get(4, TimeUnit.SECONDS);
            byte[] bytes = received.toByteArray();
            for (int p = 0; p < packets; p++) {
                assertEquals((byte) p, bytes[p * payloadLength], "packet " + p + " in order");
            }
        } finally {
            instance.close();
        }
    }

    @Test
    void aWellFormedPacketStillConnects() {
        peerThatConfirmsThenSends(null);
        assertDoesNotThrow(() -> {
            CotpTransportInstance instance = new CotpTransportInstance("127.0.0.1", port, config(),
                AuditLog.builder().build());
            instance.close();
        });
    }
}
