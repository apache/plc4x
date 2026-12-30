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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// unreachableTarget is an AMS router that does not know the target: it answers every request with
// the request's invoke id and AMS error 0x7, as a TwinCAT router does for a target net id it has no
// route to.
type unreachableTarget struct {
	mu       sync.Mutex
	requests int
}

func (r *unreachableTarget) answer(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	r.mu.Lock()
	r.requests++
	r.mu.Unlock()
	request := packet.GetUserdata()
	response := readWriteModel.NewAdsErrorResponse(
		request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
		request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
		readWriteModel.ReturnCode_TARGET_HOST_NOT_FOUND, request.GetInvokeId())
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func (r *unreachableTarget) seen() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests
}

func connectionBehindRouter(t *testing.T, router *unreachableTarget) *Connection {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance, ok := transportInstance.(*test.TransportInstance)
	require.True(t, ok)
	testTransportInstance.SetWriteInterceptor(router.answer)
	codec := NewMessageCodec(testTransportInstance, _options...)
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() {
		_ = codec.Disconnect()
	})
	connection, err := NewConnection(codec, model.Configuration{
		SourceAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 2),
		SourceAmsPort:  65534,
		TargetAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1),
		TargetAmsPort:  851,
		RequestTimeout: 3 * time.Second,
	}, nil, _options...)
	require.NoError(t, err)
	return connection
}

// The router's answer to a request it cannot deliver is returned as the AMS error it carries, at
// once, instead of a panic in the response handler and a timeout. Each request kind is covered,
// since each has its own handler.
func TestExecute_anAmsErrorAnswerIsReturnedAsAnError(t *testing.T) {
	router := &unreachableTarget{}
	connection := connectionBehindRouter(t, router)
	ctx := t.Context()

	requests := map[string]func() error{
		"ReadDeviceInfo": func() error { _, err := connection.ExecuteAdsReadDeviceInfoRequest(ctx); return err },
		"Read":           func() error { _, err := connection.ExecuteAdsReadRequest(ctx, 0x4020, 0, 2); return err },
		"Write":          func() error { _, err := connection.ExecuteAdsWriteRequest(ctx, 0x4020, 0, []byte{0, 0}); return err },
		"ReadWrite": func() error {
			_, err := connection.ExecuteAdsReadWriteRequest(ctx, 0xF003, 0, 4, nil, []byte("MAIN.x"))
			return err
		},
		"AddDeviceNotification": func() error {
			_, err := connection.ExecuteAdsAddDeviceNotificationRequest(ctx, 0x4020, 0, 2, readWriteModel.AdsTransMode_ON_CHANGE, 0, 1000)
			return err
		},
		"DeleteDeviceNotification": func() error { _, err := connection.ExecuteAdsDeleteDeviceNotificationRequest(ctx, 1); return err },
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			err := request()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "AMS error TARGET_HOST_NOT_FOUND")
			assert.Less(t, time.Since(start), time.Second, "the answer must not end in the request timeout")
		})
	}
	assert.Equal(t, len(requests), router.seen())
}

func TestReadWithTimeout_anAnswerOfAnotherTypeIsAnError(t *testing.T) {
	answered := make(chan readWriteModel.AmsPacket, 1)
	netId := readWriteModel.NewAmsNetId(127, 0, 0, 1, 1, 1)
	answered <- readWriteModel.NewAdsWriteResponse(netId, 851, netId, 65534, readWriteModel.ReturnCode_OK, 1, readWriteModel.ReturnCode_OK)

	_, err := ReadWithTimeout[readWriteModel.AdsReadResponse](context.Background(), answered, nil, time.Second)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unexpected answer")
}
