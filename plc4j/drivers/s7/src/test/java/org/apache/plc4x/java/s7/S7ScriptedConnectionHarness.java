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

import org.apache.plc4x.java.s7.configuration.S7Configuration;
import org.apache.plc4x.java.s7.readwrite.ControllerType;
import org.apache.plc4x.java.s7.readwrite.S7Message;
import org.apache.plc4x.java.s7.readwrite.S7MessageResponseData;
import org.apache.plc4x.java.s7.readwrite.S7MessageUserData;
import org.apache.plc4x.java.s7.readwrite.S7ParameterReadVarResponse;
import org.apache.plc4x.java.s7.readwrite.S7ParameterSetupCommunication;
import org.apache.plc4x.java.s7.readwrite.S7ParameterWriteVarResponse;
import org.apache.plc4x.java.s7.readwrite.S7ParameterUserData;
import org.apache.plc4x.java.s7.readwrite.S7ParameterUserDataItem;
import org.apache.plc4x.java.s7.readwrite.S7ParameterUserDataItemCPUFunctions;
import org.apache.plc4x.java.s7.readwrite.S7PayloadReadVarResponse;
import org.apache.plc4x.java.s7.readwrite.S7PayloadUserData;
import org.apache.plc4x.java.s7.readwrite.S7PayloadUserDataItemCpuFunctionReadSzlRequest;
import org.apache.plc4x.java.s7.readwrite.S7PayloadUserDataItemCpuFunctionReadSzlResponse;
import org.apache.plc4x.java.s7.readwrite.S7PayloadWriteVarResponse;
import org.apache.plc4x.java.s7.readwrite.S7VarPayloadDataItem;
import org.apache.plc4x.java.s7.readwrite.S7VarPayloadStatusItem;
import org.apache.plc4x.java.s7.readwrite.DataTransportErrorCode;
import org.apache.plc4x.java.s7.readwrite.DataTransportSize;
import org.apache.plc4x.java.s7.readwrite.TransportSize;
import org.apache.plc4x.java.s7.readwrite.S7VarRequestParameterItemAddress;
import org.apache.plc4x.java.s7.readwrite.S7ParameterReadVarRequest;
import org.apache.plc4x.java.s7.readwrite.S7AddressAny;
import org.apache.plc4x.java.s7.readwrite.SzlId;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.transports.api.AsyncTransportInstance;
import org.apache.plc4x.java.spi.transports.api.config.TransportConfiguration;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;

import java.io.ByteArrayOutputStream;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Brings up a real {@link S7CotpConnection} against an in-memory transport, so behaviour that
 * only shows up on a connected driver (per-tag response codes, what actually reaches the wire)
 * can be tested without a PLC.
 * <p>
 * Connecting an S7 driver is a three step conversation - COTP connection request, S7 setup
 * communication, and an SZL identification probe - and the connection blocks until it is done.
 * A responder thread answers each outgoing frame with a canned reply, which is enough to get
 * the connection into its normal operating state.
 */
public final class S7ScriptedConnectionHarness {

    private S7ScriptedConnectionHarness() {
    }

    /**
     * Connects an S7 connection wired to the given transport, scripting the handshake.
     */
    public static S7CotpConnection newConnectedConnection(ScriptedS7Transport transport) throws Exception {
        return newConnectedConnection(transport, new S7ParameterSetupCommunication(8, 8, 240));
    }

    /**
     * Connects an S7 connection wired to the given transport, answering its setup communication
     * request with the given parameters.
     */
    public static S7CotpConnection newConnectedConnection(ScriptedS7Transport transport,
                                                          S7ParameterSetupCommunication setup) throws Exception {
        S7Configuration configuration = new S7Configuration();
        // Pinning the controller type makes the driver skip the SZL capability probe, so the
        // handshake is just COTP connect + S7 setup communication.
        configuration.setControllerType(ControllerType.S7_300);
        S7CotpConnection connection = new S7CotpConnection(configuration, transport,
            AuditLog.builder().build());

        // The handshake blocks, so it has to run while the responder feeds it answers.
        AtomicReference<Exception> failure = new AtomicReference<>();
        Thread connectThread = new Thread(() -> {
            try {
                connection.connect();
            } catch (Exception e) {
                failure.set(e);
            }
        }, "s7-harness-connect");
        connectThread.setDaemon(true);

        AtomicBoolean handshakeDone = new AtomicBoolean(false);
        Thread responder = new Thread(() -> {
            int answered = 0;
            while (!handshakeDone.get()) {
                if (transport.writeCount() > answered) {
                    byte[] reply = replyFor(answered, transport.writtenFrames().get(answered), setup);
                    answered++;
                    if (reply != null) {
                        if (Boolean.getBoolean("s7harness.debug")) {
                            System.out.println("HARNESS: replying to frame " + (answered - 1)
                                + " with " + java.util.HexFormat.of().formatHex(reply)
                                + " (listener registered: " + transport.hasDataListener() + ")");
                        }
                        transport.deliver(reply);
                        transport.runDataListener();
                    }
                }
                try {
                    Thread.sleep(5);
                } catch (InterruptedException e) {
                    Thread.currentThread().interrupt();
                    return;
                }
            }
        }, "s7-harness-responder");
        responder.setDaemon(true);

        responder.start();
        connectThread.start();
        connectThread.join(15_000);
        handshakeDone.set(true);

        if (failure.get() != null) {
            throw failure.get();
        }
        if (connectThread.isAlive()) {
            throw new IllegalStateException("S7 handshake did not complete");
        }
        transport.resetCounters();
        return connection;
    }

    /**
     * The canned reply for the n-th frame the driver sends during the handshake. The third
     * frame is the SZL capability probe, which the driver is designed to survive failing - it
     * just marks UserData services unavailable - so it is left unanswered.
     */
    private static byte[] replyFor(int frameIndex, byte[] request, S7ParameterSetupCommunication setup) {
        try {
            if (frameIndex == 0) {
                // Responses are correlated by tpdu reference, so echo the one the driver used.
                return s7SetupCommunicationResponse(tpduReferenceOf(request), setup);
            }
            return null;
        } catch (Exception e) {
            throw new IllegalStateException("Could not build handshake reply " + frameIndex, e);
        }
    }

    /** Digs the S7 tpdu reference out of a frame the driver just sent. */
    private static int tpduReferenceOf(byte[] frame) throws Exception {
        return S7Message.staticParse(readBuffer(frame)).getTpduReference();
    }

    /** An outgoing frame as the S7 message it carries, for tests that inspect what went out. */
    public static S7Message parseFrame(byte[] frame) throws Exception {
        return S7Message.staticParse(readBuffer(frame));
    }

    /** Same, for tests that need to answer a specific request they watched go out. */
    public static int tpduReferenceOfFrame(byte[] frame) throws Exception {
        return tpduReferenceOf(frame);
    }

    /**
     * A response carrying an error class/code in the S7 header and nothing else, which is what a
     * controller sends when it refuses the whole request rather than individual items.
     */
    public static byte[] headerErrorResponse(int tpduReference, int errorClass, int errorCode) throws Exception {
        return wireBytes(new S7MessageResponseData(tpduReference, null, null,
            (short) errorClass, (short) errorCode));
    }

    /**
     * A read-var response carrying one item with the given raw data, which is what a controller
     * sends back for a single-item read request.
     */
    public static byte[] readVarResponse(int tpduReference, DataTransportSize transportSize, byte[] data)
        throws Exception {
        return wireBytes(new S7MessageResponseData(tpduReference,
            new S7ParameterReadVarResponse((short) 1),
            new S7PayloadReadVarResponse(List.of(
                new S7VarPayloadDataItem(DataTransportErrorCode.OK, transportSize, data))),
            (short) 0, (short) 0));
    }

    /**
     * Plays a PLC holding the given data block for every read request the driver sends until the
     * future completes: each single-item read is answered with the memory it asks for. Chunks
     * go out one after another, so each request is answered as it arrives.
     *
     * @param requests collects the frames that were answered
     * @param failing  index of a request to answer with {@code ACCESS_DENIED} instead, or -1
     */
    public static void answerReadsFromDataBlock(ScriptedS7Transport transport, CompletableFuture<?> future,
                                                byte[] db, List<byte[]> requests, int failing)
        throws Exception {
        long deadline = System.currentTimeMillis() + 5_000;
        while (!future.isDone() && System.currentTimeMillis() < deadline) {
            if (transport.writeCount() > requests.size()) {
                byte[] request = transport.writtenFrames().get(requests.size());
                boolean fail = requests.size() == failing;
                requests.add(request);
                transport.deliver(readFromDataBlock(request, db, fail));
                transport.runDataListener();
            } else {
                Thread.sleep(5);
            }
        }
    }

    private static byte[] readFromDataBlock(byte[] request, byte[] db, boolean fail) throws Exception {
        S7ParameterReadVarRequest parameter = (S7ParameterReadVarRequest) parseFrame(request).getParameter();
        if (parameter.getItems().size() != 1) {
            throw new IllegalStateException("expected a single-item read, got " + parameter.getItems().size());
        }
        S7AddressAny address = (S7AddressAny)
            ((S7VarRequestParameterItemAddress) parameter.getItems().get(0)).getAddress();
        int start = address.getByteAddress();
        byte[] data;
        DataTransportSize transportSize;
        if (address.getTransportSize() == TransportSize.BOOL) {
            data = new byte[]{(byte) ((db[start] >> address.getBitAddress()) & 0x01)};
            transportSize = DataTransportSize.BIT;
        } else {
            if (address.getBitAddress() != 0) {
                throw new IllegalStateException("only a BOOL read has a bit address, got " + address);
            }
            data = Arrays.copyOfRange(db, start,
                start + address.getNumberOfElements() * address.getTransportSize().getSizeInBytes());
            transportSize = DataTransportSize.BYTE_WORD_DWORD;
        }
        return wireBytes(new S7MessageResponseData(tpduReferenceOf(request),
            new S7ParameterReadVarResponse((short) 1),
            new S7PayloadReadVarResponse(List.of(fail
                ? new S7VarPayloadDataItem(DataTransportErrorCode.ACCESS_DENIED, DataTransportSize.NULL, new byte[0])
                : new S7VarPayloadDataItem(DataTransportErrorCode.OK, transportSize, data))),
            (short) 0, (short) 0));
    }

    /** A write-var response carrying the given status for each item of the request, in order. */
    public static byte[] writeVarResponse(int tpduReference, List<DataTransportErrorCode> statuses)
        throws Exception {
        return wireBytes(new S7MessageResponseData(tpduReference,
            new S7ParameterWriteVarResponse((short) statuses.size()),
            new S7PayloadWriteVarResponse(statuses.stream().map(S7VarPayloadStatusItem::new).toList()),
            (short) 0, (short) 0));
    }

    /**
     * The SZL-ID an outgoing ReadSZL request asks for, as the 16-bit value Siemens documents
     * it by (type class, partial-list extension, partial list) — so a test can answer each
     * request according to which list it is.
     */
    public static int szlIdOfRequest(byte[] frame) throws Exception {
        S7Message message = S7Message.staticParse(readBuffer(frame));
        S7PayloadUserData payload = (S7PayloadUserData) message.getPayload();
        for (Object item : payload.getItems()) {
            if (item instanceof S7PayloadUserDataItemCpuFunctionReadSzlRequest request) {
                SzlId szlId = request.getSzlId();
                return ((szlId.getTypeClass().getValue() & 0x0F) << 12)
                    | ((szlId.getSublistExtract() & 0x0F) << 8)
                    | (szlId.getSublistList().getValue() & 0xFF);
            }
        }
        throw new IllegalStateException("frame is not a ReadSZL request");
    }

    /** A ReadSZL response carrying the given raw data section, complete in one PDU. */
    public static byte[] szlResponse(int tpduReference, byte[] szlData) throws Exception {
        return szlResponse(tpduReference, szlData, 0, 0);
    }

    /**
     * A ReadSZL response chunk. {@code lastDataUnit} non-zero is how a CPU says it still holds
     * the rest of the list; {@code sequenceNumber} is the sequence the client has to echo to
     * fetch the next chunk.
     */
    public static byte[] szlResponse(int tpduReference, byte[] szlData, int sequenceNumber,
                                     int lastDataUnit) throws Exception {
        return wireBytes(new S7MessageUserData(tpduReference,
            new S7ParameterUserData(List.of(
                cpuFunctionsResponseParameter(0, sequenceNumber, lastDataUnit))),
            new S7PayloadUserData(List.of(new S7PayloadUserDataItemCpuFunctionReadSzlResponse(
                DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING,
                szlData.length, szlData)))));
    }

    /**
     * The sequence number on an outgoing ReadSZL request. Zero on a first request; a
     * continuation echoes the sequence the PLC assigned.
     */
    public static int sequenceNumberOfRequest(byte[] frame) throws Exception {
        S7Message message = S7Message.staticParse(readBuffer(frame));
        for (S7ParameterUserDataItem item
                : ((S7ParameterUserData) message.getParameter()).getItems()) {
            if (item instanceof S7ParameterUserDataItemCPUFunctions cpu) {
                return cpu.getSequenceNumber();
            }
        }
        throw new IllegalStateException("frame carries no CPU-functions parameter");
    }

    /**
     * What a controller sends when it does not implement the requested SZL-ID: a ReadSZL
     * response whose CPU-functions parameter carries a non-zero error code and no payload.
     */
    public static byte[] szlErrorResponse(int tpduReference, int errorCode) throws Exception {
        return wireBytes(new S7MessageUserData(tpduReference,
            new S7ParameterUserData(List.of(cpuFunctionsResponseParameter(errorCode, 0, 0))),
            new S7PayloadUserData(List.of())));
    }

    private static S7ParameterUserDataItem cpuFunctionsResponseParameter(int errorCode,
                                                                        int sequenceNumber,
                                                                        int lastDataUnit) {
        return new S7ParameterUserDataItemCPUFunctions(
            (short) 0x12,               // method
            (byte) 0x08,                // cpuFunctionType: response
            (byte) 0x04,                // cpuFunctionGroup: CPU
            (short) 0x01,               // cpuSubfunction: ReadSZL
            (short) sequenceNumber,
            (short) 0x00, (short) lastDataUnit, errorCode);
    }

    private static byte[] s7SetupCommunicationResponse(int tpduReference, S7ParameterSetupCommunication setup)
        throws Exception {
        S7Message message = new S7MessageResponseData(tpduReference, setup, null, (short) 0, (short) 0);
        return wireBytes(message);
    }

    /**
     * The COTP/TPKT framing is done by the transport this driver sits on, so what the driver
     * itself reads and writes are plain S7 messages.
     */
    private static byte[] wireBytes(S7Message message) throws Exception {
        WriteBufferByteBased writeBuffer = new WriteBufferByteBased(new byte[message.getLengthInBytes()],
            ENCODING_OPTIONS);
        message.serialize(writeBuffer);
        return writeBuffer.getBytes();
    }

    private static ReadBufferByteBased readBuffer(byte[] data) {
        return new ReadBufferByteBased(data, ENCODING_OPTIONS);
    }

    /**
     * The generated S7 parsers/serializers require these to be set on the buffer - the driver's
     * message codec configures the very same ones.
     */
    private static final WithOption[] ENCODING_OPTIONS = {
        WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
        WithOption.WithSignedIntegerEncoding("twos-complement"),
        WithOption.WithFloatEncoding("IEEE754"),
        WithByteBasedOption.WithByteOrder("BIG_ENDIAN")
    };

    /**
     * In-memory transport double: records everything the driver writes and lets a test feed
     * bytes back in. Mirrors the scripted transport used by the Modbus tests.
     */
    public static final class ScriptedS7Transport implements AsyncTransportInstance<TransportConfiguration> {
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private int readPosition;
        private boolean open = true;
        private final AtomicInteger writeCount = new AtomicInteger();
        private final List<byte[]> writtenFrames = new CopyOnWriteArrayList<>();
        private final AtomicReference<Runnable> dataListener = new AtomicReference<>();

        public void deliver(byte[] bytes) {
            synchronized (buffer) {
                buffer.writeBytes(bytes);
            }
        }

        public int writeCount() {
            return writeCount.get();
        }

        public List<byte[]> writtenFrames() {
            return writtenFrames;
        }

        /** Forgets the handshake traffic so a test only sees what its own request produced. */
        public void resetCounters() {
            writeCount.set(0);
            writtenFrames.clear();
        }

        public boolean hasDataListener() {
            return dataListener.get() != null;
        }

        public void runDataListener() {
            Runnable listener = dataListener.get();
            if (listener != null) {
                listener.run();
            }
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
        public int getNumBytesAvailable() {
            synchronized (buffer) {
                return buffer.size() - readPosition;
            }
        }

        @Override
        public byte[] peekReadableBytes(int numBytes) throws TransportException {
            synchronized (buffer) {
                if (numBytes > getNumBytesAvailable()) {
                    throw new TransportException("peek beyond available: " + numBytes);
                }
                byte[] all = buffer.toByteArray();
                byte[] result = new byte[numBytes];
                System.arraycopy(all, readPosition, result, 0, numBytes);
                return result;
            }
        }

        @Override
        public byte[] read(int numBytes) throws TransportException {
            synchronized (buffer) {
                byte[] result = peekReadableBytes(numBytes);
                readPosition += numBytes;
                return result;
            }
        }

        @Override
        public void write(byte[] bytes) {
            writtenFrames.add(bytes.clone());
            writeCount.incrementAndGet();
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
