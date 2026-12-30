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

package s7

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// The caller gives up on a connect while the PLC has not answered the connection setup yet. The
// connect has to end soon after its context did, and a connect that fails hands back no connection,
// so it has to close what it opened. The setup waited for its own timeout (twice read-timeout-ms,
// 20 s here) instead of the context. Today the transport does get closed, but only because the
// setup ends in that timeout: closeAfterSetupTimeout closes the connection for a timeout and for
// nothing else, so a connect that ends on its cancelled context (or on any other failure, a send
// that fails, say) leaves the transport open and the codec's workers running, with nobody holding
// the connection that could close them. Both halves are checked here.
func TestConnect_aCancelledConnectEndsSoonAndClosesTheTransport(t *testing.T) {
	t.Skip("fails until the fix lands: the setup ignores a cancelled context, and only a timeout closes the connection of a failed setup")
	_options := []options.WithOption{options.WithCustomLogger(zerolog.Nop())}
	transport := test.NewTransport(_options...)
	transportInstance := test.NewTransportInstance(transport, _options...)
	transportInstance.SetWriteInterceptor(func(*test.TransportInstance, []byte) {}) // a PLC that does not answer
	transportUrl := url.URL{Scheme: "test", Host: t.Name()}
	require.NoError(t, transport.AddPreregisteredInstances(transportUrl, transportInstance))
	driver := NewDriver(_options...)

	ctx, cancel := context.WithCancel(t.Context())
	connected := make(chan error, 1)
	go func() {
		connection, err := driver.GetConnection(ctx, transportUrl, map[string]transports.Transport{"test": transport},
			map[string][]string{"controller-type": {"S7_1200"}, "read-timeout-ms": {"10000"}})
		if connection != nil {
			_ = connection.Close()
		}
		connected <- err
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case err := <-connected:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the connect did not end after its context was cancelled (the setup waits up to 20 s)")
	}
	assert.Eventually(t, func() bool { return !transportInstance.IsConnected() }, 3*time.Second, 10*time.Millisecond,
		"the transport of the failed connect is still open")
}
