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
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// tablelessDevice is a TwinCAT 3 device on a test transport that answers ReadDeviceInfo, and
// every Read with the bytes 01 02, and records the requests it was sent. Anything else - the
// requests that load the tables - goes unanswered.
type tablelessDevice struct {
	mu       sync.Mutex
	requests []string
}

func (d *tablelessDevice) answer(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var response readWriteModel.AmsPacket
	switch request := packet.GetUserdata().(type) {
	case readWriteModel.AdsReadDeviceInfoRequest:
		d.requests = append(d.requests, "ReadDeviceInfo")
		deviceName := make([]byte, 16)
		copy(deviceName, "Plc30 App")
		response = readWriteModel.NewAdsReadDeviceInfoResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			3, 1, 4026, deviceName)
	case readWriteModel.AdsReadRequest:
		d.requests = append(d.requests, "Read")
		response = readWriteModel.NewAdsReadResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			[]byte{0x01, 0x02})
	default:
		d.requests = append(d.requests, "other")
		return
	}
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func (d *tablelessDevice) seen() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.requests...)
}

// tablelessConnection is a connection set up with load-symbol-and-data-type-tables=false
// against device.
func tablelessConnection(t *testing.T, device *tablelessDevice) *Connection {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance, ok := transportInstance.(*test.TransportInstance)
	require.True(t, ok)
	testTransportInstance.SetWriteInterceptor(device.answer)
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

func readTag(t *testing.T, connection *Connection, address string) apiModel.PlcReadRequestResult {
	t.Helper()
	request, err := connection.ReadRequestBuilder().AddTagAddress("value", address).Build()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := <-request.Execute(ctx)
	require.NotNil(t, result)
	return result
}

// Without the tables, connecting asks the device for its version and nothing else: no symbol
// version, no table upload, no notifications to watch for program changes.
func TestWithoutTables_connectingOnlyReadsTheDeviceInfo(t *testing.T) {
	device := &tablelessDevice{}
	connection := tablelessConnection(t, device)

	assert.Equal(t, []string{"ReadDeviceInfo"}, device.seen())
	assert.False(t, connection.driverContext.isTwinCat2)
	assert.Equal(t, "3.1.4026", connection.driverContext.adsVersion)
}

// A direct address works on TwinCAT 3 too: the primitive it names is synthesized, as it is on
// TwinCAT 2, because there is no table to find it in.
func TestWithoutTables_aDirectAddressIsRead(t *testing.T) {
	device := &tablelessDevice{}
	connection := tablelessConnection(t, device)

	result := readTag(t, connection, "0x4020/0:INT")

	require.NoError(t, result.GetErr())
	require.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"))
	assert.Equal(t, int16(0x0201), result.GetResponse().GetValue("value").GetInt16())
	assert.Equal(t, []string{"ReadDeviceInfo", "Read"}, device.seen())
}

// A symbolic address is refused with an error that names the option, and nothing is sent.
func TestWithoutTables_aSymbolicAddressIsRefusedWithAClearError(t *testing.T) {
	device := &tablelessDevice{}
	connection := tablelessConnection(t, device)

	result := readTag(t, connection, "MAIN.counter")

	require.ErrorIs(t, result.GetErr(), errSymbolTableNotLoaded)
	assert.Contains(t, result.GetErr().Error(), "load-symbol-and-data-type-tables=false")
	assert.Equal(t, []string{"ReadDeviceInfo"}, device.seen())
}

// Subscriptions and values resolve symbolic addresses through the driver context; they are
// refused the same way.
func TestWithoutTables_symbolicResolutionInTheDriverContextIsRefused(t *testing.T) {
	driverContext := &DriverContext{skipSymbolAndDataTypeTables: true}

	_, err := driverContext.getDirectTagForSymbolTag(model.SymbolicPlcTag{SymbolicAddress: "MAIN.counter"})

	require.ErrorIs(t, err, errSymbolTableNotLoaded)
	assert.Contains(t, err.Error(), "MAIN.counter")
	assert.Contains(t, err.Error(), "load-symbol-and-data-type-tables=false")
}

func TestWithoutTables_browsingIsUnsupported(t *testing.T) {
	device := &tablelessDevice{}
	connection := tablelessConnection(t, device)

	code, items := connection.BrowseQuery(t.Context(), nil, "all", nil)

	assert.Equal(t, apiModel.PlcResponseCode_UNSUPPORTED, code)
	assert.Empty(t, items)
}

// With the tables loaded, a TwinCAT 3 primitive comes from the uploaded table and nothing is
// synthesized; that stays as it was.
func TestLookupDataType_synthesizesOnTwinCAT3OnlyWithoutTables(t *testing.T) {
	withTables := &DriverContext{}
	_, ok := withTables.lookupDataType("INT")
	assert.False(t, ok)

	withoutTables := &DriverContext{skipSymbolAndDataTypeTables: true}
	entry, ok := withoutTables.lookupDataType("INT")
	require.True(t, ok)
	assert.Equal(t, uint32(2), entry.GetSize())
}
