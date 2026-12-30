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
	"net/url"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// When the driver is told not to await the setup (the driver testsuite), Connect returns while the
// setup still runs, and AwaitSetupComplete waits for it and reports how it ended: here the PLC
// never answers the COTP connection request.
func TestConnection_awaitSetupCompleteReturnsTheErrorOfTheSetup(t *testing.T) {
	// No spi/testutils here: it turns on colored output for the whole process, which breaks the
	// byte-exact renderings TestS7MessageBytes compares outside CI.
	_options := []options.WithOption{options.WithCustomLogger(zerolog.Nop())}
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	codec := NewMessageCodec(transportInstance, _options...)
	t.Cleanup(func() {
		_ = codec.Disconnect()
	})
	driverContext := DriverContext{ReadTimeout: 50 * time.Millisecond}
	connection := NewConnection(codec, Configuration{}, driverContext, NewTagHandler(), map[string][]string{}, _options...)

	require.NoError(t, connection.Connect(t.Context()))

	err = connection.AwaitSetupComplete(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "COTP")
}
