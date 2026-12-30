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
	"encoding/binary"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// memoryDevice is a device on a test transport with one memory area, at index group 0x4040 or
// 0x4020, that it reads and writes as a PLC does: a read, a write, a sum read and a sum write
// (ADSIGRP_MULTIPLE_READ/WRITE) of any part of it. It adds every notification asked for, under
// handles counted up from 1, and records where and how many bytes each one watches.
type memoryDevice struct {
	mu            sync.Mutex
	memory        [1024]byte
	notifications []readWriteModel.AdsAddDeviceNotificationRequest
}

func (d *memoryDevice) slice(group, offset, length uint32) ([]byte, bool) {
	if group != 0x4040 && group != 0x4020 {
		return nil, false
	}
	if uint64(offset)+uint64(length) > uint64(len(d.memory)) {
		return nil, false
	}
	return d.memory[offset : offset+length], true
}

func (d *memoryDevice) answer(transportInstance *test.TransportInstance, data []byte) {
	packet, err := readWriteModel.AmsTCPPacketParse(context.Background(), data)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var response readWriteModel.AmsPacket
	switch request := packet.GetUserdata().(type) {
	case readWriteModel.AdsReadRequest:
		result, payload := readWriteModel.ReturnCode_ADSERR_DEVICE_SRVNOTSUPP, []byte(nil)
		if memory, ok := d.slice(request.GetIndexGroup(), request.GetIndexOffset(), request.GetLength()); ok {
			result, payload = readWriteModel.ReturnCode_OK, append([]byte(nil), memory...)
		}
		response = readWriteModel.NewAdsReadResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), result, payload)
	case readWriteModel.AdsWriteRequest:
		result := readWriteModel.ReturnCode_ADSERR_DEVICE_SRVNOTSUPP
		if memory, ok := d.slice(request.GetIndexGroup(), request.GetIndexOffset(), uint32(len(request.GetData()))); ok {
			copy(memory, request.GetData())
			result = readWriteModel.ReturnCode_OK
		}
		response = readWriteModel.NewAdsWriteResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), result)
	case readWriteModel.AdsReadWriteRequest:
		var codes, payload []byte
		input := request.GetData()
		for _, item := range request.GetItems() {
			code := uint32(readWriteModel.ReturnCode_OK)
			switch item := item.(type) {
			case readWriteModel.AdsMultiRequestItemRead:
				memory, ok := d.slice(item.GetItemIndexGroup(), item.GetItemIndexOffset(), item.GetItemReadLength())
				if !ok {
					code = uint32(readWriteModel.ReturnCode_ADSERR_DEVICE_SRVNOTSUPP)
					memory = make([]byte, item.GetItemReadLength())
				}
				payload = append(payload, memory...)
			case readWriteModel.AdsMultiRequestItemWrite:
				length := item.GetItemWriteLength()
				memory, ok := d.slice(item.GetItemIndexGroup(), item.GetItemIndexOffset(), length)
				if ok && uint32(len(input)) >= length {
					copy(memory, input[:length])
				} else {
					code = uint32(readWriteModel.ReturnCode_ADSERR_DEVICE_SRVNOTSUPP)
				}
				input = input[min(uint32(len(input)), length):]
			}
			codes = binary.LittleEndian.AppendUint32(codes, code)
		}
		response = readWriteModel.NewAdsReadWriteResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			append(codes, payload...))
	case readWriteModel.AdsAddDeviceNotificationRequest:
		d.notifications = append(d.notifications, request)
		response = readWriteModel.NewAdsAddDeviceNotificationResponse(
			request.GetSourceAmsNetId(), request.GetSourceAmsPort(),
			request.GetTargetAmsNetId(), request.GetTargetAmsPort(),
			readWriteModel.ReturnCode_OK, request.GetInvokeId(), readWriteModel.ReturnCode_OK,
			uint32(len(d.notifications)))
	default:
		return
	}
	frame, err := readWriteModel.NewAmsTCPPacket(response).Serialize()
	if err != nil {
		return
	}
	transportInstance.FillReadBuffer(frame)
}

func (d *memoryDevice) put(offset uint32, data ...byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	copy(d.memory[offset:], data)
}

func (d *memoryDevice) get(offset, length uint32) []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]byte(nil), d.memory[offset:offset+length]...)
}

func (d *memoryDevice) added() []readWriteModel.AdsAddDeviceNotificationRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]readWriteModel.AdsAddDeviceNotificationRequest(nil), d.notifications...)
}

// notify hands the connection a notification of what the device's memory holds where the
// notification with the given handle watches, as the device sends it when the value changes.
func (d *memoryDevice) notify(t *testing.T, connection *Connection, handle uint32) {
	t.Helper()
	added := d.added()
	require.GreaterOrEqual(t, len(added), int(handle))
	request := added[handle-1]
	data := d.get(request.GetIndexOffset(), request.GetLength())
	sample := readWriteModel.NewAdsNotificationSample(handle, uint32(len(data)), data)
	stamp := readWriteModel.NewAdsStampHeader(0, 1, []readWriteModel.AdsNotificationSample{sample})
	connection.handleIncomingDeviceNotificationRequest(readWriteModel.NewAdsDeviceNotificationRequest(
		readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1), 65534,
		readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1), 851,
		readWriteModel.ReturnCode_OK, 0, 0, 1, []readWriteModel.AdsStampHeader{stamp}))
}

// connectionWithMemoryDevice is a connection to device whose tables are the given ones, as if it
// had uploaded them; without tables it is one with load-symbol-and-data-type-tables=false.
func connectionWithMemoryDevice(t *testing.T, device *memoryDevice, tables *DriverContext) *Connection {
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
		SkipSymbolAndDataTypeTables: tables == nil,
	}, nil, _options...)
	require.NoError(t, err)
	if tables != nil {
		connection.driverContext.isTwinCat2 = tables.isTwinCat2
		connection.driverContext.setTables(tables.dataTypeTable, tables.symbolTable)
	}
	return connection
}

// subscribeTo subscribes to one address on change and returns its handle with every value
// notified to it.
func subscribeTo(t *testing.T, connection *Connection, address string) (apiModel.PlcSubscriptionRequestResult, <-chan apiValues.PlcValue) {
	t.Helper()
	tag, err := connection.GetPlcTagHandler().ParseTag(address)
	require.NoError(t, err)
	request := spiModel.NewDefaultPlcSubscriptionRequest(connection, []string{"value"},
		map[string]apiModel.PlcSubscriptionTag{"value": tag.(apiModel.PlcSubscriptionTag)},
		map[string]apiModel.PlcSubscriptionType{"value": apiModel.SubscriptionChangeOfState},
		map[string]time.Duration{"value": time.Second},
		map[string][]apiModel.PlcSubscriptionEventConsumer{"value": nil})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := <-connection.Subscribe(ctx, request)
	require.NotNil(t, result)
	values := make(chan apiValues.PlcValue, 8)
	if result.GetErr() == nil {
		handle, err := result.GetResponse().GetSubscriptionHandle("value")
		require.NoError(t, err)
		handle.Register(func(event apiModel.PlcSubscriptionEvent) {
			values <- event.GetValue("value")
		})
	}
	return result, values
}

// executeRead reads the given addresses, named by themselves.
func executeRead(t *testing.T, connection *Connection, addresses ...string) apiModel.PlcReadResponse {
	t.Helper()
	builder := connection.ReadRequestBuilder()
	for _, address := range addresses {
		builder.AddTagAddress(address, address)
	}
	request, err := builder.Build()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := <-request.Execute(ctx)
	require.NotNil(t, result)
	require.NoError(t, result.GetErr())
	return result.GetResponse()
}

// executeWrite writes the given value to an address.
func executeWrite(t *testing.T, connection *Connection, address string, value any) apiModel.PlcWriteRequestResult {
	t.Helper()
	request, err := connection.WriteRequestBuilder().AddTagAddress("value", address, value).Build()
	if err != nil {
		return spiModel.NewDefaultPlcWriteRequestResult(nil, nil, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := <-request.Execute(ctx)
	require.NotNil(t, result)
	return result
}
