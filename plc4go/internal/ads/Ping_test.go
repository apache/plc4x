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
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
)

// pingCodec is a spi.MessageCodec that hands each request back to the test, which then answers it
// or not. sendErr is returned by SendRequest, as a codec does when it could not send.
type pingCodec struct {
	sendErr  error
	requests chan pingRequest
}

type pingRequest struct {
	message       spi.Message
	accepts       spi.AcceptsMessage
	handleMessage spi.HandleMessage
}

func (c *pingCodec) Connect(context.Context) error                      { return nil }
func (c *pingCodec) Disconnect() error                                  { return nil }
func (c *pingCodec) IsRunning() bool                                    { return true }
func (c *pingCodec) Send(context.Context, string, spi.Message) error    { return nil }
func (c *pingCodec) GetDefaultIncomingMessageChannel() chan spi.Message { return nil }
func (c *pingCodec) Expect(context.Context, string, spi.AcceptsMessage, spi.HandleMessage, spi.HandleError) {
}
func (c *pingCodec) SendRequest(_ context.Context, _ string, message spi.Message, accepts spi.AcceptsMessage, handleMessage spi.HandleMessage, _ spi.HandleError) error {
	if c.sendErr != nil {
		return c.sendErr
	}
	c.requests <- pingRequest{message: message, accepts: accepts, handleMessage: handleMessage}
	return nil
}

var (
	pingDevice = readWriteModel.NewAmsNetId(192, 0, 2, 1, 1, 1)
	pingClient = readWriteModel.NewAmsNetId(192, 0, 2, 2, 1, 1)
)

// connectedForPing is a connection to a TwinCAT 2 PLC runtime (port 801) that is connected as far
// as its own state goes; whether the device answers is up to the test.
func connectedForPing(t *testing.T, codec *pingCodec) *Connection {
	t.Helper()
	connection, err := NewConnection(codec, model.Configuration{
		SourceAmsNetId: pingClient, SourceAmsPort: 65534,
		TargetAmsNetId: pingDevice, TargetAmsPort: 801,
	}, map[string][]string{})
	require.NoError(t, err)
	connection.SetConnected(true)
	return connection
}

// answer replies to a device info request the way a device does, with the given AMS error code and
// ADS result.
func answer(t *testing.T, request pingRequest, errorCode, result readWriteModel.ReturnCode) {
	t.Helper()
	sent := request.message.(readWriteModel.AmsTCPPacket).GetUserdata()
	reply := readWriteModel.NewAmsTCPPacket(readWriteModel.NewAdsReadDeviceInfoResponse(
		pingClient, 65534, pingDevice, 801, errorCode, sent.GetInvokeId(),
		result, 2, 11, 2623, []byte("TCatPlcCtrl\x00\x00\x00\x00\x00")))
	require.True(t, request.accepts(reply), "the answer belongs to the ping")
	require.NoError(t, request.handleMessage(reply))
}

func startPing(t *testing.T, connection *Connection, ctx context.Context) <-chan error {
	t.Helper()
	pinged := make(chan error, 1)
	go func() { pinged <- connection.Ping(ctx) }()
	return pinged
}

func nextRequest(t *testing.T, codec *pingCodec) pingRequest {
	t.Helper()
	select {
	case request := <-codec.requests:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("the ping sent nothing to the device")
		return pingRequest{}
	}
}

func pingOutcome(t *testing.T, pinged <-chan error) error {
	t.Helper()
	select {
	case err := <-pinged:
		return err
	case <-time.After(7 * time.Second):
		t.Fatal("the ping never returned")
		return nil
	}
}

// A ping asks the device - a device info request to the PLC runtime's port - and passes when the
// device answers. It used to look only at the connection's own state.
func TestPing_asksTheDevice(t *testing.T) {
	codec := &pingCodec{requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)

	pinged := startPing(t, connection, context.Background())
	request := nextRequest(t, codec)

	sent, ok := request.message.(readWriteModel.AmsTCPPacket).GetUserdata().(readWriteModel.AdsReadDeviceInfoRequest)
	require.True(t, ok, "the ping is a device info request, got %T", request.message)
	assert.Equal(t, uint16(801), sent.GetTargetAmsPort())

	answer(t, request, readWriteModel.ReturnCode_OK, readWriteModel.ReturnCode_OK)
	assert.NoError(t, pingOutcome(t, pinged))
}

// A device that answers with an error result - a runtime that is still starting answers
// ADSERR_DEVICE_NOTREADY - is still reachable, which is all a ping asks.
func TestPing_anErrorResultStillMeansReachable(t *testing.T) {
	codec := &pingCodec{requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)

	pinged := startPing(t, connection, context.Background())
	answer(t, nextRequest(t, codec), readWriteModel.ReturnCode_OK, readWriteModel.ReturnCode_ADSERR_DEVICE_NOTREADY)
	assert.NoError(t, pingOutcome(t, pinged))
}

// An AMS error means the router answered for a target that is not there.
func TestPing_anAmsErrorFails(t *testing.T) {
	codec := &pingCodec{requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)

	pinged := startPing(t, connection, context.Background())
	answer(t, nextRequest(t, codec), readWriteModel.ReturnCode_TARGET_PORT_NOT_FOUND, readWriteModel.ReturnCode_OK)
	assert.Error(t, pingOutcome(t, pinged))
}

// A device that does not answer fails the ping once the context runs out, instead of passing as
// the connection's own state did.
func TestPing_noAnswerFails(t *testing.T) {
	codec := &pingCodec{requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	pinged := startPing(t, connection, ctx)
	nextRequest(t, codec) // and never answer it
	assert.Error(t, pingOutcome(t, pinged))
}

// A ping that cannot be sent fails.
func TestPing_aRequestThatCannotBeSentFails(t *testing.T) {
	codec := &pingCodec{sendErr: errors.New("transport closed"), requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)

	assert.Error(t, pingOutcome(t, startPing(t, connection, context.Background())))
}

// A connection that is not connected fails without asking the device.
func TestPing_notConnectedDoesNotAskTheDevice(t *testing.T) {
	codec := &pingCodec{requests: make(chan pingRequest, 1)}
	connection := connectedForPing(t, codec)
	connection.SetConnected(false)

	assert.Error(t, connection.Ping(context.Background()))
	select {
	case <-codec.requests:
		t.Fatal("a ping of a connection that is not connected asked the device")
	default:
	}
}
