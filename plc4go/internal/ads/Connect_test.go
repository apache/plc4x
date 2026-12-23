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
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// A connection that has been set up is connected: IsConnected says so, and Ping asks the device
// instead of failing with "not connected" before it does.
func TestConnect_aConnectionThatIsSetUpIsConnected(t *testing.T) {
	device := &tablelessDevice{}
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance, ok := transportInstance.(*test.TransportInstance)
	require.True(t, ok)
	testTransportInstance.SetWriteInterceptor(device.answer)
	codec := NewMessageCodec(testTransportInstance, _options...)
	t.Cleanup(func() {
		_ = codec.Disconnect()
	})
	connection, err := NewConnection(codec, model.Configuration{
		SourceAmsNetId:              readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1),
		SourceAmsPort:               65534,
		TargetAmsNetId:              readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1),
		TargetAmsPort:               851,
		RequestTimeout:              2 * time.Second,
		SkipSymbolAndDataTypeTables: true,
	}, nil, _options...)
	require.NoError(t, err)
	// As the driver sets it up for production use: Connect waits for the setup to complete.
	connection.driverContext.awaitSetupComplete = true

	require.NoError(t, connection.Connect(t.Context()))

	assert.True(t, connection.IsConnected())
	require.NoError(t, connection.Ping(t.Context()))
	assert.Equal(t, []string{"ReadDeviceInfo", "ReadDeviceInfo"}, device.seen())
}
