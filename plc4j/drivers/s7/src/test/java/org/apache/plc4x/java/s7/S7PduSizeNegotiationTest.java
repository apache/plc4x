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

import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.s7.readwrite.COTPPacket;
import org.apache.plc4x.java.s7.readwrite.COTPPacketConnectionResponse;
import org.apache.plc4x.java.s7.readwrite.COTPPacketData;
import org.apache.plc4x.java.s7.readwrite.COTPParameter;
import org.apache.plc4x.java.s7.readwrite.COTPParameterTpduSize;
import org.apache.plc4x.java.s7.readwrite.COTPProtocolClass;
import org.apache.plc4x.java.s7.readwrite.COTPTpduSize;
import org.apache.plc4x.java.s7.readwrite.S7MessageResponseData;
import org.apache.plc4x.java.s7.readwrite.S7ParameterSetupCommunication;
import org.apache.plc4x.java.s7.readwrite.TPKTPacket;
import org.apache.plc4x.java.spi.buffers.api.WriteBuffer;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.transport.cotp.CotpTransportInstance;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import java.io.DataInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;

/**
 * What the driver asks for when it connects: the COTP TPDU size of the connection request and the
 * PDU size of the S7 setup communication. Without {@code cotp.tpdu-size} the TPDU size is the
 * smallest that holds {@code pdu-size} and the setup asks for that size minus 16 bytes, as plc4go
 * does (the shared testsuite in protocols/s7 pins the default: TPDU 1024, PDU 1008). An explicit
 * {@code cotp.tpdu-size} is sent as it is, and the setup then asks for {@code pdu-size} as it is.
 */
class S7PduSizeNegotiationTest {

    private static final int TIMEOUT_MS = 10000;

    private ServerSocket serverSocket;
    private ExecutorService peerExecutor;

    @BeforeEach
    void setUp() throws Exception {
        serverSocket = new ServerSocket();
        serverSocket.bind(new InetSocketAddress("127.0.0.1", 0));
        peerExecutor = Executors.newSingleThreadExecutor();
    }

    @AfterEach
    void tearDown() throws Exception {
        serverSocket.close();
        peerExecutor.shutdownNow();
    }

    @ParameterizedTest(name = "[{index}] ''{0}'' -> TPDU {1}, PDU {2}")
    @CsvSource(delimiter = '|', value = {
        // No cotp.tpdu-size: derived from pdu-size, as plc4go does.
        "                                          | 1024 | 1008",
        "pdu-size=1024                             | 1024 | 1008",
        "pdu-size=240                              |  256 |  240",
        "pdu-size=480                              |  512 |  496",
        "pdu-size=960                              | 1024 | 1008",
        "pdu-size=1920                             | 2048 | 2032",
        "pdu-size=8192                             | 8192 | 8176",
        // A LOGO left at the default pdu-size works from 480.
        "controller-type=LOGO                      |  512 |  496",
        // An explicit cotp.tpdu-size wins, and pdu-size is asked for as it is.
        "cotp.tpdu-size=1024                       | 1024 | 1024",
        "pdu-size=480&cotp.tpdu-size=8192          | 8192 |  480",
        "pdu-size=240&cotp.tpdu-size=256           |  256 |  240",
    })
    void theConnectAsksForTheDerivedSizes(String parameters, int expectedTpduSize, int expectedPduSize)
            throws Exception {
        CompletableFuture<Integer> tpduSizeAsked = new CompletableFuture<>();
        CompletableFuture<Integer> pduSizeAsked = new CompletableFuture<>();
        peerExecutor.submit(() -> answerConnect(null, tpduSizeAsked, pduSizeAsked));

        int negotiatedTpduSize = connect(parameters);

        assertEquals(expectedTpduSize, tpduSizeAsked.get(TIMEOUT_MS, TimeUnit.MILLISECONDS), "COTP TPDU size");
        assertEquals(expectedPduSize, pduSizeAsked.get(TIMEOUT_MS, TimeUnit.MILLISECONDS), "S7 PDU size");
        assertEquals(expectedTpduSize, negotiatedTpduSize, "confirmed COTP TPDU size");
    }

    /**
     * The TPDU size the PLC confirms is kept by the transport; the configuration still says that
     * cotp.tpdu-size was not given.
     */
    @Test
    void theTpduSizeThePlcConfirmsIsKeptByTheTransport() throws Exception {
        CompletableFuture<Integer> tpduSizeAsked = new CompletableFuture<>();
        CompletableFuture<Integer> pduSizeAsked = new CompletableFuture<>();
        peerExecutor.submit(() -> answerConnect(COTPTpduSize.SIZE_256, tpduSizeAsked, pduSizeAsked));

        assertEquals(256, connect(""));
        assertEquals(1024, tpduSizeAsked.get(TIMEOUT_MS, TimeUnit.MILLISECONDS));
    }

    /** Connects with the given parameters and returns the TPDU size the transport negotiated. */
    private int connect(String parameters) throws Exception {
        // The controller type is pinned so that the connect does not probe the SZL.
        String query = "controller-type=S7_1500";
        if (parameters != null && !parameters.isBlank()) {
            query = parameters.contains("controller-type") ? parameters : query + "&" + parameters;
        }
        try (PlcConnection connection = new S7Driver().getConnection(
                "s7://127.0.0.1:" + serverSocket.getLocalPort() + "?" + query)) {
            connection.connect();
            CotpTransportInstance transport = (CotpTransportInstance) ((S7CotpConnection) connection).getTransportInstance();
            assertEquals(query.contains("cotp.tpdu-size"), transport.getConfiguration().isTpduSizeGiven(),
                "only a cotp.tpdu-size of the connection string counts as given, not the size the PLC confirmed");
            return transport.getNegotiatedTpduSize();
        }
    }

    /**
     * Plays the PLC: confirms the COTP connection with the given TPDU size (null: the one asked for)
     * and answers the setup communication with the PDU size asked for. Keeps reading until the
     * driver hangs up.
     */
    private void answerConnect(COTPTpduSize confirmedTpduSize, CompletableFuture<Integer> tpduSizeAsked,
                               CompletableFuture<Integer> pduSizeAsked) {
        try (Socket socket = serverSocket.accept()) {
            socket.setSoTimeout(TIMEOUT_MS);
            DataInputStream in = new DataInputStream(socket.getInputStream());
            OutputStream out = socket.getOutputStream();

            COTPPacket connectionRequest = readPacket(in).getPayload();
            COTPTpduSize tpduSize = connectionRequest.getParameters().stream()
                .filter(COTPParameterTpduSize.class::isInstance)
                .map(parameter -> ((COTPParameterTpduSize) parameter).getTpduSize())
                .findFirst().orElseThrow();
            tpduSizeAsked.complete(tpduSize.getSizeInBytes());
            List<COTPParameter> confirmParameters = List.of(
                new COTPParameterTpduSize(confirmedTpduSize != null ? confirmedTpduSize : tpduSize));
            write(out, new TPKTPacket(new COTPPacketConnectionResponse(
                confirmParameters, null, 0x000F, 0x0001, COTPProtocolClass.CLASS_0)));

            COTPPacket setupRequest = readPacket(in).getPayload();
            S7ParameterSetupCommunication setup = (S7ParameterSetupCommunication) setupRequest.getPayload().getParameter();
            pduSizeAsked.complete(setup.getPduLength());
            write(out, new TPKTPacket(new COTPPacketData(List.of(), new S7MessageResponseData(
                setupRequest.getPayload().getTpduReference(),
                new S7ParameterSetupCommunication(setup.getMaxAmqCaller(), setup.getMaxAmqCallee(), setup.getPduLength()),
                null, (short) 0, (short) 0), true, (byte) 0)));

            while (in.read() != -1) {
                // Drain until the driver closes the connection.
            }
        } catch (Throwable e) {
            tpduSizeAsked.completeExceptionally(e);
            pduSizeAsked.completeExceptionally(e);
        }
    }

    private static TPKTPacket readPacket(DataInputStream in) throws Exception {
        byte[] header = new byte[4];
        in.readFully(header);
        int length = ((header[2] & 0xFF) << 8) | (header[3] & 0xFF);
        byte[] packet = new byte[length];
        System.arraycopy(header, 0, packet, 0, header.length);
        in.readFully(packet, header.length, length - header.length);
        return TPKTPacket.staticParse(new ReadBufferByteBased(packet));
    }

    private static void write(OutputStream out, TPKTPacket packet) throws Exception {
        WriteBuffer writeBuffer = new WriteBufferByteBased(new byte[packet.getLengthInBytes()]);
        packet.serialize(writeBuffer);
        try {
            out.write(writeBuffer.getBytes());
            out.flush();
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
    }
}
