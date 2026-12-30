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

package knxnetip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/udp"
)

// fakeGatewayAddress, fakeTunnelAddress: the individual addresses of the fake interface and of
// the one tunnel it offers.
var (
	fakeGatewayAddress = driverModel.NewKnxAddress(1, 1, 0)
	fakeTunnelAddress  = driverModel.NewKnxAddress(1, 1, 250)
)

// fakeKnxDevice is a System B device on the line behind the fake gateway. It implements the
// connection oriented transport layer (T_Connect, T_Data_Connected with sequence numbers and
// T_ACK, T_Disconnect) and answers DeviceDescriptor_Read, PropertyValue_Read and Memory_Read.
type fakeKnxDevice struct {
	address    driverModel.KnxAddress
	properties map[[2]uint8][]byte // (object index, property id) -> value of element 1
	memory     map[uint16][]byte   // start address -> content

	connected bool
	seqRecv   uint8
	seqSend   uint8
	pending   bool
}

type recordedHPAI struct {
	protocol driverModel.HostProtocolCode
	ip       [4]byte
	port     uint16
}

func recordHPAI(protocol driverModel.HostProtocolCode, ip driverModel.IPAddress, port uint16) recordedHPAI {
	var addr [4]byte
	if ip != nil && len(ip.GetAddr()) >= 4 {
		copy(addr[:], ip.GetAddr()[:4])
	}
	return recordedHPAI{protocol: protocol, ip: addr, port: port}
}

func (h recordedHPAI) isZero() bool {
	return h.ip == [4]byte{} && h.port == 0
}

// fakeKnxGateway is a KNXnet/IP tunnelling interface on loopback with a TP1 line behind it. It
// is strict where a real interface or device is: every frame the client should not have sent is
// recorded as a violation, and a TUNNELING_REQUEST the client does not acknowledge within a
// second is one too.
type fakeKnxGateway struct {
	t          *testing.T
	conn       *net.UDPConn
	serviceIds []driverModel.ServiceId

	mu          sync.Mutex
	client      *net.UDPAddr
	channel     uint8
	recvSeq     uint8
	devices     map[uint16]*fakeKnxDevice
	groupValues map[uint16][]byte // group address -> GroupValue_Response payload (first byte, data)
	violations  []string
	heartbeats  int
	// routeByHPAI makes the gateway route replies per KNX Standard 3/8/2 §5.2.3:
	// to the UDP source endpoint when the client's HPAI is 0.0.0.0:0, and to the HPAI's
	// advertised IP:port otherwise.
	routeByHPAI bool
	// natResponseHPAI makes the gateway place 0.0.0.0:0 in its SearchResponse and
	// ConnectionResponse HPAI endpoints (as gateways in NAT mode may do).
	natResponseHPAI bool
	// silentHeartbeats makes the gateway leave CONNECTIONSTATE_REQUESTs unanswered.
	silentHeartbeats bool
	// heartbeatStatus is the Status returned in CONNECTIONSTATE_RESPONSE (defaults to Status_NO_ERROR).
	heartbeatStatus driverModel.Status
	// holdConnectResponse, when set, holds the CONNECT_RESPONSE back until it is closed.
	holdConnectResponse  chan struct{}
	connectRequests      int
	disconnects          []uint8                          // the channel of every DISCONNECT_REQUEST
	disconnectResponses  []driverModel.DisconnectResponse // every DISCONNECT_RESPONSE from the client
	requests             []driverModel.LDataExtended      // every L_Data.req of the client
	searchHPAIs          []recordedHPAI
	connectControlHPAIs  []recordedHPAI
	connectDataHPAIs     []recordedHPAI
	connectionStateHPAIs []recordedHPAI
	disconnectHPAIs      []recordedHPAI

	// replaceConnectResponseDataBlock makes the CONNECT_RESPONSE carry connectResponseDataBlock
	// (nil: none at all) instead of the tunnel connection data block.
	replaceConnectResponseDataBlock bool
	connectResponseDataBlock        driverModel.ConnectionResponseDataBlock

	outbox chan driverModel.CEMI
	acks   chan uint8
	done   chan struct{}
	wg     sync.WaitGroup
}

func newFakeKnxGateway(t *testing.T, devices ...*fakeKnxDevice) *fakeKnxGateway {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	g := &fakeKnxGateway{
		t:           t,
		conn:        conn,
		serviceIds:  []driverModel.ServiceId{driverModel.NewKnxNetIpCore(1), driverModel.NewKnxNetIpTunneling(1)},
		channel:     7,
		devices:     map[uint16]*fakeKnxDevice{},
		groupValues: map[uint16][]byte{},
		outbox:      make(chan driverModel.CEMI, 100),
		acks:        make(chan uint8, 100),
		done:        make(chan struct{}),
	}
	for _, d := range devices {
		raw := KnxAddressToByteArray(d.address)
		g.devices[uint16(raw[0])<<8|uint16(raw[1])] = d
	}
	g.wg.Go(g.receive)
	g.wg.Go(g.sendLoop)
	t.Cleanup(func() {
		close(g.done)
		_ = g.conn.Close()
		g.wg.Wait()
	})
	return g
}

// newFakeSystemBDevice returns a device with the max APDU length property and the given memory.
func newFakeSystemBDevice(address driverModel.KnxAddress, memory map[uint16][]byte) *fakeKnxDevice {
	return &fakeKnxDevice{
		address: address,
		properties: map[[2]uint8][]byte{
			{0, 56}: {0, 15},               // PID_MAX_APDULENGTH
			{3, 13}: {0, 131, 10, 1, 0x12}, // PID_PROGRAM_VERSION
		},
		memory: memory,
	}
}

func (g *fakeKnxGateway) url() url.URL {
	return url.URL{Scheme: "udp", Host: g.conn.LocalAddr().String()}
}

func (g *fakeKnxGateway) violation(format string, args ...any) {
	g.violations = append(g.violations, fmt.Sprintf(format, args...))
}

// Violations returns what the client did wrong so far.
func (g *fakeKnxGateway) Violations() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.violations...)
}

// Heartbeats returns the number of CONNECTIONSTATE_REQUESTs the client sent.
func (g *fakeKnxGateway) Heartbeats() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.heartbeats
}

// Requests returns every L_Data.req the client sent.
func (g *fakeKnxGateway) Requests() []driverModel.LDataExtended {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]driverModel.LDataExtended(nil), g.requests...)
}

// SetGroupValue sets what a GroupValue_Read of the group address is answered with.
func (g *fakeKnxGateway) SetGroupValue(groupAddress []byte, payload []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.groupValues[uint16(groupAddress[0])<<8|uint16(groupAddress[1])] = payload
}

// SendGroupValueWrite puts a GroupValue_Write of a device on the line, which the gateway passes
// on to the tunnel.
func (g *fakeKnxGateway) SendGroupValueWrite(source driverModel.KnxAddress, groupAddress []byte, dataFirstByte int8, data []byte) {
	g.outbox <- driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
		false, false, true, 6, 0, source, groupAddress,
		driverModel.NewApduDataContainer(false, 0, driverModel.NewApduDataGroupValueWrite(dataFirstByte, data))))
}

func (g *fakeKnxGateway) send(to *net.UDPAddr, message driverModel.KnxNetIpMessage) {
	data, err := message.Serialize()
	if err != nil {
		g.t.Errorf("fake gateway: serializing %T: %v", message, err)
		return
	}
	_, _ = g.conn.WriteToUDP(data, to)
}

func (g *fakeKnxGateway) receive() {
	buf := make([]byte, 1500)
	for {
		n, from, err := g.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		message, err := driverModel.KnxNetIpMessageParse[driverModel.KnxNetIpMessage](context.Background(), buf[:n])
		if err != nil {
			g.mu.Lock()
			g.violation("malformed frame from %s: %v", from, err)
			g.mu.Unlock()
			continue
		}
		g.handle(message, from)
	}
}

func (g *fakeKnxGateway) replyTarget(hpai recordedHPAI, from *net.UDPAddr) *net.UDPAddr {
	if !g.routeByHPAI || hpai.isZero() {
		return from
	}
	return &net.UDPAddr{IP: net.IP(hpai.ip[:]), Port: int(hpai.port)}
}

func (g *fakeKnxGateway) responseEndpoint() (driverModel.IPAddress, uint16) {
	if g.natResponseHPAI {
		return driverModel.NewIPAddress([]byte{0, 0, 0, 0}), 0
	}
	return driverModel.NewIPAddress([]byte{127, 0, 0, 1}), uint16(g.conn.LocalAddr().(*net.UDPAddr).Port)
}

func (g *fakeKnxGateway) handle(message driverModel.KnxNetIpMessage, from *net.UDPAddr) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch m := message.(type) {
	case driverModel.SearchRequest:
		ep := m.GetHpaiIDiscoveryEndpoint()
		hpai := recordHPAI(ep.GetHostProtocolCode(), ep.GetIpAddress(), ep.GetIpPort())
		g.searchHPAIs = append(g.searchHPAIs, hpai)
		respIP, respPort := g.responseEndpoint()
		g.send(g.replyTarget(hpai, from), driverModel.NewSearchResponse(
			driverModel.NewHPAIControlEndpoint(driverModel.HostProtocolCode_IPV4_UDP, respIP, respPort),
			driverModel.NewDIBDeviceInfo(54, driverModel.KnxMedium_MEDIUM_TP1, driverModel.NewDeviceStatus(false),
				fakeGatewayAddress, driverModel.NewProjectInstallationIdentifier(0, 0), []byte{0, 0xfa, 0, 0, 0x11, 0},
				driverModel.NewIPAddress([]byte{224, 0, 23, 12}), driverModel.NewMACAddress([]byte{2, 0, 0, 0, 0x11, 0}),
				append([]byte("Fake Gateway"), make([]byte, 18)...)),
			driverModel.NewDIBSuppSvcFamilies(2, g.serviceIds),
		))
	case driverModel.ConnectionRequest:
		ctrlEP := m.GetHpaiDiscoveryEndpoint()
		dataEP := m.GetHpaiDataEndpoint()
		ctrlHPAI := recordHPAI(ctrlEP.GetHostProtocolCode(), ctrlEP.GetIpAddress(), ctrlEP.GetIpPort())
		dataHPAI := recordHPAI(dataEP.GetHostProtocolCode(), dataEP.GetIpAddress(), dataEP.GetIpPort())
		g.connectControlHPAIs = append(g.connectControlHPAIs, ctrlHPAI)
		g.connectDataHPAIs = append(g.connectDataHPAIs, dataHPAI)
		g.client, g.recvSeq = g.replyTarget(dataHPAI, from), 0
		g.connectRequests++
		respIP, respPort := g.responseEndpoint()
		var dataBlock driverModel.ConnectionResponseDataBlock = driverModel.NewConnectionResponseDataBlockTunnelConnection(fakeTunnelAddress)
		if g.replaceConnectResponseDataBlock {
			dataBlock = g.connectResponseDataBlock
		}
		response := driverModel.NewConnectionResponse(g.channel, driverModel.Status_NO_ERROR,
			driverModel.NewHPAIDataEndpoint(driverModel.HostProtocolCode_IPV4_UDP, respIP, respPort),
			dataBlock)
		target := g.replyTarget(ctrlHPAI, from)
		if hold := g.holdConnectResponse; hold != nil {
			g.wg.Go(func() {
				select {
				case <-hold:
					g.send(target, response)
				case <-g.done:
				}
			})
			return
		}
		g.send(target, response)
	case driverModel.ConnectionStateRequest:
		ep := m.GetHpaiControlEndpoint()
		hpai := recordHPAI(ep.GetHostProtocolCode(), ep.GetIpAddress(), ep.GetIpPort())
		g.connectionStateHPAIs = append(g.connectionStateHPAIs, hpai)
		g.heartbeats++
		if g.silentHeartbeats {
			return
		}
		g.send(g.replyTarget(hpai, from), driverModel.NewConnectionStateResponse(m.GetCommunicationChannelId(), g.heartbeatStatus))
	case driverModel.DisconnectRequest:
		ep := m.GetHpaiControlEndpoint()
		hpai := recordHPAI(ep.GetHostProtocolCode(), ep.GetIpAddress(), ep.GetIpPort())
		g.disconnectHPAIs = append(g.disconnectHPAIs, hpai)
		g.disconnects = append(g.disconnects, m.GetCommunicationChannelId())
		g.send(g.replyTarget(hpai, from), driverModel.NewDisconnectResponse(m.GetCommunicationChannelId(), driverModel.Status_NO_ERROR))
	case driverModel.DisconnectResponse:
		g.disconnectResponses = append(g.disconnectResponses, m)
	case driverModel.TunnelingResponse:
		select {
		case g.acks <- m.GetTunnelingResponseDataBlock().GetSequenceCounter():
		default:
		}
	case driverModel.TunnelingRequest:
		block := m.GetTunnelingRequestDataBlock()
		if block.GetCommunicationChannelId() != g.channel {
			g.violation("TUNNELING_REQUEST for unknown channel %d", block.GetCommunicationChannelId())
			return
		}
		switch block.GetSequenceCounter() {
		case g.recvSeq:
		case g.recvSeq - 1: // a repetition: acknowledge again, don't execute again
			g.send(from, driverModel.NewTunnelingResponse(driverModel.NewTunnelingResponseDataBlock(g.channel, block.GetSequenceCounter(), driverModel.Status_NO_ERROR)))
			return
		default:
			g.violation("TUNNELING_REQUEST sequence %d, expected %d", block.GetSequenceCounter(), g.recvSeq)
			return
		}
		g.recvSeq++
		g.send(from, driverModel.NewTunnelingResponse(driverModel.NewTunnelingResponseDataBlock(g.channel, block.GetSequenceCounter(), driverModel.Status_NO_ERROR)))
		g.handleCEMI(m.GetCemi())
	default:
		g.violation("unexpected %T", message)
	}
}

// handleCEMI puts an L_Data.req on the line: the client gets the L_Data.con, the devices the frame.
func (g *fakeKnxGateway) handleCEMI(cemi driverModel.CEMI) {
	req, ok := cemi.(driverModel.LDataReq)
	if !ok {
		g.violation("unexpected cEMI %T", cemi)
		return
	}
	frame, ok := req.GetDataFrame().(driverModel.LDataExtended)
	if !ok {
		g.violation("unexpected data frame %T", req.GetDataFrame())
		return
	}
	g.requests = append(g.requests, frame)
	confirm := func(ok bool) {
		g.outbox <- driverModel.NewLDataCon(0, nil, driverModel.NewLDataExtended(frame.GetFrameType(), frame.GetNotRepeated(),
			frame.GetPriority(), frame.GetAcknowledgeRequested(), !ok, frame.GetGroupAddress(), frame.GetHopCount(),
			frame.GetExtendedFrameFormat(), fakeTunnelAddress, frame.GetDestinationAddress(), frame.GetApdu()))
	}
	destination := uint16(frame.GetDestinationAddress()[0])<<8 | uint16(frame.GetDestinationAddress()[1])
	if frame.GetGroupAddress() {
		confirm(true)
		container, ok := frame.GetApdu().(driverModel.ApduDataContainer)
		if !ok {
			return
		}
		if _, ok := container.GetDataApdu().(driverModel.ApduDataGroupValueRead); ok {
			if payload, ok := g.groupValues[destination]; ok {
				g.outbox <- driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
					false, false, true, 6, 0, driverModel.NewKnxAddress(1, 1, 5), frame.GetDestinationAddress(),
					driverModel.NewApduDataContainer(false, 0, driverModel.NewApduDataGroupValueResponse(int8(payload[0]), payload[1:]))))
			}
		}
		return
	}
	device, ok := g.devices[destination]
	if !ok {
		confirm(false) // nobody acknowledges the frame on the line
		return
	}
	confirm(true)
	g.handleDeviceFrame(device, frame)
}

func (g *fakeKnxGateway) deviceSends(device *fakeKnxDevice, apdu driverModel.Apdu) {
	g.outbox <- driverModel.NewLDataInd(0, nil, driverModel.NewLDataExtended(true, true, driverModel.CEMIPriority_LOW,
		false, false, false, 6, 0, device.address, KnxAddressToByteArray(fakeTunnelAddress), apdu))
}

func (g *fakeKnxGateway) handleDeviceFrame(device *fakeKnxDevice, frame driverModel.LDataExtended) {
	switch apdu := frame.GetApdu().(type) {
	case driverModel.ApduControlContainer:
		switch apdu.GetControlApdu().(type) {
		case driverModel.ApduControlConnect:
			device.connected, device.seqRecv, device.seqSend, device.pending = true, 0, 0, false
		case driverModel.ApduControlDisconnect:
			device.connected = false
		case driverModel.ApduControlAck:
			if !device.connected || !device.pending || apdu.GetCounter() != device.seqSend {
				g.violation("T_ACK %d to %s, which waits for no acknowledgement of it", apdu.GetCounter(), KnxAddressToString(device.address))
				return
			}
			device.pending = false
			device.seqSend = (device.seqSend + 1) & 0x0F
		default:
			g.violation("unexpected control apdu %T", apdu.GetControlApdu())
		}
	case driverModel.ApduDataContainer:
		if !apdu.GetNumbered() || !device.connected {
			g.violation("%T to %s without a connection", apdu.GetDataApdu(), KnxAddressToString(device.address))
			return
		}
		if apdu.GetCounter() != device.seqRecv {
			g.violation("T_Data_Connected sequence %d to %s, expected %d", apdu.GetCounter(), KnxAddressToString(device.address), device.seqRecv)
			return
		}
		if device.pending {
			g.violation("request to %s before it acknowledged the response %d", KnxAddressToString(device.address), device.seqSend)
			return
		}
		g.deviceSends(device, driverModel.NewApduControlContainer(true, apdu.GetCounter(), driverModel.NewApduControlAck()))
		device.seqRecv = (device.seqRecv + 1) & 0x0F
		response := g.execute(device, apdu.GetDataApdu())
		if response == nil {
			return
		}
		device.pending = true
		g.deviceSends(device, driverModel.NewApduDataContainer(true, device.seqSend, response))
	}
}

func (g *fakeKnxGateway) execute(device *fakeKnxDevice, request driverModel.ApduData) driverModel.ApduData {
	switch request := request.(type) {
	case driverModel.ApduDataDeviceDescriptorRead:
		return driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0})
	case driverModel.ApduDataMemoryRead:
		for start, content := range device.memory {
			if request.GetAddress() >= start && int(request.GetAddress()-start)+int(request.GetNumBytes()) <= len(content) {
				offset := int(request.GetAddress() - start)
				return driverModel.NewApduDataMemoryResponse(request.GetAddress(), content[offset:offset+int(request.GetNumBytes())])
			}
		}
		return driverModel.NewApduDataMemoryResponse(request.GetAddress(), nil)
	case driverModel.ApduDataOther:
		read, ok := request.GetExtendedApdu().(driverModel.ApduDataExtPropertyValueRead)
		if !ok {
			g.violation("unexpected extended apdu %T", request.GetExtendedApdu())
			return nil
		}
		value, ok := device.properties[[2]uint8{read.GetObjectIndex(), read.GetPropertyId()}]
		if !ok || read.GetIndex() != 1 || read.GetCount() != 1 {
			return driverModel.NewApduDataOther(driverModel.NewApduDataExtPropertyValueResponse(read.GetObjectIndex(), read.GetPropertyId(), 0, read.GetIndex(), nil))
		}
		return driverModel.NewApduDataOther(driverModel.NewApduDataExtPropertyValueResponse(read.GetObjectIndex(), read.GetPropertyId(), 1, 1, value))
	default:
		g.violation("unexpected apdu %T", request)
		return nil
	}
}

// sendLoop passes the frames of the line to the tunnel one at a time, each acknowledged before
// the next, as the tunnelling protocol demands.
func (g *fakeKnxGateway) sendLoop() {
	var seq uint8
	for {
		var cemi driverModel.CEMI
		select {
		case <-g.done:
			return
		case cemi = <-g.outbox:
		}
		g.mu.Lock()
		client := g.client
		g.mu.Unlock()
		if client == nil {
			continue
		}
		g.send(client, driverModel.NewTunnelingRequest(driverModel.NewTunnelingRequestDataBlock(g.channel, seq), cemi))
		timeout := time.NewTimer(time.Second)
	wait:
		for {
			select {
			case <-g.done:
				timeout.Stop()
				return
			case ack := <-g.acks:
				if ack == seq {
					break wait
				}
			case <-timeout.C:
				g.mu.Lock()
				g.violation("TUNNELING_REQUEST %d (%T) was never acknowledged", seq, cemi)
				g.mu.Unlock()
				break wait
			}
		}
		timeout.Stop()
		seq++
	}
}

// ConnectRequests returns the number of CONNECT_REQUESTs the client sent.
func (g *fakeKnxGateway) ConnectRequests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.connectRequests
}

// Disconnects returns the channel of every DISCONNECT_REQUEST the client sent.
func (g *fakeKnxGateway) Disconnects() []uint8 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]uint8(nil), g.disconnects...)
}

// DisconnectResponses returns every DISCONNECT_RESPONSE the client sent.
func (g *fakeKnxGateway) DisconnectResponses() []driverModel.DisconnectResponse {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]driverModel.DisconnectResponse(nil), g.disconnectResponses...)
}

// SetHeartbeatStatus sets the Status returned in subsequent CONNECTIONSTATE_RESPONSE frames.
func (g *fakeKnxGateway) SetHeartbeatStatus(status driverModel.Status) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.heartbeatStatus = status
}

// SetRouteByHPAI configures whether the gateway routes replies per KNX Standard 3/8/2 §5.2.3
// (UDP source endpoint when HPAI is 0.0.0.0:0, otherwise the HPAI IP:port).
func (g *fakeKnxGateway) SetRouteByHPAI(enabled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.routeByHPAI = enabled
}

// SetNatResponseHPAI configures whether SearchResponse and ConnectionResponse embed 0.0.0.0:0
// in their HPAI endpoints.
func (g *fakeKnxGateway) SetNatResponseHPAI(enabled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.natResponseHPAI = enabled
}

// SetConnectResponseDataBlock makes the CONNECT_RESPONSE carry dataBlock (nil: none at all)
// instead of the tunnel connection data block.
func (g *fakeKnxGateway) SetConnectResponseDataBlock(dataBlock driverModel.ConnectionResponseDataBlock) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.replaceConnectResponseDataBlock = true
	g.connectResponseDataBlock = dataBlock
}

// SendCEMI puts any cEMI frame on the line, which the gateway passes on to the tunnel.
func (g *fakeKnxGateway) SendCEMI(cemi driverModel.CEMI) {
	g.outbox <- cemi
}

// SendDisconnectRequest sends a gateway-initiated DISCONNECT_REQUEST for channelId to the client.
func (g *fakeKnxGateway) SendDisconnectRequest(channelId uint8) {
	g.mu.Lock()
	client := g.client
	g.mu.Unlock()
	if client == nil {
		return
	}
	port := uint16(g.conn.LocalAddr().(*net.UDPAddr).Port)
	g.send(client, driverModel.NewDisconnectRequest(
		channelId,
		driverModel.NewHPAIControlEndpoint(
			driverModel.HostProtocolCode_IPV4_UDP,
			driverModel.NewIPAddress([]byte{127, 0, 0, 1}),
			port,
		),
	))
}

// connectToFakeGateway opens a plc4go connection to the gateway over the real udp transport and
// closes it when the test ends.
func connectToFakeGateway(t *testing.T, ctx context.Context, g *fakeKnxGateway) *Connection {
	t.Helper()
	connection := newFakeGatewayConnection(t, g)
	require.NoError(t, connection.Connect(ctx))
	t.Cleanup(func() {
		if err := connection.Close(); err != nil && !errors.Is(err, context.Canceled) {
			t.Logf("closing the connection: %v", err)
		}
		_ = connection.messageCodec.Disconnect()
	})
	return connection
}

// RecordedHPAIs returns snapshots of all client HPAIs received by the gateway.
func (g *fakeKnxGateway) RecordedHPAIs() (search, connectControl, connectData, connectionState, disconnect []recordedHPAI) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]recordedHPAI(nil), g.searchHPAIs...),
		append([]recordedHPAI(nil), g.connectControlHPAIs...),
		append([]recordedHPAI(nil), g.connectDataHPAIs...),
		append([]recordedHPAI(nil), g.connectionStateHPAIs...),
		append([]recordedHPAI(nil), g.disconnectHPAIs...)
}

// newFakeGatewayConnection creates a plc4go connection to the gateway over the real udp
// transport, without connecting it.
func newFakeGatewayConnection(t *testing.T, g *fakeKnxGateway) *Connection {
	t.Helper()
	return newFakeGatewayConnectionToURL(t, g.url(), map[string][]string{})
}

func newFakeGatewayConnectionToURL(t *testing.T, remoteURL url.URL, connOptions map[string][]string) *Connection {
	t.Helper()
	// The frames the codec logs at trace level slow it down so much, under the race detector,
	// that the gateway would miss its ACKs. Deliberately not EnrichOptionsWithOptionsForTesting:
	// its worker pool stops after the test and shows up in the goroutine counts of the
	// discoverer tests.
	_options := []options.WithOption{options.WithCustomLogger(testutils.ProduceTestingLogger(t).Level(zerolog.DebugLevel))}
	transportInstance, err := udp.NewTransport(_options...).CreateTransportInstance(remoteURL, connOptions, _options...)
	require.NoError(t, err)
	return NewConnection(transportInstance, connOptions, NewTagHandler(), _options...)
}
