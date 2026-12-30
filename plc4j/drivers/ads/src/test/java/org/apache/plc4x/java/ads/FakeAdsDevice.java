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

import org.apache.plc4x.java.ads.readwrite.*;
import org.apache.plc4x.java.ads.resolution.AdsTableFixtures;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;

import java.io.ByteArrayOutputStream;
import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;

/**
 * A TwinCAT 3 device (with {@link #majorVersion} 2 a TwinCAT 2 one) behind the test transport: it
 * answers the requests of the connect handshake, table uploads, notification subscriptions, reads
 * and writes (single and sum ones), and sends notifications when told to. Its symbol and data type
 * tables, versions and hooks can be changed while it runs.
 */
final class FakeAdsDevice implements AutoCloseable {

    /** Where the symbol that holds the online change counter lies. */
    static final long APP_INFO_GROUP = 0x4040;
    static final long APP_INFO_OFFSET = 100;

    private final TestTransportInstance transport;
    private final Thread thread;
    private volatile boolean running = true;

    volatile List<AdsDataTypeTableEntry> dataTypes = new ArrayList<>();
    volatile List<AdsSymbolTableEntry> symbols = new ArrayList<>();
    volatile long onlineVersion = 1;
    /**
     * The major version the device info reports: 3 for TwinCAT 3. A device set to 2 behaves as
     * TwinCAT 2 does and has no online change counter to be read by name.
     */
    volatile short majorVersion = 3;
    volatile int symbolVersion = 1;
    /** Whether reading the table sizes fails, which fails loading the tables. */
    volatile boolean failTableUploads;
    /** Runs before the data type table is sent, on the device's thread. */
    volatile Runnable beforeDataTypeUpload = () -> { };
    /**
     * Tables as a device uploaded them, answered byte for byte in place of {@link #symbols} and
     * {@link #dataTypes}: the 0xF00F, 0xF00E and 0xF00B answers. Null serves the lists.
     */
    volatile byte[] recordedTableSizes;
    volatile byte[] recordedDataTypeTable;
    volatile byte[] recordedSymbolTable;
    /**
     * The memory of index group {@link #MEMORY_GROUP}: reads (single and sum reads) answer from
     * it and writes change it. Other groups, and what lies past its end, read as zeros.
     */
    final byte[] memory = new byte[0x1000];
    static final long MEMORY_GROUP = 0x4040;
    /** Every request the device received, in order. */
    final List<AmsPacket> requests = new CopyOnWriteArrayList<>();

    final AtomicInteger dataTypeUploads = new AtomicInteger();
    final AtomicInteger notificationsAdded = new AtomicInteger();
    final AtomicInteger writes = new AtomicInteger();
    /**
     * The notification handles handed out, and what each watches: "online", "symbol" or "other",
     * and where.
     */
    private final Map<Long, Watch> handles = new ConcurrentHashMap<>();

    /** What one notification handle watches. */
    private record Watch(String kind, long group, long offset, long length) {
    }
    private final AtomicLong nextHandle = new AtomicLong(1);
    private volatile AmsPacket lastRequest;

    FakeAdsDevice(TestTransportInstance transport) {
        this.transport = transport;
        this.thread = new Thread(this::serve, "fake-ads-device");
        this.thread.setDaemon(true);
        this.thread.start();
    }

    /** The data type table the connection needs to watch the online version, plus the given types. */
    static List<AdsDataTypeTableEntry> withAppInfo(List<AdsDataTypeTableEntry> types) {
        List<AdsDataTypeTableEntry> all = new ArrayList<>(types);
        all.add(AdsTableFixtures.struct("_AppInfo", 4,
            List.of(AdsTableFixtures.field("OnlineChangeCnt", "UDINT", 0, 4))));
        return all;
    }

    /** The symbol table the connection needs to watch the online version, plus the given symbols. */
    static List<AdsSymbolTableEntry> withAppInfoSymbol(List<AdsSymbolTableEntry> symbols) {
        List<AdsSymbolTableEntry> all = new ArrayList<>(symbols);
        all.add(AdsTableFixtures.symbol("TwinCAT_SystemInfoVarList._AppInfo", "_AppInfo",
            APP_INFO_GROUP, APP_INFO_OFFSET, 4));
        return all;
    }

    private void serve() {
        while (running) {
            try {
                byte[] header = transport.waitForWrittenData(6, 100);
                int length = ByteBuffer.wrap(header, 2, 4).order(ByteOrder.LITTLE_ENDIAN).getInt();
                byte[] body = transport.waitForWrittenData(length, 5000);
                byte[] frame = new byte[6 + length];
                System.arraycopy(header, 0, frame, 0, 6);
                System.arraycopy(body, 0, frame, 6, length);
                AmsPacket request = AmsTCPPacket.staticParse(new ReadBufferByteBased(frame)).getUserdata();
                lastRequest = request;
                requests.add(request);
                answer(request);
            } catch (TransportException e) {
                // Nothing was sent: look again.
            } catch (Exception e) {
                if (running) {
                    throw new IllegalStateException(e);
                }
            }
        }
    }

    private void answer(AmsPacket request) throws Exception {
        long invokeId = request.getInvokeId();
        if (request instanceof AdsReadDeviceInfoRequest) {
            send(new AdsReadDeviceInfoResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId,
                ReturnCode.OK, majorVersion, (short) 1, 4024, new byte[16]));
        } else if (request instanceof AdsReadWriteRequest readWrite) {
            if (readWrite.getIndexGroup() == ReservedIndexGroups.ADSIGRP_SYM_VALBYNAME.getValue() && majorVersion != 2) {
                send(readWriteResponse(request, ReturnCode.OK, uint32(onlineVersion)));
            } else if (readWrite.getIndexGroup() == ReservedIndexGroups.ADSIGRP_MULTIPLE_READ.getValue()) {
                // A sum read: the return code of every item, then the data of every item.
                ByteArrayOutputStream codes = new ByteArrayOutputStream();
                ByteArrayOutputStream values = new ByteArrayOutputStream();
                for (AdsMultiRequestItem item : readWrite.getItems()) {
                    AdsMultiRequestItemRead read = (AdsMultiRequestItemRead) item;
                    codes.write(uint32(0));
                    values.write(read(read.getItemIndexGroup(), read.getItemIndexOffset(), read.getItemReadLength()));
                }
                codes.write(values.toByteArray());
                send(readWriteResponse(request, ReturnCode.OK, codes.toByteArray()));
            } else if (readWrite.getIndexGroup() == ReservedIndexGroups.ADSIGRP_MULTIPLE_WRITE.getValue()) {
                // A sum write: the items, then the data of every item; answered with the return
                // code of every item.
                writes.incrementAndGet();
                ByteArrayOutputStream codes = new ByteArrayOutputStream();
                int position = 0;
                for (AdsMultiRequestItem item : readWrite.getItems()) {
                    AdsMultiRequestItemWrite write = (AdsMultiRequestItemWrite) item;
                    int length = (int) write.getItemWriteLength();
                    write(write.getItemIndexGroup(), write.getItemIndexOffset(),
                        Arrays.copyOfRange(readWrite.getData(), position, position + length));
                    position += length;
                    codes.write(uint32(0));
                }
                send(readWriteResponse(request, ReturnCode.OK, codes.toByteArray()));
            } else {
                send(readWriteResponse(request, ReturnCode.ADSERR_DEVICE_SYMBOLNOTFOUND, new byte[0]));
            }
        } else if (request instanceof AdsReadRequest read) {
            long group = read.getIndexGroup();
            byte[] data;
            if (group == ReservedIndexGroups.ADSIGRP_SYMBOL_AND_DATA_TYPE_SIZES.getValue() && recordedTableSizes != null) {
                data = recordedTableSizes;
            } else if (group == ReservedIndexGroups.ADSIGRP_DATA_TYPE_TABLE_UPLOAD.getValue() && recordedDataTypeTable != null) {
                dataTypeUploads.incrementAndGet();
                data = recordedDataTypeTable;
            } else if (group == ReservedIndexGroups.ADSIGRP_SYM_UPLOAD.getValue() && recordedSymbolTable != null) {
                data = recordedSymbolTable;
            } else if (group == ReservedIndexGroups.ADSIGRP_SYM_VERSION.getValue()) {
                data = new byte[]{(byte) symbolVersion};
            } else if (group == ReservedIndexGroups.ADSIGRP_SYMBOL_AND_DATA_TYPE_SIZES.getValue() && failTableUploads) {
                send(new AdsReadResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                    request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId,
                    ReturnCode.ADSERR_DEVICE_ERROR, new byte[0]));
                return;
            } else if (group == ReservedIndexGroups.ADSIGRP_SYMBOL_AND_DATA_TYPE_SIZES.getValue()) {
                AdsTableSizes sizes = new AdsTableSizes((long) symbols.size(), (long) symbolTable().length,
                    (long) dataTypes.size(), (long) dataTypeTable().length, 0L, 0L);
                WriteBufferByteBased wb = new WriteBufferByteBased(new byte[sizes.getLengthInBytes()]);
                sizes.serialize(wb);
                data = wb.getBytes();
            } else if (group == ReservedIndexGroups.ADSIGRP_DATA_TYPE_TABLE_UPLOAD.getValue()) {
                dataTypeUploads.incrementAndGet();
                beforeDataTypeUpload.run();
                data = dataTypeTable();
            } else if (group == ReservedIndexGroups.ADSIGRP_SYM_UPLOAD.getValue()) {
                data = symbolTable();
            } else {
                data = read(group, read.getIndexOffset(), read.getLength());
            }
            send(new AdsReadResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId, ReturnCode.OK, data));
        } else if (request instanceof AdsAddDeviceNotificationRequest add) {
            notificationsAdded.incrementAndGet();
            long handle = nextHandle.getAndIncrement();
            String watches = add.getIndexGroup() == ReservedIndexGroups.ADSIGRP_SYM_VERSION.getValue() ? "symbol"
                : add.getIndexGroup() == APP_INFO_GROUP && add.getIndexOffset() == APP_INFO_OFFSET ? "online" : "other";
            handles.put(handle, new Watch(watches, add.getIndexGroup(), add.getIndexOffset(), add.getLength()));
            send(new AdsAddDeviceNotificationResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId, ReturnCode.OK, handle));
        } else if (request instanceof AdsDeleteDeviceNotificationRequest) {
            send(new AdsDeleteDeviceNotificationResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId, ReturnCode.OK));
        } else if (request instanceof AdsWriteRequest write) {
            writes.incrementAndGet();
            write(write.getIndexGroup(), write.getIndexOffset(), write.getData());
            send(new AdsWriteResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
                request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, invokeId, ReturnCode.OK));
        }
    }

    /** The bytes a read of the given location answers with. */
    private byte[] read(long group, long offset, long length) {
        byte[] data = new byte[(int) length];
        if (group == MEMORY_GROUP && offset + length <= memory.length) {
            System.arraycopy(memory, (int) offset, data, 0, (int) length);
        }
        return data;
    }

    /** Writes data to the given location; outside {@link #memory} it is dropped. */
    private void write(long group, long offset, byte[] data) {
        if (group == MEMORY_GROUP && offset + data.length <= memory.length) {
            System.arraycopy(data, 0, memory, (int) offset, data.length);
        }
    }

    private static AdsReadWriteResponse readWriteResponse(AmsPacket request, ReturnCode result, byte[] data) {
        return new AdsReadWriteResponse(request.getSourceAmsNetId(), request.getSourceAmsPort(),
            request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, request.getInvokeId(), result, data);
    }

    /**
     * Sends a notification of the current version to every subscription that watches it, as a
     * device does when the version changes.
     */
    void notifyVersions() throws Exception {
        for (Map.Entry<Long, Watch> handle : handles.entrySet()) {
            byte[] data = switch (handle.getValue().kind()) {
                case "online" -> uint32(onlineVersion);
                case "symbol" -> new byte[]{(byte) symbolVersion};
                default -> null;
            };
            if (data != null) {
                sendNotification(handle.getKey(), data);
            }
        }
    }

    /**
     * Sends a notification to every subscription of a value, with what the watched location
     * holds now, as a device does when the value changes.
     */
    void notifyValues() throws Exception {
        for (Map.Entry<Long, Watch> handle : handles.entrySet()) {
            Watch watch = handle.getValue();
            if (watch.kind().equals("other")) {
                sendNotification(handle.getKey(), read(watch.group(), watch.offset(), watch.length()));
            }
        }
    }

    private void sendNotification(long handle, byte[] data) throws Exception {
        AmsPacket request = lastRequest;
        AdsNotificationSample sample = new AdsNotificationSample(handle, (long) data.length, data);
        AdsStampHeader stamp = new AdsStampHeader(BigInteger.valueOf(133_000_000_000_000_000L), 1L, List.of(sample));
        long length = stamp.getLengthInBytes() + 4L;
        send(new AdsDeviceNotificationRequest(request.getSourceAmsNetId(), request.getSourceAmsPort(),
            request.getTargetAmsNetId(), request.getTargetAmsPort(), ReturnCode.OK, 0L, length, 1L, List.of(stamp)));
    }

    private byte[] dataTypeTable() throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (AdsDataTypeTableEntry entry : dataTypes) {
            AdsDataTypeTableEntry wire = AdsTableFixtures.onTheWire(entry);
            WriteBufferByteBased wb = new WriteBufferByteBased(new byte[wire.getLengthInBytes()]);
            wire.serialize(wb);
            out.write(wb.getBytes());
        }
        return out.toByteArray();
    }

    private byte[] symbolTable() throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (AdsSymbolTableEntry entry : symbols) {
            AdsSymbolTableEntry wire = AdsTableFixtures.onTheWire(entry);
            WriteBufferByteBased wb = new WriteBufferByteBased(new byte[wire.getLengthInBytes()]);
            wire.serialize(wb);
            out.write(wb.getBytes());
        }
        return out.toByteArray();
    }

    private static byte[] uint32(long value) {
        return ByteBuffer.allocate(4).order(ByteOrder.LITTLE_ENDIAN).putInt((int) value).array();
    }

    private void send(AmsPacket packet) throws Exception {
        AmsTCPPacket tcpPacket = new AmsTCPPacket(packet);
        WriteBufferByteBased wb = new WriteBufferByteBased(new byte[tcpPacket.getLengthInBytes()]);
        tcpPacket.serialize(wb);
        transport.injectTestData(wb.getBytes());
    }

    @Override
    public void close() throws InterruptedException {
        running = false;
        thread.join(5000);
    }
}
