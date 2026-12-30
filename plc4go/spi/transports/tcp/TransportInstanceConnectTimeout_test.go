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

package tcp

import (
	"context"
	"errors"
	"net"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
)

// unansweredLoopbackAddress returns a loopback address whose connection attempts go unanswered: a
// listening socket with the smallest backlog whose accept queue is already full, so the kernel
// drops further SYNs the way a device that is switched off, or a firewall, does.
func unansweredLoopbackAddress(t *testing.T) *net.TCPAddr {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("needs the linux behaviour of a full accept queue")
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = syscall.Close(fd) })
	require.NoError(t, syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}))
	require.NoError(t, syscall.Listen(fd, 0))
	sockaddr, err := syscall.Getsockname(fd)
	require.NoError(t, err)
	address := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: sockaddr.(*syscall.SockaddrInet4).Port}
	// Fill the accept queue until a connection attempt goes unanswered.
	for range 8 {
		conn, err := net.DialTimeout("tcp", address.String(), 200*time.Millisecond)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return address
			}
			require.NoError(t, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
	}
	t.Skip("the loopback listener answers every connection attempt here")
	return nil
}

// tcp.connect-timeout-ms (ConnectTimeout, 1000 ms by default) bounds the connect to a device that
// does not answer. The dial ignored it and waited for the caller's context alone, so a connect with
// a context without deadline waited for the operating system to give up on its SYN retries (about
// two minutes on Linux).
func TestTransportInstance_ConnectGivesUpAfterTheConnectTimeout(t *testing.T) {
	t.Skip("fails until the fix lands: the dial ignores tcp.connect-timeout-ms")
	address := unansweredLoopbackAddress(t)
	transportInstance := NewTcpTransportInstance(address, 300, nil, options.WithCustomLogger(zerolog.Nop()))

	connected := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { connected <- transportInstance.Connect(ctx) }()
	select {
	case err := <-connected:
		require.Error(t, err, "nothing answered the connection attempt")
	case <-time.After(5 * time.Second):
		cancel()
		<-connected
		t.Fatal("the connect did not give up after its connect timeout of 300 ms")
	}
}
