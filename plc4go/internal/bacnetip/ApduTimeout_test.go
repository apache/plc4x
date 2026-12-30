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

package bacnetip

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiTransports "github.com/apache/plc4x/plc4go/pkg/api/transports"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A read to a device that does not answer ends after apdu-timeout-ms (and its retries). Without the option the
// wait was the codec's receive timeout of a minute.
func TestRead_endsAfterTheApduTimeout(t *testing.T) {
	log := testutils.ProduceTestingLogger(t)
	silentDevice, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = silentDevice.Close() })

	dm := plc4go.NewPlcDriverManager(options.WithCustomLogger(log))
	dm.RegisterDriver(NewDriver(options.WithCustomLogger(log)))
	apiTransports.RegisterUdpTransport(dm)
	connStr := fmt.Sprintf("bacnet-ip:udp://127.0.0.1:%d?udp.local-port=0&apdu-timeout-ms=200",
		silentDevice.LocalAddr().(*net.UDPAddr).Port)
	connectCtx, cancelConnect := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancelConnect)
	conn, err := dm.GetConnection(connectCtx, connStr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	readRequest, err := conn.ReadRequestBuilder().AddTagAddress("pv", "ANALOG_INPUT,1/PRESENT_VALUE").Build()
	require.NoError(t, err)
	started := time.Now()
	select {
	case result := <-readRequest.Execute(t.Context()):
		assert.Error(t, result.GetErr())
		assert.Less(t, time.Since(started), 5*time.Second)
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited past apdu-timeout-ms for an answer")
	}
}

// The driver binds the UDP port the transport's option udp.local-port names.
func TestGetConnection_bindsTheLocalPortOfTheUdpTransport(t *testing.T) {
	log := testutils.ProduceTestingLogger(t)
	device := startFakeBacnetDevice(t, log)
	t.Cleanup(device.stop)
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	localPort := probe.LocalAddr().(*net.UDPAddr).Port
	require.NoError(t, probe.Close())

	dm := plc4go.NewPlcDriverManager(options.WithCustomLogger(log))
	dm.RegisterDriver(NewDriver(options.WithCustomLogger(log)))
	apiTransports.RegisterUdpTransport(dm)
	connStr := fmt.Sprintf("bacnet-ip:udp://127.0.0.1:%d?udp.local-port=%d&apdu-timeout-ms=3000", device.port(), localPort)
	connectCtx, cancelConnect := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancelConnect)
	conn, err := dm.GetConnection(connectCtx, connStr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	_, _, ok := readPresentValue(t, conn)
	require.True(t, ok, "read did not complete")
	device.mu.Lock()
	defer device.mu.Unlock()
	require.NotNil(t, device.lastSrc)
	assert.Equal(t, localPort, device.lastSrc.Port)
}

// segmentation-supported decides whether the confirmed requests accept a segmented answer: a client that
// does not receive segments must not ask for them.
func TestRead_declaresWhetherItAcceptsASegmentedAnswer(t *testing.T) {
	for segmentation, accepts := range map[string]bool{
		"segmented-both":     true,
		"segmented-receive":  true,
		"segmented-transmit": false,
		"no-segmentation":    false,
	} {
		t.Run(segmentation, func(t *testing.T) {
			log := testutils.ProduceTestingLogger(t)
			device := startFakeBacnetDevice(t, log)
			t.Cleanup(device.stop)

			dm := plc4go.NewPlcDriverManager(options.WithCustomLogger(log))
			dm.RegisterDriver(NewDriver(options.WithCustomLogger(log)))
			apiTransports.RegisterUdpTransport(dm)
			connStr := fmt.Sprintf("bacnet-ip:udp://127.0.0.1:%d?udp.local-port=0&apdu-timeout-ms=3000&segmentation-supported=%s",
				device.port(), segmentation)
			connectCtx, cancelConnect := context.WithTimeout(t.Context(), 10*time.Second)
			t.Cleanup(cancelConnect)
			conn, err := dm.GetConnection(connectCtx, connStr)
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })

			_, _, ok := readPresentValue(t, conn)
			require.True(t, ok, "read did not complete")
			device.mu.Lock()
			defer device.mu.Unlock()
			assert.Equal(t, accepts, device.lastAcceptsSegmentedResponse)
		})
	}
}

// An unsegmented confirmed request is resent up to apdu-retries times when apdu-timeout-ms runs out:
// a silent device sees retries+1 copies before the request fails, a device that answers the second copy
// succeeds, and a request whose caller context ended or whose send failed is not resent.
func TestRead_retriesUnsegmentedConfirmedRequest(t *testing.T) {
	t.Run("silent device sees retries+1 copies and fails", func(t *testing.T) {
		log := testutils.ProduceTestingLogger(t)
		udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		require.NoError(t, err)
		device := &fakeBacnetDevice{conn: udpConn, log: log, ctx: t.Context()}
		var copies atomic.Int64
		device.wg.Go(func() {
			buf := make([]byte, 4096)
			for {
				n, _, err := udpConn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if _, ok := device.extractInvokeId(append([]byte(nil), buf[:n]...)); ok {
					copies.Add(1)
				}
			}
		})
		t.Cleanup(device.stop)

		conn := connectFakeDevice(t, log, device, map[string][]string{
			"apdu-timeout-ms": {"150"},
			"apdu-retries":    {"2"},
		})
		t.Cleanup(func() { _ = conn.Close() })

		readRequest, err := conn.ReadRequestBuilder().AddTagAddress("pv", "ANALOG_INPUT,1/PRESENT_VALUE").Build()
		require.NoError(t, err)
		select {
		case result := <-readRequest.Execute(t.Context()):
			assert.Error(t, result.GetErr())
		case <-time.After(10 * time.Second):
			t.Fatal("the read did not finish after apdu-retries")
		}
		assert.Equal(t, int64(3), copies.Load(), "a silent device must see retries+1 copies")
	})

	t.Run("device answering the second copy succeeds", func(t *testing.T) {
		log := testutils.ProduceTestingLogger(t)
		udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		require.NoError(t, err)
		device := &fakeBacnetDevice{conn: udpConn, log: log, ctx: t.Context()}
		var copies atomic.Int64
		device.wg.Go(func() {
			buf := make([]byte, 4096)
			for {
				n, src, err := udpConn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				invokeId, ok := device.extractInvokeId(append([]byte(nil), buf[:n]...))
				if !ok {
					continue
				}
				if copies.Add(1) < 2 {
					continue
				}
				theBytes, err := device.buildReadPropertyAck(invokeId).Serialize()
				if err != nil {
					continue
				}
				_, _ = udpConn.WriteToUDP(theBytes, src)
			}
		})
		t.Cleanup(device.stop)

		conn := connectFakeDevice(t, log, device, map[string][]string{
			"apdu-timeout-ms": {"150"},
			"apdu-retries":    {"2"},
		})
		t.Cleanup(func() { _ = conn.Close() })

		code, val, ok := readPresentValue(t, conn)
		require.True(t, ok, "the read must succeed on the second copy")
		assert.Equal(t, apiModel.PlcResponseCode_OK, code)
		assert.InDelta(t, 23.5, val, 0.001)
		assert.Equal(t, int64(2), copies.Load())
	})

	t.Run("canceled caller context is not resent", func(t *testing.T) {
		log := testutils.ProduceTestingLogger(t)
		udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		require.NoError(t, err)
		device := &fakeBacnetDevice{conn: udpConn, log: log, ctx: t.Context()}
		var copies atomic.Int64
		firstSeen := make(chan struct{}, 1)
		device.wg.Go(func() {
			buf := make([]byte, 4096)
			for {
				n, _, err := udpConn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if _, ok := device.extractInvokeId(append([]byte(nil), buf[:n]...)); ok {
					if copies.Add(1) == 1 {
						select {
						case firstSeen <- struct{}{}:
						default:
						}
					}
				}
			}
		})
		t.Cleanup(device.stop)

		conn := connectFakeDevice(t, log, device, map[string][]string{
			"apdu-timeout-ms": {"500"},
			"apdu-retries":    {"3"},
		})
		t.Cleanup(func() { _ = conn.Close() })

		readRequest, err := conn.ReadRequestBuilder().AddTagAddress("pv", "ANALOG_INPUT,1/PRESENT_VALUE").Build()
		require.NoError(t, err)
		reqCtx, cancel := context.WithCancel(t.Context())
		resultCh := readRequest.Execute(reqCtx)
		select {
		case <-firstSeen:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("device never received the initial request")
		}
		cancel()
		select {
		case result := <-resultCh:
			assert.Error(t, result.GetErr())
		case <-time.After(5 * time.Second):
			t.Fatal("canceled read did not return")
		}
		assert.Equal(t, int64(1), copies.Load(), "a canceled request must not be resent")
	})

	t.Run("failed send is not resent", func(t *testing.T) {
		codec := newCaptureCodec(errors.New("send failed"))
		cfg := createDefaultConfiguration()
		cfg.ApduRetries = 3
		err := sendConfirmedWithRetries(t.Context(), codec, "read", nil, NewDriverContext(cfg),
			nil,
			func(spi.Message) error { return nil },
			func(error) error { return nil },
		)
		require.Error(t, err)
		h := <-codec.handlers
		require.NoError(t, h.handleError(errors.New("timeout")))
		assert.Empty(t, codec.handlers, "a request whose send failed must not be resent")
	})
}
