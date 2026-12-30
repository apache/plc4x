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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiTransports "github.com/apache/plc4x/plc4go/pkg/api/transports"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A read to a device that does not answer ends after apdu-timeout-ms. Without the option the wait was the
// codec's receive timeout of a minute.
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
