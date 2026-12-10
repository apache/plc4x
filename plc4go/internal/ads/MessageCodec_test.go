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
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// A device that closes the connection - a TwinCAT 2 runtime with no AMS connection left does so
// right after accepting it - ends the receive with a fatal error. Reading the closed connection
// again only returns io.EOF again; before, the codec did exactly that, many times a second.
func TestReceive_aConnectionThePeerClosedIsFatal(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = listener.Close()
	})
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		if conn, err := listener.Accept(); err == nil {
			_ = conn.Close()
		}
	}()

	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transportInstance, err := tcp.NewTransport(_options...).CreateTransportInstance(
		url.URL{Scheme: "tcp", Host: listener.Addr().String()}, nil, _options...)
	require.NoError(t, err)
	require.NoError(t, transportInstance.Connect(t.Context()))
	t.Cleanup(func() {
		_ = transportInstance.Close()
	})
	<-closed

	codec := NewMessageCodec(transportInstance, _options...)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	message, err := codec.Receive(ctx)

	assert.Nil(t, message)
	require.Error(t, err, "the peer has gone, so the receive must not come back empty-handed and be tried again")
	transportError, ok := transports.AsTransportError(err)
	require.True(t, ok, "the error carries its classification")
	assert.Equal(t, transports.TransportErrorFatal, transportError.Kind())
}
