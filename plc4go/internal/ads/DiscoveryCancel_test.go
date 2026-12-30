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

package ads

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

func hasNonLoopbackIPv4(t *testing.T) bool {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() {
			return true
		}
	}
	return false
}

// A discovery whose context ends returns soon after, and closes the sockets it listens on: its
// receive workers end, so closing the discoverer does not wait for them forever.
func TestDiscover_aCanceledDiscoveryReleasesItsSocketsAndWorkers(t *testing.T) {
	t.Skip("fails until the fix lands: Discover sleeps 10 s regardless of the context, and its deferred cleanup skips closing the sockets once the context ended, so the receive workers block in ReadFromUDP and Close waits forever")
	if !hasNonLoopbackIPv4(t) {
		t.Skip("needs a network interface with an IPv4 address that is not loopback")
	}
	discoverer := NewDiscoverer(testutils.EnrichOptionsWithOptionsForTesting(t)...)
	ctx, cancel := context.WithCancel(t.Context())
	discovered := make(chan error, 1)
	go func() {
		discovered <- discoverer.Discover(ctx, func(apiModel.PlcDiscoveryItem) {})
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case <-discovered:
	case <-time.After(3 * time.Second):
		assert.Fail(t, "Discover did not return within 3 s of its context ending")
		<-discovered
	}

	closed := make(chan struct{})
	go func() {
		_ = discoverer.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		assert.Fail(t, "Close is still waiting for the receive workers of the canceled discovery")
	}
}
