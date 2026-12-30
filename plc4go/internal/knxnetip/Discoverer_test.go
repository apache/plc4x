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
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// closeTimeout is the budget a Discoverer.Close gets in the tests below. The
// discovery window itself is 5s per scan, but Close cancels all in-flight scans,
// so this is generous by design: it only has to catch a Close which hangs
// forever (which is what an unbalanced WaitGroup used to produce).
const closeTimeout = 30 * time.Second

func testDiscoverer(t *testing.T) *Discoverer {
	// Deliberately NOT testutils.EnrichOptionsWithOptionsForTesting: that one
	// spins up an extra worker pool which would show up in the goroutine counts
	// these tests compare.
	return NewDiscoverer(options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
}

// requireCloseWithin closes the discoverer and fails the test if Close doesn't
// return within the given budget instead of blocking the test binary forever.
func requireCloseWithin(t *testing.T, d *Discoverer, timeout time.Duration) {
	t.Helper()
	closed := make(chan error, 1)
	go func() {
		closed <- d.Close()
	}()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(timeout):
		dumpGoroutines(t)
		t.Fatalf("Close did not return within %s", timeout)
	}
}

// assertNoGoroutineLeak checks that the number of running goroutines settles
// back at (or below) the baseline. Goroutines the runtime tears down lazily
// make a single sample flaky, hence the retries.
func assertNoGoroutineLeak(t *testing.T, baseline int) {
	t.Helper()
	current := runtime.NumGoroutine()
	for i := 0; i < 100 && current > baseline; i++ {
		time.Sleep(50 * time.Millisecond)
		current = runtime.NumGoroutine()
	}
	if current > baseline {
		dumpGoroutines(t)
		t.Fatalf("goroutine leak detected: baseline %d, now %d", baseline, current)
	}
}

func dumpGoroutines(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	t.Logf("goroutine dump:\n%s", buf[:n])
}

// TestDiscovererDiscoverWithCanceledContext pins that a discovery started on an
// already canceled context neither leaks goroutines nor makes Close hang.
func TestDiscovererDiscoverWithCanceledContext(t *testing.T) {
	baseline := runtime.NumGoroutine()

	d := testDiscoverer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var callbackCalls atomic.Int32
	if err := d.Discover(ctx, func(_ apiModel.PlcDiscoveryItem) { callbackCalls.Add(1) }); err != nil {
		assert.ErrorIs(t, err, context.Canceled)
	}
	requireCloseWithin(t, d, closeTimeout)

	assert.Zero(t, callbackCalls.Load(), "no discovery item can be found on a canceled context")
	assertNoGoroutineLeak(t, baseline)
}

// TestDiscovererDiscoverWithExpiringContext runs a couple of discoveries whose
// context expires while the scans are being set up. This is the shape which used
// to strand the scan goroutines (work submitted to the worker pool was silently
// dropped once the context was done, so the WaitGroup tracking it never reached
// zero and Close blocked forever).
func TestDiscovererDiscoverWithExpiringContext(t *testing.T) {
	baseline := runtime.NumGoroutine()

	for range 5 {
		d := testDiscoverer(t)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if err := d.Discover(ctx, func(_ apiModel.PlcDiscoveryItem) {}); err != nil {
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		}
		requireCloseWithin(t, d, closeTimeout)
		cancel()
	}

	assertNoGoroutineLeak(t, baseline)
}

// requireScannableInterface skips the test if this machine has no interface a scan could
// run on. Without one the test would silently degrade into "Close with nothing to cancel",
// which the other tests cover already.
func requireScannableInterface(t *testing.T) {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("cannot enumerate the network interfaces: %v", err)
	}
	for _, netInterface := range interfaces {
		addrs, err := netInterface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ipv4Addr net.IP
			switch typedAddr := addr.(type) {
			case *net.IPNet:
				ipv4Addr = typedAddr.IP.To4()
			case *net.IPAddr:
				ipv4Addr = typedAddr.IP.To4()
			}
			if ipv4Addr != nil && !ipv4Addr.IsLoopback() {
				return
			}
		}
	}
	t.Skip("no non-loopback ipv4 interface to scan on")
}

// TestDiscovererCloseCancelsRunningDiscovery pins that Close aborts scans which
// are still within their discovery window instead of waiting it out.
//
// Unlike the other tests here this one really opens udp sockets and sends multicast
// SearchRequests, which is the only way to get a scan into its discovery window, so it is
// skipped in short mode and on machines without a scannable interface.
func TestDiscovererCloseCancelsRunningDiscovery(t *testing.T) {
	if testing.Short() {
		t.Skip("this test does real network i/o")
	}
	requireScannableInterface(t)

	baseline := runtime.NumGoroutine()

	d := testDiscoverer(t)
	require.NoError(t, d.Discover(context.Background(), func(_ apiModel.PlcDiscoveryItem) {}))

	start := time.Now()
	requireCloseWithin(t, d, closeTimeout)
	assert.Less(t, time.Since(start), discoveryWindow, "Close should cancel the running scans, not wait out the discovery window")

	assertNoGoroutineLeak(t, baseline)
}

// TestDiscovererCloseWithoutDiscover pins that Close is safe (and quick) even if
// no discovery ever ran.
func TestDiscovererCloseWithoutDiscover(t *testing.T) {
	baseline := runtime.NumGoroutine()
	d := testDiscoverer(t)
	requireCloseWithin(t, d, closeTimeout)
	assertNoGoroutineLeak(t, baseline)
}

func buildTestSearchResponse(deviceName string, addr []byte, port uint16) driverModel.SearchResponse {
	friendlyName := make([]byte, 30)
	copy(friendlyName, deviceName)
	return driverModel.NewSearchResponse(
		driverModel.NewHPAIControlEndpoint(
			driverModel.HostProtocolCode_IPV4_UDP,
			driverModel.NewIPAddress(addr),
			port,
		),
		driverModel.NewDIBDeviceInfo(
			8,
			driverModel.KnxMedium_MEDIUM_TP1,
			driverModel.NewDeviceStatus(false),
			driverModel.NewKnxAddress(1, 1, 0),
			driverModel.NewProjectInstallationIdentifier(0, 1),
			[]byte{0, 0, 0, 0, 0, 0},
			driverModel.NewIPAddress([]byte{224, 0, 23, 12}),
			driverModel.NewMACAddress([]byte{0, 0, 0, 0, 0, 0}),
			friendlyName,
		),
		driverModel.NewDIBSuppSvcFamilies(2, nil),
	)
}

// TestDiscovererDiscoveryItemFromMessage pins the (formerly unchecked) type
// assertion on messages coming out of the codec: anything which isn't a
// SearchResponse has to be skipped instead of panicking the scan goroutine. The
// discovered host is always the source of the response; the control endpoint it
// names only contributes the port.
func TestDiscovererDiscoveryItemFromMessage(t *testing.T) {
	source := &net.UDPAddr{IP: net.IPv4(192, 168, 42, 11), Port: 40000}
	tests := []struct {
		name           string
		message        spi.Message
		source         *net.UDPAddr
		wantOk         bool
		wantName       string
		wantRemoteHost string
	}{
		{
			name:    "nil message",
			message: nil,
			source:  source,
			wantOk:  false,
		},
		{
			name: "not a search response",
			message: driverModel.NewSearchRequest(
				driverModel.NewHPAIDiscoveryEndpoint(
					driverModel.HostProtocolCode_IPV4_UDP,
					driverModel.NewIPAddress([]byte{192, 168, 42, 11}),
					3671,
				),
			),
			source: source,
			wantOk: false,
		},
		{
			name:           "search response naming its source",
			message:        buildTestSearchResponse("KNX IP Router", []byte{192, 168, 42, 11}, 3671),
			source:         source,
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:3671",
		},
		{
			name:           "search response naming another host",
			message:        buildTestSearchResponse("KNX IP Router", []byte{10, 0, 0, 99}, 3671),
			source:         &net.UDPAddr{IP: net.IPv4(192, 168, 42, 11), Port: 3671},
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:3671",
		},
		{
			name:           "search response naming no control endpoint",
			message:        buildTestSearchResponse("KNX IP Router", []byte{0, 0, 0, 0}, 0),
			source:         source,
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:40000",
		},
		{
			name:           "search response naming only a port",
			message:        buildTestSearchResponse("KNX IP Router", []byte{0, 0, 0, 0}, 3672),
			source:         source,
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:40000",
		},
		{
			// A gateway at 10.0.0.99:3671 behind a NAT that maps it to 192.168.42.11:40000.
			name:           "search response naming its address behind a nat",
			message:        buildTestSearchResponse("KNX IP Router", []byte{10, 0, 0, 99}, 3671),
			source:         source,
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:40000",
		},
		{
			name:           "search response naming its source with another port",
			message:        buildTestSearchResponse("KNX IP Router", []byte{192, 168, 42, 11}, 3672),
			source:         source,
			wantOk:         true,
			wantName:       "KNX IP Router",
			wantRemoteHost: "192.168.42.11:3672",
		},
		{
			name:    "search response without a source",
			message: buildTestSearchResponse("KNX IP Router", []byte{192, 168, 42, 11}, 3671),
			source:  nil,
			wantOk:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := testDiscoverer(t)
			t.Cleanup(func() {
				require.NoError(t, d.Close())
			})
			got, ok := d.discoveryItemFromMessage(tt.message, tt.source, false)
			require.Equal(t, tt.wantOk, ok)
			if !tt.wantOk {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tt.wantName, got.GetName())
			assert.Equal(t, "knxnet-ip", got.GetProtocolCode())
			assert.Equal(t, "udp", got.GetTransportCode())
			assert.Equal(t, tt.wantRemoteHost, got.GetTransportUrl().Host)
		})
	}
}

// A gateway answers a SEARCH_REQUEST from its own unicast address to the endpoint named in the
// request, never from the multicast address the request went to. The scan used a socket
// connected to 224.0.23.12:3671, which drops every such datagram, so Discover found nothing. A
// stand-in for the multicast group on loopback receives the request here and a second socket
// answers, as a gateway would.
func TestDiscoverer_scanAddress_receivesUnicastResponses(t *testing.T) {
	group, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = group.Close() })
	gateway, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = gateway.Close() })

	requestEndpoint := make(chan string, 1)
	go func() {
		buf := make([]byte, 1500)
		n, from, err := group.ReadFromUDP(buf)
		if err != nil {
			return
		}
		request, err := driverModel.KnxNetIpMessageParse[driverModel.SearchRequest](context.Background(), buf[:n])
		if err != nil {
			requestEndpoint <- "unparseable: " + err.Error()
			return
		}
		endpoint := request.GetHpaiIDiscoveryEndpoint()
		addr := endpoint.GetIpAddress().GetAddr()
		requestEndpoint <- (&net.UDPAddr{IP: net.IP(addr), Port: int(endpoint.GetIpPort())}).String() + " from " + from.String()
		to := &net.UDPAddr{IP: net.IP(addr), Port: int(endpoint.GetIpPort())}
		for _, response := range []driverModel.SearchResponse{
			buildTestSearchResponse("Gateway A", []byte{127, 0, 0, 1}, 3671),
			// A gateway behind NAT names no control endpoint: the client uses the source.
			buildTestSearchResponse("Gateway B", []byte{0, 0, 0, 0}, 0),
		} {
			data, err := response.Serialize()
			if err == nil {
				_, _ = gateway.WriteToUDP(data, to)
			}
		}
	}()

	d := testDiscoverer(t)
	d.discoveryWindow = 500 * time.Millisecond
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	found := map[string]string{}
	d.scanAddress(t.Context(), group.LocalAddr().(*net.UDPAddr), net.IPv4(127, 0, 0, 1), false, func(item apiModel.PlcDiscoveryItem) {
		found[item.GetName()] = item.GetTransportUrl().Host
	})

	select {
	case endpoint := <-requestEndpoint:
		// The request names the socket it was sent from, so the gateway answers there.
		parts := strings.Split(endpoint, " from ")
		require.Len(t, parts, 2, endpoint)
		assert.Equal(t, parts[1], parts[0])
	default:
		t.Fatal("no SEARCH_REQUEST arrived")
	}
	assert.Equal(t, map[string]string{
		"Gateway A": "127.0.0.1:3671",
		"Gateway B": gateway.LocalAddr().String(),
	}, found)
}

func TestDiscoverer_parseNatMode(t *testing.T) {
	tests := []struct {
		name string
		opts []options.WithDiscoveryOption
		want bool
	}{
		{"default false", nil, false},
		{"unrelated option", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("other", true)}, false},
		{"bool true", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", true)}, true},
		{"bool false", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", false)}, false},
		{"string true", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", "true")}, true},
		{"string trimmed 1", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", " 1 ")}, true},
		{"string false", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", "false")}, false},
		{"invalid string falls back", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", "maybe")}, false},
		{"invalid type falls back", []options.WithDiscoveryOption{options.WithDiscoveryOptionProtocolSpecific("nat-mode", 42)}, false},
		{"last option wins", []options.WithDiscoveryOption{
			options.WithDiscoveryOptionProtocolSpecific("nat-mode", true),
			options.WithDiscoveryOptionProtocolSpecific("nat-mode", false),
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := testDiscoverer(t)
			t.Cleanup(func() { require.NoError(t, d.Close()) })
			assert.Equal(t, tt.want, d.parseNatMode(tt.opts))
		})
	}
}

// In NAT mode (KNX Standard 3/8/2 §5.2.3), Discoverer sends 0.0.0.0:0 in its SEARCH_REQUEST
// HPAI so gateways reply to the UDP source endpoint, and attaches nat-mode=true to discovered items.
func TestDiscoverer_scanAddress_natMode(t *testing.T) {
	group, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = group.Close() })
	gateway, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = gateway.Close() })

	type capturedRequest struct {
		protocol driverModel.HostProtocolCode
		endpoint string
		err      string
	}
	requestCh := make(chan capturedRequest, 1)
	var responderWg sync.WaitGroup
	t.Cleanup(func() {
		_ = group.Close()
		_ = gateway.Close()
		responderWg.Wait()
	})
	responderWg.Go(func() {
		buf := make([]byte, 1500)
		n, from, err := group.ReadFromUDP(buf)
		if err != nil {
			return
		}
		request, err := driverModel.KnxNetIpMessageParse[driverModel.SearchRequest](context.Background(), buf[:n])
		if err != nil {
			requestCh <- capturedRequest{err: "unparseable: " + err.Error()}
			return
		}
		endpoint := request.GetHpaiIDiscoveryEndpoint()
		addr := endpoint.GetIpAddress().GetAddr()
		requestCh <- capturedRequest{
			protocol: endpoint.GetHostProtocolCode(),
			endpoint: (&net.UDPAddr{IP: net.IP(addr), Port: int(endpoint.GetIpPort())}).String(),
		}
		// Per KNX 3/8/2 §5.2.3: when HPAI is 0.0.0.0:0, reply to UDP source endpoint `from`.
		to := from
		if !net.IP(addr).IsUnspecified() || endpoint.GetIpPort() != 0 {
			to = &net.UDPAddr{IP: net.IP(addr), Port: int(endpoint.GetIpPort())}
		}
		for _, response := range []driverModel.SearchResponse{
			buildTestSearchResponse("Gateway A", []byte{127, 0, 0, 1}, 3671),
			buildTestSearchResponse("Gateway B", []byte{0, 0, 0, 0}, 0),
		} {
			data, err := response.Serialize()
			if err == nil {
				_, _ = gateway.WriteToUDP(data, to)
			}
		}
	})

	d := testDiscoverer(t)
	d.discoveryWindow = 500 * time.Millisecond
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	found := map[string]apiModel.PlcDiscoveryItem{}
	d.scanAddress(t.Context(), group.LocalAddr().(*net.UDPAddr), net.IPv4(127, 0, 0, 1), true, func(item apiModel.PlcDiscoveryItem) {
		found[item.GetName()] = item
	})

	select {
	case req := <-requestCh:
		require.Empty(t, req.err)
		assert.Equal(t, driverModel.HostProtocolCode_IPV4_UDP, req.protocol)
		assert.Equal(t, "0.0.0.0:0", req.endpoint)
	default:
		t.Fatal("no SEARCH_REQUEST arrived")
	}
	require.Contains(t, found, "Gateway A")
	require.Contains(t, found, "Gateway B")
	assert.Equal(t, "127.0.0.1:3671", found["Gateway A"].GetTransportUrl().Host)
	assert.Equal(t, gateway.LocalAddr().String(), found["Gateway B"].GetTransportUrl().Host)
	assert.Equal(t, map[string][]string{"nat-mode": {"true"}}, found["Gateway A"].GetOptions())
	assert.Equal(t, map[string][]string{"nat-mode": {"true"}}, found["Gateway B"].GetOptions())
}

// TestDiscoverer_Discover_propagatesNatMode exercises the full Discover() -> scanAddress() wiring
// with WithDiscoveryOptionProtocolSpecific("nat-mode", true).
func TestDiscoverer_Discover_propagatesNatMode(t *testing.T) {
	if testing.Short() {
		t.Skip("this test does real network i/o")
	}
	interfaces, err := net.Interfaces()
	require.NoError(t, err)
	var chosenIf string
	var chosenIP net.IP
	for _, netInterface := range interfaces {
		addrs, err := netInterface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch typed := addr.(type) {
			case *net.IPNet:
				ip = typed.IP.To4()
			case *net.IPAddr:
				ip = typed.IP.To4()
			}
			if ip != nil && !ip.IsLoopback() {
				chosenIf = netInterface.Name
				chosenIP = ip
				break
			}
		}
		if chosenIP != nil {
			break
		}
	}
	if chosenIP == nil {
		t.Skip("no non-loopback ipv4 interface to scan on")
	}

	responder, err := net.ListenUDP("udp4", &net.UDPAddr{IP: chosenIP})
	require.NoError(t, err)
	receivedZeroHPAI := make(chan bool, 1)
	var responderWg sync.WaitGroup
	t.Cleanup(func() {
		_ = responder.Close()
		responderWg.Wait()
	})
	responderWg.Go(func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := responder.ReadFromUDP(buf)
			if err != nil {
				return
			}
			req, err := driverModel.KnxNetIpMessageParse[driverModel.SearchRequest](context.Background(), buf[:n])
			if err != nil {
				continue
			}
			ep := req.GetHpaiIDiscoveryEndpoint()
			isZero := ep.GetHostProtocolCode() == driverModel.HostProtocolCode_IPV4_UDP &&
				net.IP(ep.GetIpAddress().GetAddr()).IsUnspecified() &&
				ep.GetIpPort() == 0
			select {
			case receivedZeroHPAI <- isZero:
			default:
			}
			if !isZero {
				continue
			}
			resp := buildTestSearchResponse("NAT Gateway", []byte{0, 0, 0, 0}, 0)
			if data, err := resp.Serialize(); err == nil {
				_, _ = responder.WriteToUDP(data, from)
			}
		}
	})

	d := testDiscoverer(t)
	d.discoveryWindow = 500 * time.Millisecond
	d.discoveryAddress = responder.LocalAddr().(*net.UDPAddr)
	t.Cleanup(func() { requireCloseWithin(t, d, closeTimeout) })

	itemCh := make(chan apiModel.PlcDiscoveryItem, 4)
	require.NoError(t, d.Discover(
		t.Context(),
		func(item apiModel.PlcDiscoveryItem) { itemCh <- item },
		options.WithDiscoveryOptionDeviceName(chosenIf),
		options.WithDiscoveryOptionProtocolSpecific("nat-mode", true),
	))

	select {
	case isZero := <-receivedZeroHPAI:
		assert.True(t, isZero, "Discover with nat-mode=true must send 0.0.0.0:0 HPAI")
	case <-time.After(5 * time.Second):
		t.Fatal("no SEARCH_REQUEST received from Discover")
	}

	select {
	case item := <-itemCh:
		assert.Equal(t, "NAT Gateway", item.GetName())
		assert.Equal(t, responder.LocalAddr().String(), item.GetTransportUrl().Host)
		assert.Equal(t, map[string][]string{"nat-mode": {"true"}}, item.GetOptions())
	case <-time.After(5 * time.Second):
		t.Fatal("no SearchResponse callback received from Discover")
	}
}
