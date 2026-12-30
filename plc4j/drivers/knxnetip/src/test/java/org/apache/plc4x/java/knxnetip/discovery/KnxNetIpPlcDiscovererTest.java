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
package org.apache.plc4x.java.knxnetip.discovery;

import org.apache.plc4x.java.api.messages.PlcDiscoveryItem;
import org.apache.plc4x.java.knxnetip.KnxNetIpMessageCodec;
import org.apache.plc4x.java.knxnetip.readwrite.DIBDeviceInfo;
import org.apache.plc4x.java.knxnetip.readwrite.DIBSuppSvcFamilies;
import org.apache.plc4x.java.knxnetip.readwrite.DeviceStatus;
import org.apache.plc4x.java.knxnetip.readwrite.HPAIControlEndpoint;
import org.apache.plc4x.java.knxnetip.readwrite.HPAIDiscoveryEndpoint;
import org.apache.plc4x.java.knxnetip.readwrite.HostProtocolCode;
import org.apache.plc4x.java.knxnetip.readwrite.IPAddress;
import org.apache.plc4x.java.knxnetip.readwrite.KnxAddress;
import org.apache.plc4x.java.knxnetip.readwrite.KnxMedium;
import org.apache.plc4x.java.knxnetip.readwrite.KnxNetIpMessage;
import org.apache.plc4x.java.knxnetip.readwrite.KnxNetIpTunneling;
import org.apache.plc4x.java.knxnetip.readwrite.MACAddress;
import org.apache.plc4x.java.knxnetip.readwrite.ProjectInstallationIdentifier;
import org.apache.plc4x.java.knxnetip.readwrite.SearchRequest;
import org.apache.plc4x.java.knxnetip.readwrite.SearchResponse;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.junit.jupiter.api.Test;

import java.net.DatagramPacket;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

import static org.assertj.core.api.Assertions.assertThat;

class KnxNetIpPlcDiscovererTest {

    private static final byte[] SENDER = {(byte) 192, (byte) 168, 1, 20};

    private final KnxNetIpPlcDiscoverer discoverer = new KnxNetIpPlcDiscoverer();
    private final Map<String, PlcDiscoveryItem> values = new ConcurrentHashMap<>();
    private final List<PlcDiscoveryItem> handled = new ArrayList<>();

    @Test
    void connectsToTheSenderWhenTheResponseNamesAnotherHost() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(new byte[]{10, 0, 0, 99}, 3671), 3671), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:3671");
        assertThat(handled).hasSize(1);
        assertThat(handled.get(0).getName()).isEqualTo("Test Gateway");
    }

    @Test
    void usesTheSenderEndpointWhenTheResponseNamesNoControlEndpoint() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(new byte[4], 0), 40000), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:40000");
    }

    @Test
    void usesTheSenderEndpointWhenTheResponseNamesOnlyAPort() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(new byte[4], 3672), 40000), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:40000");
    }

    @Test
    void usesTheSenderPortWhenTheResponseNamesAnAddressBehindNat() throws Exception {
        // A gateway at 10.0.0.99:3671 behind a NAT that maps it to 192.168.1.20:50000.
        discoverer.handleDatagram(datagram(searchResponse(new byte[]{10, 0, 0, 99}, 3671), 50000), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:50000");
    }

    @Test
    void usesTheAnnouncedPortWhenTheResponseNamesTheSender() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(SENDER, 3672), 3671), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:3672");
    }

    @Test
    void usesTheAnnouncedEndpointWhenItIsTheSender() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(SENDER, 3671), 3671), values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:3671");
    }

    @Test
    void handsEachGatewayToTheHandlerOnce() throws Exception {
        discoverer.handleDatagram(datagram(searchResponse(SENDER, 3671), 3671), values, handled::add);
        discoverer.handleDatagram(datagram(searchResponse(SENDER, 3671), 3671), values, handled::add);

        assertThat(values).hasSize(1);
        assertThat(handled).hasSize(1);
    }

    @Test
    void ignoresOtherMessages() throws Exception {
        SearchRequest request = new SearchRequest(
            new HPAIDiscoveryEndpoint(HostProtocolCode.IPV4_UDP, new IPAddress(SENDER), 3671));

        discoverer.handleDatagram(datagram(request, 3671), values, handled::add);

        assertThat(values).isEmpty();
        assertThat(handled).isEmpty();
    }

    @Test
    void ignoresUnparseableDatagrams() throws Exception {
        byte[] garbage = {0x06, 0x10, 0x02, 0x02, 0x00, 0x7f, 0x01};
        DatagramPacket packet = new DatagramPacket(garbage, garbage.length, InetAddress.getByAddress(SENDER), 3671);

        discoverer.handleDatagram(packet, values, handled::add);

        assertThat(values).isEmpty();
        assertThat(handled).isEmpty();
    }

    @Test
    void parsesOnlyTheReceivedBytesOfAReusedBuffer() throws Exception {
        // The receive loop reuses one buffer: a short datagram after a full response leaves the
        // rest of that response behind it, which must not complete the short one.
        byte[] buffer = new byte[512];
        byte[] response = serialize(searchResponse(SENDER, 3671));
        System.arraycopy(response, 0, buffer, 0, response.length);
        DatagramPacket packet = new DatagramPacket(buffer, buffer.length);
        packet.setLength(response.length);
        packet.setAddress(InetAddress.getByAddress(SENDER));
        packet.setPort(3671);
        discoverer.handleDatagram(packet, values, handled::add);

        byte[] otherSender = {(byte) 192, (byte) 168, 1, 21};
        packet = new DatagramPacket(buffer, buffer.length);
        packet.setLength(20);
        packet.setAddress(InetAddress.getByAddress(otherSender));
        packet.setPort(3671);
        discoverer.handleDatagram(packet, values, handled::add);

        assertThat(values.keySet()).containsExactly("knxnet-ip:udp://192.168.1.20:3671");
    }

    private static SearchResponse searchResponse(byte[] announcedAddress, int announcedPort) {
        byte[] friendlyName = new byte[30];
        byte[] name = "Test Gateway".getBytes(StandardCharsets.US_ASCII);
        System.arraycopy(name, 0, friendlyName, 0, name.length);
        return new SearchResponse(
            new HPAIControlEndpoint(HostProtocolCode.IPV4_UDP, new IPAddress(announcedAddress), announcedPort),
            new DIBDeviceInfo((short) 0x01, KnxMedium.MEDIUM_TP1, new DeviceStatus(false),
                new KnxAddress((byte) 1, (byte) 1, (short) 0), new ProjectInstallationIdentifier((short) 0, (short) 1),
                new byte[6], new IPAddress(new byte[]{(byte) 224, 0, 23, 12}), new MACAddress(new byte[6]),
                friendlyName),
            new DIBSuppSvcFamilies((short) 0x02, List.of(new KnxNetIpTunneling((short) 1))));
    }

    private static DatagramPacket datagram(KnxNetIpMessage message, int senderPort) throws Exception {
        byte[] data = serialize(message);
        return new DatagramPacket(data, data.length, InetAddress.getByAddress(SENDER), senderPort);
    }

    private static byte[] serialize(KnxNetIpMessage message) throws Exception {
        WriteBufferByteBased writeBuffer = new WriteBufferByteBased(
            new byte[message.getLengthInBytes()], KnxNetIpMessageCodec.BUFFER_OPTIONS);
        message.serialize(writeBuffer);
        return writeBuffer.getBytes();
    }
}
