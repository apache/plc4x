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

// silentConnection is a connection to a device that receives every request and answers none, and
// the codec under it. seen gets a value for each request the device receives.
func silentConnection(t *testing.T, seen chan<- struct{}) (*Connection, *MessageCodec) {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance, ok := transportInstance.(*test.TransportInstance)
	require.True(t, ok)
	testTransportInstance.SetWriteInterceptor(func(_ *test.TransportInstance, _ []byte) {
		select {
		case seen <- struct{}{}:
		default:
		}
	})
	codec := NewMessageCodec(testTransportInstance, _options...)
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() {
		_ = codec.Disconnect()
	})
	connection, err := NewConnection(codec, model.Configuration{
		SourceAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1),
		SourceAmsPort:  65534,
		TargetAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1),
		TargetAmsPort:  851,
		RequestTimeout: 4 * time.Second,
	}, nil, _options...)
	require.NoError(t, err)
	return connection, codec
}

// A request still waiting for its answer when the connection goes away fails at once with the
// codec's error, instead of waiting for the request timeout. Each request kind is covered, since
// each has its own error handler.
func TestExecute_aRequestWaitingWhenTheConnectionClosesFailsAtOnce(t *testing.T) {
	requests := map[string]func(ctx context.Context, connection *Connection) error{
		"ReadDeviceInfo": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsReadDeviceInfoRequest(ctx)
			return err
		},
		"Read": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsReadRequest(ctx, 0x4020, 0, 2)
			return err
		},
		"Write": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsWriteRequest(ctx, 0x4020, 0, []byte{0, 0})
			return err
		},
		"ReadWrite": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsReadWriteRequest(ctx, 0xF003, 0, 4, nil, []byte("MAIN.x"))
			return err
		},
		"AddDeviceNotification": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsAddDeviceNotificationRequest(ctx, 0x4020, 0, 2, readWriteModel.AdsTransMode_ON_CHANGE, 0, 1000)
			return err
		},
		"DeleteDeviceNotification": func(ctx context.Context, c *Connection) error {
			_, err := c.ExecuteAdsDeleteDeviceNotificationRequest(ctx, 1)
			return err
		},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			seen := make(chan struct{}, 1)
			connection, codec := silentConnection(t, seen)

			result := make(chan error, 1)
			go func() {
				result <- request(t.Context(), connection)
			}()
			select {
			case <-seen:
			case <-time.After(2 * time.Second):
				require.FailNow(t, "the request did not reach the device")
			}

			start := time.Now()
			require.NoError(t, codec.Disconnect())
			select {
			case err := <-result:
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "timeout")
				assert.Less(t, time.Since(start), time.Second, "the request must not wait for its timeout")
			case <-time.After(6 * time.Second):
				require.FailNow(t, "the request did not return")
			}
		})
	}
}
