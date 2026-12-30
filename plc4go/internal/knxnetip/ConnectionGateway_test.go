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
	"bytes"
	"context"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// Tests of the connection against fakeKnxGateway, over the real codec and udp transport.

// Connecting used to panic on every gateway: each service family of the SEARCH_RESPONSE was
// type-asserted to an interface with GetTypeName, which no generated model type has.
func Test_Connection_Connect_listsTheServiceFamilies(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)

	assert.Equal(t, []string{"KnxNetIpCore v1", "KnxNetIpTunneling v1"}, connection.metadata.SupportedServices)
	assert.Empty(t, gateway.Violations())
}

// The connection created its codec without the options, so the codec logged to the global
// logger instead of the connection's.
func Test_Connection_codecUsesTheConnectionLogger(t *testing.T) {
	var global bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&global).Level(zerolog.TraceLevel)
	t.Cleanup(func() { log.Logger = previous })

	gateway := newFakeKnxGateway(t)
	connectToFakeGateway(t, t.Context(), gateway)

	assert.Empty(t, global.String())
}

// Individual addresses were compared with == and != on the generated model types, which are
// pointers, so a frame never matched the address it was meant for: a device that does not exist
// was only noticed when the context ran out, instead of from the gateway's negative L_Data.con.
func Test_Connection_DeviceConnect_deviceThatDoesNotExist(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case result := <-connection.DeviceConnect(ctx, driverModel.NewKnxAddress(1, 1, 9)):
		require.Error(t, result.err)
		assert.ErrorContains(t, result.err, "error connecting to device at: 1.1.9")
		assert.NotErrorIs(t, result.err, context.DeadlineExceeded)
	case <-ctx.Done():
		t.Fatal("DeviceConnect did not complete")
	}
	_, connected := connection.getDeviceConnection(driverModel.NewKnxAddress(1, 1, 9))
	assert.False(t, connected)
	assert.Empty(t, gateway.Violations())
}

// The device connections were keyed by the address pointer, so a lookup with another instance of
// the same address never found the connection.
func Test_Connection_deviceConnectionsAreKeyedByAddressValue(t *testing.T) {
	connection := &Connection{DeviceConnections: map[uint16]*KnxDeviceConnection{}}
	deviceConnection := &KnxDeviceConnection{address: driverModel.NewKnxAddress(1, 2, 3)}
	connection.addDeviceConnection(deviceConnection)

	found, ok := connection.getDeviceConnection(driverModel.NewKnxAddress(1, 2, 3))
	assert.True(t, ok)
	assert.Same(t, deviceConnection, found)
	_, ok = connection.getDeviceConnection(driverModel.NewKnxAddress(1, 2, 4))
	assert.False(t, ok)
	addresses := connection.deviceConnectionAddresses()
	require.Len(t, addresses, 1)
	assert.Equal(t, "1.2.3", KnxAddressToString(addresses[0]))

	connection.removeDeviceConnection(driverModel.NewKnxAddress(1, 2, 3))
	_, ok = connection.getDeviceConnection(driverModel.NewKnxAddress(1, 2, 3))
	assert.False(t, ok)
}

// The responses of a device were acknowledged from inside the expectation handler, which runs on
// the codec worker while it holds the expectation lock; registering the T_ACK's expectation then
// waited for that lock forever. The codec stopped, and with it the acknowledgement of the
// gateway's tunnelling requests.
func Test_Connection_DeviceConnect_existingDevice(t *testing.T) {
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case result := <-connection.DeviceConnect(ctx, driverModel.NewKnxAddress(1, 1, 5)):
		require.NoError(t, result.err)
		assert.Equal(t, uint16(0x07B0), result.connection.deviceDescriptor)
		assert.Equal(t, uint16(15), result.connection.getMaxApdu())
	case <-ctx.Done():
		t.Fatal("DeviceConnect did not complete")
	}
	_, connected := connection.getDeviceConnection(driverModel.NewKnxAddress(1, 1, 5))
	assert.True(t, connected)

	// The gateway still gets its tunnelling requests acknowledged.
	gateway.SendGroupValueWrite(driverModel.NewKnxAddress(1, 1, 5), []byte{0x09, 0x01}, 1, nil)
	time.Sleep(1500 * time.Millisecond)
	assert.NotContains(t, strings.Join(gateway.Violations(), "\n"), "never acknowledged")
}

// DeviceReadProperty, DeviceReadPropertyDescriptor, DeviceReadMemory and DeviceAuthenticate
// connect to the device first if they are not connected yet, but ignored the connection
// DeviceConnect returned and reported "unable to connect to device" every time.
func Test_Connection_DeviceReadProperty_connectsFirst(t *testing.T) {
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := <-connection.DeviceReadProperty(ctx, driverModel.NewKnxAddress(1, 1, 5), 0, 56, 1, 1)
	require.NoError(t, result.err)
	assert.Equal(t, uint16(15), result.value.GetUint16())
}

// DeviceReadMemory decoded the memory with the datapoint parser, which expects the layout of a
// group value payload: a reserved byte in front of every value of eight bits or more. Memory
// holds the bare values, so a UINT read ran out of data and a USINT read skipped every other
// byte.
func Test_Connection_DeviceReadMemory_decodesBareValues(t *testing.T) {
	memory := map[uint16][]byte{0x4000: {0x00, 0x02, 0x09, 0x01, 0x09, 0x02}}
	for _, test := range []struct {
		datapointType driverModel.KnxDatapointType
		numElements   uint8
		want          []uint64
	}{
		{driverModel.KnxDatapointType_UINT, 3, []uint64{2, 0x0901, 0x0902}},
		{driverModel.KnxDatapointType_USINT, 4, []uint64{0, 2, 9, 1}},
		{driverModel.KnxDatapointType_UDINT, 1, []uint64{0x00020901}},
		{driverModel.KnxDatapointType_UINT, 1, []uint64{2}},
	} {
		t.Run(test.datapointType.String(), func(t *testing.T) {
			gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), memory))
			connection := connectToFakeGateway(t, t.Context(), gateway)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			result := <-connection.DeviceReadMemory(ctx, driverModel.NewKnxAddress(1, 1, 5), 0x4000, test.numElements, &test.datapointType)
			require.NoError(t, result.err)
			var got []uint64
			if result.value.IsList() {
				for _, value := range result.value.GetList() {
					got = append(got, value.GetUint64())
				}
			} else {
				got = append(got, result.value.GetUint64())
			}
			assert.Equal(t, test.want, got)
			assert.Empty(t, gateway.Violations())
		})
	}
}

// A device answers a Memory_Read of memory it does not have with no data. That shrank the
// assumed APDU length until no byte fit into a request any more, and the read never ended.
func Test_Connection_DeviceReadMemory_noData(t *testing.T) {
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	uint16Type := driverModel.KnxDatapointType_UINT
	select {
	case result := <-connection.DeviceReadMemory(ctx, driverModel.NewKnxAddress(1, 1, 5), 0x5000, 1, &uint16Type):
		assert.ErrorContains(t, result.err, "no data")
	case <-ctx.Done():
		t.Fatal("DeviceReadMemory did not complete")
	}
}

// A connection outlives the context it was connected with (the connection cache cancels it as
// soon as the connection is handed out), but the tunnelling ACKs, the heartbeat and everything
// else written to the socket later failed with "i/o timeout" once that context's deadline had
// passed, and the tunnelling handler sent its T_ACKs on the cancelled context.
func Test_Connection_outlivesTheConnectContext(t *testing.T) {
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connectCtx, cancelConnect := context.WithTimeout(t.Context(), time.Second)
	connection := connectToFakeGateway(t, connectCtx, gateway)
	cancelConnect()
	time.Sleep(1500 * time.Millisecond) // past the deadline of the connect context

	gateway.SendGroupValueWrite(driverModel.NewKnxAddress(1, 1, 5), []byte{0x09, 0x01}, 1, nil)
	time.Sleep(1200 * time.Millisecond) // the gateway waits a second for the ACK
	assert.Empty(t, gateway.Violations())

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := <-connection.DeviceReadProperty(ctx, driverModel.NewKnxAddress(1, 1, 5), 0, 56, 1, 1)
	require.NoError(t, result.err)
	assert.Equal(t, uint16(15), result.value.GetUint16())
	require.NoError(t, connection.Ping(ctx))
	time.Sleep(1200 * time.Millisecond)
	assert.Empty(t, gateway.Violations())
}

// The tunnelling handler acknowledged unsolicited T_Data_Connected frames of a device on the
// context the connection was opened with; once that was cancelled, nothing was acknowledged.
func Test_Connection_acknowledgesUnsolicitedDataAfterTheConnectContextEnded(t *testing.T) {
	device := newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil)
	gateway := newFakeKnxGateway(t, device)
	connectCtx, cancelConnect := context.WithCancel(t.Context())
	connectToFakeGateway(t, connectCtx, gateway)
	cancelConnect()

	// A device repeats a response whose T_ACK it did not get.
	gateway.mu.Lock()
	device.connected, device.pending, device.seqSend = true, true, 0
	gateway.deviceSends(device, driverModel.NewApduDataContainer(true, 0, driverModel.NewApduDataDeviceDescriptorResponse(0, []byte{0x07, 0xB0})))
	gateway.mu.Unlock()

	require.Eventually(t, func() bool {
		gateway.mu.Lock()
		defer gateway.mu.Unlock()
		return !device.pending
	}, 3*time.Second, 10*time.Millisecond, "the response was never acknowledged")
	assert.Empty(t, gateway.Violations())
}

// The GroupValue_Response was matched by comparing its source, an individual address, with the
// group address that was read, via reflect.DeepEqual: never equal, so a read of a group address
// without a cached value always timed out.
func Test_Connection_ReadGroupAddress(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	gateway.SetGroupValue([]byte{0x09, 0x03}, []byte{0x00, 45})
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	usint := driverModel.KnxDatapointType_USINT
	select {
	case result := <-connection.ReadGroupAddress(ctx, []byte{0x09, 0x03}, &usint):
		require.NoError(t, result.err)
		assert.Equal(t, uint8(45), result.value.GetUint8())
	case <-ctx.Done():
		t.Fatal("ReadGroupAddress did not complete")
	}
	assert.Empty(t, gateway.Violations())
}

// The reader and the browser were created without the connection's options, so they (and the
// default browser under the browser) logged to the global logger.
func Test_Connection_readerAndBrowserUseTheConnectionLogger(t *testing.T) {
	var global bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&global).Level(zerolog.TraceLevel)
	t.Cleanup(func() { log.Logger = previous })

	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("maxApdu", "1.1.5#0/56").Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	require.NoError(t, readResult.GetErr())
	// The group objects of a device that does not exist: the browser logs the failure.
	browseRequest, err := connection.BrowseRequestBuilder().AddQuery("objects", "1.1.9#com-obj").Build()
	require.NoError(t, err)
	browseResult := <-browseRequest.Execute(ctx)
	require.NoError(t, browseResult.GetErr())

	assert.Empty(t, global.String())
}

// A property of a generic type (PID_PROGRAM_VERSION is PDT_GENERIC_05) came back as a list
// holding one raw byte array, while the serializer and every reader expect a list of its bytes,
// so reading its elements as bytes panicked.
func Test_Connection_DeviceReadProperty_genericPropertyIsAListOfBytes(t *testing.T) {
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result := <-connection.DeviceReadProperty(ctx, driverModel.NewKnxAddress(1, 1, 5), 3, 13, 1, 1)
	require.NoError(t, result.err)
	require.True(t, result.value.IsList())
	var programVersion []byte
	for _, element := range result.value.GetList() {
		programVersion = append(programVersion, element.GetUint8())
	}
	assert.Equal(t, []byte{0, 131, 10, 1, 0x12}, programVersion)
	assert.Equal(t, []byte{0, 131, 10, 1, 0x12}, utils.PlcValueUint8ListToByteArray(result.value))
}

// Close told the gateway it was leaving but never disconnected the codec, so the UDP socket
// and the codec's workers stayed behind every closed connection.
func Test_Connection_Close_closesTheSocket(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)
	transportInstance := connection.messageCodec.(spi.TransportInstanceExposer).GetTransportInstance()
	require.True(t, transportInstance.IsConnected())

	require.NoError(t, connection.Close())

	assert.False(t, connection.messageCodec.IsRunning(), "the codec's workers must stop")
	assert.False(t, transportInstance.IsConnected(), "the UDP socket must be closed")
	assert.Empty(t, gateway.Violations())
}

// Close waits for the keepalive sender, and a heartbeat the gateway does not answer must not
// hold it up until the request times out.
func Test_Connection_Close_doesNotWaitForAnUnansweredHeartbeat(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	gateway.mu.Lock()
	gateway.silentHeartbeats = true
	gateway.mu.Unlock()
	connection := connectToFakeGateway(t, t.Context(), gateway)
	connection.stopConnectionStateTimer()
	connection.keepaliveInterval = 10 * time.Millisecond
	connection.startConnectionStateTimer()
	require.Eventually(t, func() bool { return gateway.Heartbeats() > 0 }, 5*time.Second, time.Millisecond)

	start := time.Now()
	require.NoError(t, connection.Close())
	assert.Less(t, time.Since(start), connection.getRequestTimeout()/2, "Close waited for the heartbeat to time out")
}

// A connect cancelled while it waited for the CONNECT_RESPONSE gave up on the tunnel without a
// word to the gateway. The gateway had assigned the tunnel all the same and kept it for its
// connection alive time (two minutes), so a gateway with a single tunnel refused the next
// connect until then.
func Test_Connection_Connect_cancelledSetupReleasesTheTunnel(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	hold := make(chan struct{})
	gateway.mu.Lock()
	gateway.holdConnectResponse = hold
	gateway.mu.Unlock()
	connection := newFakeGatewayConnection(t, gateway)
	t.Cleanup(func() { _ = connection.messageCodec.Disconnect() })

	ctx, cancel := context.WithCancel(t.Context())
	connected := make(chan error, 1)
	go func() { connected <- connection.Connect(ctx) }()
	require.Eventually(t, func() bool { return gateway.ConnectRequests() > 0 }, 5*time.Second, time.Millisecond)
	cancel()
	close(hold) // the gateway assigns the tunnel after all

	select {
	case err := <-connected:
		require.Error(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("Connect did not return")
	}
	assert.Equal(t, []uint8{gateway.channel}, gateway.Disconnects(), "the assigned tunnel must be released")
	assert.Empty(t, gateway.Violations())
}

// A CONNECT_RESPONSE that came in after the connection request timed out found its expectation
// gone and the socket closed. The gateway had assigned the tunnel all the same and kept it for
// its connection alive time (two minutes), so a gateway with a single tunnel refused the next
// connect until then.
func Test_Connection_Connect_lateConnectResponseReleasesTheTunnel(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	hold := make(chan struct{})
	gateway.mu.Lock()
	gateway.holdConnectResponse = hold
	gateway.mu.Unlock()
	connection := newFakeGatewayConnection(t, gateway)
	connection.options["request-timeout-ms"] = []string{"100"}
	connection.lateConnectResponseGrace = 30 * time.Second
	t.Cleanup(func() { _ = connection.messageCodec.Disconnect() })

	connected := make(chan error, 1)
	go func() { connected <- connection.Connect(t.Context()) }()
	require.Eventually(t, func() bool { return gateway.ConnectRequests() > 0 }, 5*time.Second, time.Millisecond)
	time.Sleep(10 * connection.getRequestTimeout()) // well past the request timeout
	close(hold)                                     // the gateway assigns the tunnel late

	select {
	case err := <-connected:
		var timeoutError utils.TimeoutError
		require.ErrorAs(t, err, &timeoutError)
	case <-time.After(30 * time.Second):
		t.Fatal("Connect did not return")
	}
	assert.Equal(t, []uint8{gateway.channel}, gateway.Disconnects(), "the late assigned tunnel must be released")
	assert.Empty(t, gateway.Violations())
}

// Ping must inspect the Status of ConnectionStateResponse, return an error on non-NO_ERROR
// (such as INVALID_CONNECTION_ID), invalidate and close the connection, and skip sending
// DISCONNECT_REQUEST for a channel the gateway no longer knows.
func Test_Connection_Ping_failsAndInvalidatesOnInvalidConnectionId(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)
	transportInstance := connection.messageCodec.(spi.TransportInstanceExposer).GetTransportInstance()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, connection.Ping(ctx))

	gateway.SetHeartbeatStatus(driverModel.Status_INVALID_CONNECTION_ID)
	err := connection.Ping(ctx)
	require.Error(t, err)
	assert.ErrorContains(t, err, driverModel.Status_INVALID_CONNECTION_ID.String())
	assert.True(t, connection.IsInvalidated())
	assert.False(t, connection.IsConnected())
	assert.False(t, connection.messageCodec.IsRunning(), "codec workers must stop after invalidation")
	assert.False(t, transportInstance.IsConnected(), "UDP socket must be closed after invalidation")
	assert.Empty(t, gateway.Disconnects(), "must not send DISCONNECT_REQUEST when gateway returned INVALID_CONNECTION_ID")
	assert.Empty(t, gateway.Violations())
}

// When the keepalive receives INVALID_CONNECTION_ID over the real UDP codec, it must exit
// cleanly, close the connection without deadlocking, stop sending heartbeats, and skip
// DISCONNECT_REQUEST.
func Test_Connection_keepalive_invalidatesOnInvalidConnectionIdOverUdp(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)
	connection.stopConnectionStateTimer()
	connection.keepaliveInterval = 20 * time.Millisecond
	gateway.SetHeartbeatStatus(driverModel.Status_INVALID_CONNECTION_ID)
	connection.startConnectionStateTimer()

	require.Eventually(t, func() bool {
		return connection.IsInvalidated() && !connection.messageCodec.IsRunning()
	}, 5*time.Second, 10*time.Millisecond, "keepalive must invalidate and close the connection")

	require.NoError(t, connection.Close())
	assert.False(t, connection.IsConnected())
	assert.Empty(t, gateway.Disconnects(), "must not send DISCONNECT_REQUEST for an unknown channel")
	assert.Empty(t, gateway.Violations())
}

// A gateway-initiated DISCONNECT_REQUEST for an unknown channel must be answered with
// INVALID_CONNECTION_ID without closing our tunnel; one for our active channel must be
// answered with NO_ERROR and tear down the connection cleanly without sending a client
// DISCONNECT_REQUEST.
func Test_Connection_incomingDisconnectRequestOverUdp(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)

	// Wrong channel: client replies INVALID_CONNECTION_ID and stays connected.
	gateway.SendDisconnectRequest(gateway.channel + 1)
	require.Eventually(t, func() bool {
		return len(gateway.DisconnectResponses()) == 1
	}, 5*time.Second, 10*time.Millisecond, "client must reply to DisconnectRequest for unknown channel")
	responses := gateway.DisconnectResponses()
	assert.Equal(t, gateway.channel+1, responses[0].GetCommunicationChannelId())
	assert.Equal(t, driverModel.Status_INVALID_CONNECTION_ID, responses[0].GetStatus())
	assert.False(t, connection.IsInvalidated())
	require.NoError(t, connection.Ping(t.Context()))

	// Matching channel: client replies NO_ERROR, closes cleanly, and sends no client DISCONNECT_REQUEST.
	gateway.SendDisconnectRequest(gateway.channel)
	require.Eventually(t, func() bool {
		return len(gateway.DisconnectResponses()) == 2 && connection.IsInvalidated() && !connection.messageCodec.IsRunning()
	}, 5*time.Second, 10*time.Millisecond, "client must acknowledge gateway DisconnectRequest and close")
	responses = gateway.DisconnectResponses()
	assert.Equal(t, gateway.channel, responses[1].GetCommunicationChannelId())
	assert.Equal(t, driverModel.Status_NO_ERROR, responses[1].GetStatus())

	require.NoError(t, connection.Close())
	assert.False(t, connection.IsConnected())
	assert.Empty(t, gateway.Disconnects(), "must not send client DISCONNECT_REQUEST after gateway initiated disconnect")
	assert.Empty(t, gateway.Violations())
}

// Over the real UDP codec, 3 consecutive unanswered heartbeats must cause the keepalive
// worker to close the connection (sending DISCONNECT_REQUEST per KNXnet/IP Core §5.4) and
// stop sending further CONNECTIONSTATE_REQUEST frames.
func Test_Connection_keepalive_closesAfterThreeConsecutiveTimeoutsOverUdp(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := newFakeGatewayConnection(t, gateway)
	connection.options["request-timeout-ms"] = []string{"50"}
	connection.keepaliveInterval = 20 * time.Millisecond
	require.NoError(t, connection.Connect(t.Context()))
	t.Cleanup(func() {
		_ = connection.Close()
		_ = connection.messageCodec.Disconnect()
	})

	gateway.mu.Lock()
	gateway.silentHeartbeats = true
	gateway.mu.Unlock()

	require.Eventually(t, func() bool {
		return connection.IsInvalidated() && !connection.messageCodec.IsRunning()
	}, 5*time.Second, 10*time.Millisecond, "keepalive must invalidate and close after 3 consecutive timeouts")

	require.NoError(t, connection.Close())
	assert.Equal(t, []uint8{gateway.channel}, gateway.Disconnects(), "KNXnet/IP Core §5.4 sends DISCONNECT_REQUEST after 3 unanswered heartbeats")
	assert.GreaterOrEqual(t, gateway.Heartbeats(), maxConsecutiveKeepaliveFailures)
	assert.Empty(t, gateway.Violations())
}

// startTestSNATRelay relays UDP datagrams between a client and target using separate client-facing
// and target-facing UDP sockets, so target always observes the relay's outbound socket address
// instead of the client's local IP:port (just like SNAT).
func startTestSNATRelay(t *testing.T, target *net.UDPAddr) url.URL {
	t.Helper()
	clientSide, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	gatewaySide, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)

	var (
		mu         sync.Mutex
		clientAddr *net.UDPAddr
		wg         sync.WaitGroup
	)
	wg.Go(func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := clientSide.ReadFromUDP(buf)
			if err != nil {
				return
			}
			mu.Lock()
			clientAddr = from
			mu.Unlock()
			_, _ = gatewaySide.WriteToUDP(buf[:n], target)
		}
	})
	wg.Go(func() {
		buf := make([]byte, 1500)
		for {
			n, _, err := gatewaySide.ReadFromUDP(buf)
			if err != nil {
				return
			}
			mu.Lock()
			dst := clientAddr
			mu.Unlock()
			if dst != nil {
				_, _ = clientSide.WriteToUDP(buf[:n], dst)
			}
		}
	})
	t.Cleanup(func() {
		_ = clientSide.Close()
		_ = gatewaySide.Close()
		wg.Wait()
	})
	return url.URL{Scheme: "udp", Host: clientSide.LocalAddr().String()}
}

// With nat-mode unset or false, the client preserves the existing KNXnet/IP behaviour of
// embedding its UDP socket's local IPv4 address and port in every HPAI.
func Test_Connection_natMode_falseSendsLocalHPAI(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options map[string][]string
	}{
		{"default unset", map[string][]string{}},
		{"explicit false", map[string][]string{"nat-mode": {"false"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := newFakeKnxGateway(t)
			gateway.SetRouteByHPAI(true)
			connection := newFakeGatewayConnectionToURL(t, gateway.url(), tc.options)
			require.NoError(t, connection.Connect(t.Context()))
			t.Cleanup(func() {
				_ = connection.Close()
				_ = connection.messageCodec.Disconnect()
			})

			localAddr, err := connection.getLocalAddress()
			require.NoError(t, err)
			var wantIP [4]byte
			copy(wantIP[:], localAddr.IP.To4())
			wantHPAI := recordedHPAI{
				protocol: driverModel.HostProtocolCode_IPV4_UDP,
				ip:       wantIP,
				port:     uint16(localAddr.Port),
			}

			require.NoError(t, connection.Ping(t.Context()))
			require.NoError(t, connection.Close())

			search, ctrl, data, state, disc := gateway.RecordedHPAIs()
			require.Len(t, search, 1)
			require.Len(t, ctrl, 1)
			require.Len(t, data, 1)
			require.GreaterOrEqual(t, len(state), 1)
			require.Len(t, disc, 1)
			assert.Equal(t, wantHPAI, search[0])
			assert.Equal(t, wantHPAI, ctrl[0])
			assert.Equal(t, wantHPAI, data[0])
			assert.Equal(t, wantHPAI, state[0])
			assert.Equal(t, wantHPAI, disc[0])
			assert.Empty(t, gateway.Violations())
		})
	}
}

// With nat-mode=true (KNX Standard 3/8/2 §5.2.3), every client request carries 0.0.0.0:0 in its
// HPAI endpoints so a gateway behind SNAT routes all replies and tunnel indications back to the
// UDP source endpoint, even when the gateway itself replies with 0.0.0.0:0 HPAIs.
func Test_Connection_natMode_trueSendsZeroHPAIAndWorksThroughSNAT(t *testing.T) {
	t.Run("nat-mode false fails through SNAT when gateway routes by HPAI", func(t *testing.T) {
		gateway := newFakeKnxGateway(t)
		gateway.SetRouteByHPAI(true)
		snatURL := startTestSNATRelay(t, gateway.conn.LocalAddr().(*net.UDPAddr))

		connection := newFakeGatewayConnectionToURL(t, snatURL, map[string][]string{
			"nat-mode":           {"false"},
			"request-timeout-ms": {"100"},
		})
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer cancel()
		err := connection.Connect(ctx)
		require.Error(t, err, "non-NAT client behind SNAT must not receive replies routed to its private HPAI")
		// The search request's expectation expires at the deadline of ctx, so the request fails
		// with whichever of the two timeouts is seen first (utils.IsTimeoutError).
		assert.True(t, utils.IsTimeoutError(err), "want a timeout, got %v", err)
		// Nothing orders the gateway's recording of the SEARCH_REQUEST before Connect returns.
		var search []recordedHPAI
		require.Eventually(t, func() bool {
			search, _, _, _, _ = gateway.RecordedHPAIs()
			return len(search) > 0
		}, 5*time.Second, 10*time.Millisecond, "SEARCH_REQUEST must have reached the gateway through SNAT")
		require.Len(t, search, 1, "SEARCH_REQUEST must have reached the gateway through SNAT")
		assert.False(t, search[0].isZero(), "non-NAT client must have sent a non-zero local HPAI")
		_ = connection.Close()
	})

	t.Run("nat-mode true completes full lifecycle through SNAT", func(t *testing.T) {
		gateway := newFakeKnxGateway(t)
		gateway.SetRouteByHPAI(true)
		gateway.SetNatResponseHPAI(true)
		gateway.SetGroupValue([]byte{0x09, 0x01}, []byte{0x01})
		snatURL := startTestSNATRelay(t, gateway.conn.LocalAddr().(*net.UDPAddr))

		connection := newFakeGatewayConnectionToURL(t, snatURL, map[string][]string{
			"nat-mode": {"true"},
		})
		require.NoError(t, connection.Connect(t.Context()))
		t.Cleanup(func() {
			_ = connection.Close()
			_ = connection.messageCodec.Disconnect()
		})

		// Heartbeat / CONNECTIONSTATE_REQUEST works through SNAT.
		require.NoError(t, connection.Ping(t.Context()))

		// Group value read works through SNAT.
		readReq, err := connection.ReadRequestBuilder().AddTagAddress("g", "1/1/1:BOOL").Build()
		require.NoError(t, err)
		readRes := <-readReq.Execute(t.Context())
		require.NoError(t, readRes.GetErr())
		assert.Equal(t, true, readRes.GetResponse().GetValue("g").GetBool())

		// Incoming gateway TUNNELING_REQUEST is delivered through SNAT and acknowledged.
		gateway.SendGroupValueWrite(driverModel.NewKnxAddress(1, 1, 5), []byte{0x09, 0x02}, 1, nil)
		require.Eventually(t, func() bool {
			connection.valueCacheMutex.RLock()
			defer connection.valueCacheMutex.RUnlock()
			_, ok := connection.valueCache[0x0902]
			return ok
		}, 5*time.Second, 10*time.Millisecond)

		// Clean disconnect through SNAT.
		require.NoError(t, connection.Close())

		wantZero := recordedHPAI{
			protocol: driverModel.HostProtocolCode_IPV4_UDP,
			ip:       [4]byte{0, 0, 0, 0},
			port:     0,
		}
		search, ctrl, data, state, disc := gateway.RecordedHPAIs()
		require.Len(t, search, 1)
		require.Len(t, ctrl, 1)
		require.Len(t, data, 1)
		require.GreaterOrEqual(t, len(state), 1)
		require.Len(t, disc, 1)
		assert.Equal(t, wantZero, search[0])
		assert.Equal(t, wantZero, ctrl[0])
		assert.Equal(t, wantZero, data[0])
		for _, s := range state {
			assert.Equal(t, wantZero, s)
		}
		assert.Equal(t, wantZero, disc[0])
		assert.Empty(t, gateway.Violations())
	})
}

// A CONNECT_RESPONSE with status NO_ERROR but without the tunnel connection data block (another
// block type, or none at all) was type-asserted without a check, so Connect panicked on the
// caller's goroutine. It now fails with an error and gives the assigned channel back.
func Test_Connection_Connect_rejectsAConnectResponseWithoutATunnelDataBlock(t *testing.T) {
	for name, dataBlock := range map[string]driverModel.ConnectionResponseDataBlock{
		"device management block": driverModel.NewConnectionResponseDataBlockDeviceManagement(),
		"no block":                nil,
	} {
		t.Run(name, func(t *testing.T) {
			gateway := newFakeKnxGateway(t)
			gateway.SetConnectResponseDataBlock(dataBlock)
			connection := newFakeGatewayConnection(t, gateway)
			t.Cleanup(func() { _ = connection.messageCodec.Disconnect() })

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("Connect panicked: %v", r)
					}
				}()
				err = connection.Connect(ctx)
			}()
			require.ErrorContains(t, err, "tunnel connection data block")
			assert.False(t, connection.IsConnected())
			assert.Equal(t, []uint8{gateway.channel}, gateway.Disconnects(), "the assigned channel must be released")
			assert.Empty(t, gateway.Violations())
		})
	}
}

// An L_Data.ind whose data frame is not an extended frame (here an acknowledgement frame) was
// type-asserted without a check in the tunnelling handler: the panic ended the handler, and
// no group value of the connection was processed after it.
func Test_Connection_tunnelingHandlerSkipsAnIndicationWithoutAnExtendedFrame(t *testing.T) {
	gateway := newFakeKnxGateway(t)
	connection := connectToFakeGateway(t, t.Context(), gateway)

	gateway.SendCEMI(driverModel.NewLDataInd(0, nil,
		driverModel.NewLDataFrameACK(true, true, driverModel.CEMIPriority_LOW, false, false)))
	gateway.SendGroupValueWrite(driverModel.NewKnxAddress(1, 1, 5), []byte{0x09, 0x02}, 1, nil)
	require.Eventually(t, func() bool {
		connection.valueCacheMutex.RLock()
		defer connection.valueCacheMutex.RUnlock()
		_, ok := connection.valueCache[0x0902]
		return ok
	}, 5*time.Second, 10*time.Millisecond, "the group value after the skipped frame was not processed")
	assert.Empty(t, gateway.Violations())
}
