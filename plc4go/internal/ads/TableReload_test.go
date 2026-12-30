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

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// versionNotificationHandle is the handle reloadDevice gives the notification of its symbol
// version.
const versionNotificationHandle = 7

// reloadDevice is a TwinCAT 2 device on a test transport: it answers the requests that set up a
// connection and load the tables (the recorded TwinCAT 2 tables), and counts the loads. A
// TwinCAT 2 device keeps the test to the symbol version; the online version is handled alike.
type reloadDevice struct {
	mu            sync.Mutex
	symbolVersion uint8
	loads         int
	subscriptions int
	// Set to make a load fail: its data type table is empty and its symbol table refused.
	failLoads bool
	// Called, outside the device's lock, when a load starts.
	onLoad func(load int)
}

func (d *reloadDevice) answer(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	var response readWriteModel.AmsPacket
	var onLoad func(int)
	load := 0
	d.mu.Lock()
	switch request := packet.GetUserdata().(type) {
	case readWriteModel.AdsReadDeviceInfoRequest:
		response = readWriteModel.NewAdsReadDeviceInfoResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			2, 11, 2623, make([]byte, 16))
	case readWriteModel.AdsReadRequest:
		result, payload := readWriteModel.ReturnCode_OK, []byte(nil)
		switch readWriteModel.ReservedIndexGroups(request.GetIndexGroup()) {
		case readWriteModel.ReservedIndexGroups_ADSIGRP_SYM_VERSION:
			payload = []byte{d.symbolVersion}
		case readWriteModel.ReservedIndexGroups_ADSIGRP_SYMBOL_AND_DATA_TYPE_SIZES:
			d.loads++
			load, onLoad = d.loads, d.onLoad
			payload = twinCat2TableSizes
		case readWriteModel.ReservedIndexGroups_ADSIGRP_DATA_TYPE_TABLE_UPLOAD:
			payload = twinCat2DataTypeTable
			if d.failLoads {
				payload = nil
			}
		case readWriteModel.ReservedIndexGroups_ADSIGRP_SYM_UPLOAD:
			payload = twinCat2SymbolTable
			if d.failLoads {
				result, payload = readWriteModel.ReturnCode_ADSERR_DEVICE_ERROR, nil
			}
		}
		response = readWriteModel.NewAdsReadResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), result, payload)
	case readWriteModel.AdsAddDeviceNotificationRequest:
		d.subscriptions++
		response = readWriteModel.NewAdsAddDeviceNotificationResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			versionNotificationHandle)
	}
	d.mu.Unlock()
	if response == nil {
		return
	}
	if onLoad != nil {
		onLoad(load)
	}
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func (d *reloadDevice) counts() (loads int, subscriptions int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.loads, d.subscriptions
}

func (d *reloadDevice) setFailLoads(fail bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failLoads = fail
}

// reloadConnection is a connection set up against device, with a context that ends once the
// setup is done, as the context of a connect call does.
func reloadConnection(t *testing.T, device *reloadDevice) *Connection {
	t.Helper()
	// At trace level the codec renders every frame it receives as a box, under its lock and before
	// handing the frame on: for the tables' 4.5 kB frame that takes long enough, on a loaded
	// machine or under the race detector, that a load runs past RequestTimeout and the rounds of
	// stopsAfterFiveLoadsInARow past waitForLoads. The last logger option is the one taken.
	_options := append(testutils.EnrichOptionsWithOptionsForTesting(t),
		options.WithCustomLogger(testutils.ProduceTestingLogger(t).Level(zerolog.DebugLevel)))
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
		SourceAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1),
		SourceAmsPort:  65534,
		TargetAmsNetId: readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1),
		TargetAmsPort:  801,
		RequestTimeout: 2 * time.Second,
	}, nil, _options...)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, connection.setupConnection(ctx))
	cancel()
	return connection
}

// reportSymbolVersion delivers a notification of the symbol version as the device sends it.
func reportSymbolVersion(connection *Connection, version uint8) {
	sample := readWriteModel.NewAdsNotificationSample(versionNotificationHandle, 1, []byte{version})
	stamp := readWriteModel.NewAdsStampHeader(0, 1, []readWriteModel.AdsNotificationSample{sample})
	connection.handleIncomingDeviceNotificationRequest(readWriteModel.NewAdsDeviceNotificationRequest(
		readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1), 65534,
		readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1), 801,
		readWriteModel.ReturnCode_OK, 0, 0, 1, []readWriteModel.AdsStampHeader{stamp}))
}

func loadedSymbolVersion(connection *Connection) uint8 {
	connection.versionMutex.Lock()
	defer connection.versionMutex.Unlock()
	return connection.driverContext.symbolVersion
}

func reloadIdle(connection *Connection) bool {
	connection.versionMutex.Lock()
	defer connection.versionMutex.Unlock()
	return !connection.reloading
}

// waitForLoads waits until the device saw loads loads and the connection is done with them.
func waitForLoads(t *testing.T, device *reloadDevice, connection *Connection, loads int) {
	t.Helper()
	require.Eventually(t, func() bool {
		seen, _ := device.counts()
		return seen == loads && reloadIdle(connection)
	}, 10*time.Second, 5*time.Millisecond)
}

// A new symbol version loads the tables once, after the connect call's context ended: the
// version is noted with them, so reporting it again loads nothing, and the versions are
// subscribed to once.
func TestTableReload_aVersionIsLoadedOnce(t *testing.T) {
	device := &reloadDevice{symbolVersion: 1}
	connection := reloadConnection(t, device)
	loads, subscriptions := device.counts()
	require.Equal(t, 1, loads)
	require.Equal(t, 1, subscriptions)

	reportSymbolVersion(connection, 2)
	waitForLoads(t, device, connection, 2)
	assert.Equal(t, uint8(2), loadedSymbolVersion(connection))

	reportSymbolVersion(connection, 2)
	assert.True(t, reloadIdle(connection), "the tables belong to version 2 already")
	loads, subscriptions = device.counts()
	assert.Equal(t, 2, loads)
	assert.Equal(t, 1, subscriptions)
	assert.Len(t, connection.driverContext.symbolTable, 26)
	assert.Len(t, connection.driverContext.dataTypeTable, 12)
}

// A load that fails keeps both tables as they were, the version too, and the next report
// tries again.
func TestTableReload_aFailedLoadKeepsTheTablesAndIsTriedAgain(t *testing.T) {
	device := &reloadDevice{symbolVersion: 1}
	connection := reloadConnection(t, device)

	device.setFailLoads(true)
	reportSymbolVersion(connection, 2)
	waitForLoads(t, device, connection, 2)
	assert.Equal(t, uint8(1), loadedSymbolVersion(connection))
	assert.Len(t, connection.driverContext.symbolTable, 26)
	assert.Len(t, connection.driverContext.dataTypeTable, 12, "the data types belong with the symbols")

	device.setFailLoads(false)
	reportSymbolVersion(connection, 2)
	waitForLoads(t, device, connection, 3)
	assert.Equal(t, uint8(2), loadedSymbolVersion(connection))
}

// A device that changes its program while each load runs is loaded again 5 times in a row,
// then the connection stops loading until the device reports its next change.
func TestTableReload_stopsAfterFiveLoadsInARow(t *testing.T) {
	device := &reloadDevice{symbolVersion: 1}
	connection := reloadConnection(t, device)
	device.mu.Lock()
	device.onLoad = func(load int) {
		// Each load sees a new version reported while it runs.
		reportSymbolVersion(connection, uint8(10+load))
	}
	device.mu.Unlock()

	reportSymbolVersion(connection, 2)
	// The first load is the one of the setup, then 1 for version 2 and 5 rounds.
	waitForLoads(t, device, connection, 1+maxReloadRounds)
	assert.Never(t, func() bool {
		loads, _ := device.counts()
		return loads > 1+maxReloadRounds
	}, 200*time.Millisecond, 10*time.Millisecond)

	device.mu.Lock()
	device.onLoad = nil
	device.mu.Unlock()
	reportSymbolVersion(connection, 100)
	waitForLoads(t, device, connection, 2+maxReloadRounds)
	assert.Equal(t, uint8(100), loadedSymbolVersion(connection))
}
