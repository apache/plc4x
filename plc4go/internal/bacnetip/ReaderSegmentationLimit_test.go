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

package bacnetip

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// segmentPeerCodec stands in for the message codec of a connection to a peer
// that answers a read with a segmented ComplexAck. It records what the reader
// sends and hands each segment expectation back to the test, which plays the
// peer.
type segmentPeerCodec struct {
	requests     chan spi.Message
	responses    chan spi.HandleMessage
	expectations chan spi.HandleMessage
	sent         chan spi.Message
}

func newSegmentPeerCodec() *segmentPeerCodec {
	return &segmentPeerCodec{
		requests:     make(chan spi.Message, 1),
		responses:    make(chan spi.HandleMessage, 1),
		expectations: make(chan spi.HandleMessage, 1),
		sent:         make(chan spi.Message, 512),
	}
}

func (c *segmentPeerCodec) Connect(context.Context) error { return nil }
func (c *segmentPeerCodec) Disconnect() error             { return nil }
func (c *segmentPeerCodec) IsRunning() bool               { return true }
func (c *segmentPeerCodec) Send(_ context.Context, _ string, message spi.Message) error {
	c.sent <- message
	return nil
}
func (c *segmentPeerCodec) Expect(_ context.Context, _ string, _ spi.AcceptsMessage, handleMessage spi.HandleMessage, _ spi.HandleError) {
	c.expectations <- handleMessage
}
func (c *segmentPeerCodec) SendRequest(_ context.Context, _ string, message spi.Message, _ spi.AcceptsMessage, handleMessage spi.HandleMessage, _ spi.HandleError) error {
	c.requests <- message
	c.responses <- handleMessage
	return nil
}
func (c *segmentPeerCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return nil }

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func apduOf(t *testing.T, message spi.Message) readWriteModel.APDU {
	t.Helper()
	apdu, ok := apduFromMessage(message)
	require.True(t, ok, "message %T carries no APDU", message)
	return apdu
}

// A peer that never stops sending segments with MoreFollows set is cut off at
// the segment count the read request advertised: the read fails, the peer gets
// an Abort, and nothing past the limit is buffered.
func TestReader_segmentedResponseBeyondAdvertisedSegmentsIsAborted(t *testing.T) {
	configuration := createDefaultConfiguration()
	configuration.MaxSegmentsAccepted = 4
	codec := newSegmentPeerCodec()
	tm := transactions.NewRequestTransactionManager(1)
	reader := NewReader(&InvokeIdGenerator{}, codec, tm, NewDriverContext(configuration), nil)

	objType := readWriteModel.BACnetObjectType_ANALOG_INPUT
	propId := readWriteModel.BACnetPropertyIdentifier_PRESENT_VALUE
	tag := plcTag{
		ObjectId:   objectId{ObjectIdType: &objType, ObjectIdInstance: 1},
		Properties: []property{{PropertyIdentifier: &propId}},
	}
	request := spiModel.NewDefaultPlcReadRequest(
		map[string]apiModel.PlcTag{"tag": tag}, []string{"tag"}, reader, nil)

	results := reader.Read(testutils.TestContext(t), request)

	confirmedRequest, ok := apduOf(t, receive(t, codec.requests, "the read request")).(readWriteModel.APDUConfirmedRequest)
	require.True(t, ok)
	assert.Equal(t, readWriteModel.MaxSegmentsAccepted_NUM_SEGMENTS_04, confirmedRequest.GetMaxSegmentsAccepted(),
		"the read request advertises the configured segment limit")
	assert.Equal(t, readWriteModel.MaxApduLengthAccepted_NUM_OCTETS_1476, confirmedRequest.GetMaxApduLengthAccepted())
	invokeId := confirmedRequest.GetInvokeId()

	segment := func(seq uint8) spi.Message {
		return wrapAPDU(readWriteModel.NewAPDUComplexAck(true, true, invokeId, &seq, nil, nil, nil, make([]byte, 1000)), false, nil)
	}

	handleFirst := receive(t, codec.responses, "the response handler")
	require.NoError(t, handleFirst(segment(0)))
	for seq := uint8(1); seq <= 4; seq++ {
		handleNext := receive(t, codec.expectations, "the next segment expectation")
		require.NoError(t, handleNext(segment(seq)))
	}

	result := receive(t, results, "the read result")
	require.ErrorIs(t, result.GetErr(), errSegmentLimitExceeded)

	var abort readWriteModel.APDUAbort
	acks := 0
	for len(codec.sent) > 0 {
		switch apdu := apduOf(t, <-codec.sent).(type) {
		case readWriteModel.APDUSegmentAck:
			acks++
		case readWriteModel.APDUAbort:
			abort = apdu
		}
	}
	assert.Equal(t, 4, acks, "segments 0-3 are acknowledged, the fifth is not")
	require.NotNil(t, abort, "the peer is told to stop sending")
	assert.Equal(t, invokeId, abort.GetOriginalInvokeId())
	assert.False(t, abort.GetServer(), "the client of the transaction sends the abort")
	assert.Equal(t, readWriteModel.BACnetAbortReason_BUFFER_OVERFLOW, abort.GetAbortReason().GetValue())
	select {
	case handle := <-codec.expectations:
		t.Fatalf("reader still awaits segments after the abort: %v", handle)
	default:
	}
}
