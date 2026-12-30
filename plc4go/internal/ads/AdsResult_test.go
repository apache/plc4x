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
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// refusingDevice is a TwinCAT 3 device that answers ReadDeviceInfo and refuses every read and
// write with the ADS result ADSERR_DEVICE_ACCESSDENIED in a response whose AMS error code is 0, as
// a device does that received the request but does not grant it. The read answer still carries
// two bytes.
func refusingDevice(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	var response readWriteModel.AmsPacket
	switch request := packet.GetUserdata().(type) {
	case readWriteModel.AdsReadDeviceInfoRequest:
		response = readWriteModel.NewAdsReadDeviceInfoResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			3, 1, 4026, make([]byte, 16))
	case readWriteModel.AdsReadRequest:
		response = readWriteModel.NewAdsReadResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_ADSERR_DEVICE_ACCESSDENIED,
			[]byte{0x01, 0x02})
	case readWriteModel.AdsWriteRequest:
		response = readWriteModel.NewAdsWriteResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_ADSERR_DEVICE_ACCESSDENIED)
	default:
		return
	}
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func refusingConnection(t *testing.T) *Connection {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance := transportInstance.(*test.TransportInstance)
	testTransportInstance.SetWriteInterceptor(refusingDevice)
	codec := NewMessageCodec(testTransportInstance, _options...)
	require.NoError(t, codec.Connect(t.Context()))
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
	require.NoError(t, connection.setupConnection(t.Context()))
	return connection
}

// A write the device refuses with an ADS result other than OK is not reported as written.
func TestSingleWrite_aRefusedWriteIsNotReportedAsOk(t *testing.T) {
	t.Skip("fails until the fix lands: singleWrite checks the AMS error code, which is always 0 here, and never the ADS result")
	connection := refusingConnection(t)
	// The request is put together by hand: the value handler cannot resolve a direct address
	// without the tables, which is not what this test is about.
	tag, err := NewTagHandlerWithDriverContext(connection.driverContext).ParseTag("0x4020/0:INT")
	require.NoError(t, err)
	request := spiModel.NewDefaultPlcWriteRequest(map[string]apiModel.PlcTag{"value": tag}, []string{"value"},
		map[string]apiValues.PlcValue{"value": spiValues.NewPlcINT(5)}, connection, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	result := <-request.Execute(ctx)

	require.NotNil(t, result)
	if result.GetErr() == nil {
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"),
			"a write refused with ADSERR_DEVICE_ACCESSDENIED was reported as written")
	}
}

// A read the device refuses with an ADS result other than OK is not reported as a good value, also
// when the answer carries bytes.
func TestSingleRead_aRefusedReadIsNotReportedAsOk(t *testing.T) {
	t.Skip("fails until the fix lands: singleRead never checks the ADS result and decodes whatever data the answer carries")
	connection := refusingConnection(t)

	result := readTag(t, connection, "0x4020/0:INT")

	if result.GetErr() == nil {
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"),
			"a read refused with ADSERR_DEVICE_ACCESSDENIED was reported as the value %v", result.GetResponse().GetValue("value"))
	}
}
