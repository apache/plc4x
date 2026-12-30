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

package eip

import (
	"context"
	"encoding/binary"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

const (
	scriptedSessionHandle = uint32(0x42)
	scriptedConnectionId  = uint32(0x1234)
)

// scriptedDevice answers the requests the driver writes with what its answer function returns.
// It sits behind the real message codec (and so the real default codec) on the test transport.
type scriptedDevice struct {
	mu       sync.Mutex
	requests []readWriteModel.EipPacket
	answer   func(index int, request readWriteModel.EipPacket) []readWriteModel.EipPacket
}

func (d *scriptedDevice) intercept(transportInstance *test.TransportInstance, data []byte) {
	rb := utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
	request, err := readWriteModel.EipPacketParseWithBuffer[readWriteModel.EipPacket](context.Background(), rb, false)
	if err != nil {
		return
	}
	d.mu.Lock()
	index := len(d.requests)
	d.requests = append(d.requests, request)
	d.mu.Unlock()
	for _, reply := range d.answer(index, request) {
		transportInstance.FillReadBuffer(serializeLittleEndian(reply))
	}
}

func serializeLittleEndian(packet readWriteModel.EipPacket) []byte {
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := packet.SerializeWithWriteBuffer(context.Background(), wb); err != nil {
		panic(err)
	}
	return wb.GetBytes()
}

// readerBehind builds a Reader and a Writer on the real eip message codec, talking to device over
// the test transport, with the session state a finished handshake leaves behind.
func readerBehind(t *testing.T, device *scriptedDevice, connected bool, requestTimeout time.Duration) (*Reader, *Writer) {
	t.Helper()
	_options := testutils.EnrichOptionsWithOptionsForTesting(t)
	transport := test.NewTransport(_options...)
	transportInstance, err := transport.CreateTransportInstance(url.URL{Scheme: "test"}, nil, _options...)
	require.NoError(t, err)
	testTransportInstance := transportInstance.(*test.TransportInstance)
	testTransportInstance.SetWriteInterceptor(device.intercept)
	codec := NewMessageCodec(testTransportInstance, binary.LittleEndian, _options...)
	require.NoError(t, codec.Connect(t.Context()))
	tm := transactions.NewRequestTransactionManager(1, _options...)
	t.Cleanup(func() {
		_ = tm.Close()
		_ = codec.Disconnect()
	})
	configuration := Configuration{slot: 0, requestTimeout: requestTimeout}
	sessionState := NewSessionState(testutils.ProduceTestingLogger(t), configuration)
	sessionState.sessionHandle = scriptedSessionHandle
	if connected {
		sessionState.useMessageRouter = true
		sessionState.useConnectionManager = true
		sessionState.connectionId = scriptedConnectionId
	} else {
		sessionState.useMessageRouter = true
	}
	return NewReader(codec, tm, configuration, sessionState, _options...),
		NewWriter(codec, tm, configuration, sessionState, _options...)
}

func dintReadResponse(value int32) readWriteModel.CipService {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, uint32(value))
	return readWriteModel.NewCipReadResponse(0, nil, readWriteModel.NewCIPData(readWriteModel.CIPDataTypeCode_DINT, data))
}

func connectedReply(sequenceCount uint16, service readWriteModel.CipService) readWriteModel.EipPacket {
	return readWriteModel.NewSendUnitData(scriptedSessionHandle, 0, []byte(DefaultSenderContext), 0, 0,
		[]readWriteModel.TypeId{
			readWriteModel.NewConnectedAddressItem(scriptedConnectionId),
			readWriteModel.NewConnectedDataItem(sequenceCount, service),
		})
}

func sequenceCountOf(request readWriteModel.EipPacket) uint16 {
	sendUnitData, ok := request.(readWriteModel.SendUnitData)
	if !ok || len(sendUnitData.GetTypeIds()) < 2 {
		return 0
	}
	dataItem, ok := sendUnitData.GetTypeIds()[1].(readWriteModel.ConnectedDataItem)
	if !ok {
		return 0
	}
	return dataItem.GetSequenceCount()
}

func readOneTag(t *testing.T, reader *Reader, address string) apiModel.PlcReadRequestResult {
	t.Helper()
	tag, err := NewTagHandler().ParseTag(address)
	require.NoError(t, err)
	request := spiModel.NewDefaultPlcReadRequest(map[string]apiModel.PlcTag{"value": tag}, []string{"value"}, reader, nil)
	// No deadline of the caller's: the request timeout of the configuration bounds the read.
	select {
	case result := <-reader.Read(t.Context(), request):
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not end")
		return nil
	}
}

// A request that timed out is answered late, while the next request on the connected channel is
// waiting. The late answer carries the sequence count of the request that gave up; the next request
// must not take it as its own answer. On the connected channel every answer echoes the sequence
// count of its request, so the two can be told apart.
func TestConnectedRead_aLateAnswerToAnEarlierRequestIsNotReturnedAsTheValue(t *testing.T) {
	t.Skip("fails until the fix lands: a connected read takes any SendUnitData of the session as its answer, whatever sequence count it echoes")
	var firstSequenceCount uint16
	device := &scriptedDevice{answer: func(index int, request readWriteModel.EipPacket) []readWriteModel.EipPacket {
		switch index {
		case 0:
			// The first read is not answered in time.
			firstSequenceCount = sequenceCountOf(request)
			return nil
		default:
			// The late answer to the first read arrives first, then the answer to this one.
			return []readWriteModel.EipPacket{
				connectedReply(firstSequenceCount, dintReadResponse(111)),
				connectedReply(sequenceCountOf(request), dintReadResponse(222)),
			}
		}
	}}
	reader, _ := readerBehind(t, device, true, 300*time.Millisecond)

	first := readOneTag(t, reader, "%a:DINT")
	require.Error(t, first.GetErr(), "the first read is not answered in time")

	second := readOneTag(t, reader, "%b:DINT")
	require.NoError(t, second.GetErr())
	require.Equal(t, apiModel.PlcResponseCode_OK, second.GetResponse().GetResponseCode("value"))
	assert.Equal(t, int32(222), second.GetResponse().GetValue("value").GetInt32(),
		"the answer to the first read, echoing its sequence count, was returned as the value of the second")
}

// An encapsulation header with an error status says the request failed; the read must not be
// reported as OK because a CIP service follows the header.
func TestUnconnectedRead_anEncapsulationErrorStatusIsNotReportedAsOk(t *testing.T) {
	t.Skip("fails until the fix lands: the read paths never look at the status of the CipRRData header")
	device := &scriptedDevice{answer: func(_ int, _ readWriteModel.EipPacket) []readWriteModel.EipPacket {
		return []readWriteModel.EipPacket{readWriteModel.NewCipRRData(scriptedSessionHandle, 0x64 /* invalid session handle */, []byte(DefaultSenderContext), 0,
			EmptyInterfaceHandle, 0,
			[]readWriteModel.TypeId{
				readWriteModel.NewNullAddressItem(),
				readWriteModel.NewUnConnectedDataItem(dintReadResponse(7)),
			})}
	}}
	reader, _ := readerBehind(t, device, false, time.Second)

	result := readOneTag(t, reader, "%a:DINT")

	if result.GetErr() == nil {
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"),
			"a reply whose encapsulation status is 0x64 was reported as a good read")
	}
}
