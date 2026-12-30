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

package s7

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// fakeS7Plc answers the frames the driver writes to a test transport the way a PLC does: the
// COTP connection request, the setup communication with the given values, and every read with
// one word of 42 per item.
func fakeS7Plc(t *testing.T, maxAmqCaller, maxAmqCallee, pduLength uint16) func(*test.TransportInstance, []byte) {
	return func(transportInstance *test.TransportInstance, data []byte) {
		packet, err := readWriteModel.TPKTPacketParse(context.Background(), data)
		if err != nil {
			t.Errorf("fake PLC: unparseable frame %x: %v", data, err)
			return
		}
		var response readWriteModel.TPKTPacket
		switch cotp := packet.GetPayload().(type) {
		case readWriteModel.COTPPacketConnectionRequest:
			response = readWriteModel.NewTPKTPacket(readWriteModel.NewCOTPPacketConnectionResponse(
				cotp.GetParameters(), nil, cotp.GetSourceReference(), 0x0001, readWriteModel.COTPProtocolClass_CLASS_0))
		case readWriteModel.COTPPacketData:
			request, ok := cotp.GetPayload().(readWriteModel.S7MessageRequest)
			if !ok {
				t.Errorf("fake PLC: unexpected S7 message %T", cotp.GetPayload())
				return
			}
			switch parameter := request.GetParameter().(type) {
			case readWriteModel.S7ParameterSetupCommunication:
				response = newClass0DataTPKT(readWriteModel.NewS7MessageResponseData(request.GetTpduReference(),
					readWriteModel.NewS7ParameterSetupCommunication(maxAmqCaller, maxAmqCallee, pduLength), nil, 0, 0))
			case readWriteModel.S7ParameterReadVarRequest:
				var items []readWriteModel.S7VarPayloadDataItem
				for range parameter.GetItems() {
					items = append(items, readWriteModel.NewS7VarPayloadDataItem(readWriteModel.DataTransportErrorCode_OK,
						readWriteModel.DataTransportSize_BYTE_WORD_DWORD, []byte{0, 42}))
				}
				response = newClass0DataTPKT(readWriteModel.NewS7MessageResponseData(request.GetTpduReference(),
					readWriteModel.NewS7ParameterReadVarResponse(uint8(len(items))),
					readWriteModel.NewS7PayloadReadVarResponse(items), 0, 0))
			default:
				t.Errorf("fake PLC: unexpected S7 parameter %T", request.GetParameter())
				return
			}
		default:
			t.Errorf("fake PLC: unexpected COTP packet %T", packet.GetPayload())
			return
		}
		responseBytes, err := response.Serialize()
		if err != nil {
			t.Errorf("fake PLC: serializing %T: %v", response, err)
			return
		}
		transportInstance.FillReadBuffer(responseBytes)
	}
}

// connectToFakeS7Plc connects a connection of driver to a fake PLC that answers the setup
// communication with the given values.
func connectToFakeS7Plc(t *testing.T, driver plc4go.PlcDriver, maxAmqCaller, maxAmqCallee, pduLength uint16) plc4go.PlcConnection {
	t.Helper()
	return connectWithInterceptor(t, driver, t.Name(), fakeS7Plc(t, maxAmqCaller, maxAmqCallee, pduLength))
}

// connectWithInterceptor connects a connection of driver to a test transport named host whose
// written frames go to interceptor.
func connectWithInterceptor(t *testing.T, driver plc4go.PlcDriver, host string, interceptor func(*test.TransportInstance, []byte)) plc4go.PlcConnection {
	t.Helper()
	connection, err := connectWithOptions(t, driver, host, interceptor, nil, 10*time.Second)
	require.NoError(t, err)
	return connection
}

// connectWithOptions is connectWithInterceptor with connection options of its own (the controller
// type stays pinned) and a deadline for the connect, which no deadline at all if it is 0.
func connectWithOptions(t *testing.T, driver plc4go.PlcDriver, host string, interceptor func(*test.TransportInstance, []byte),
	connectionOptions map[string][]string, connectTimeout time.Duration) (plc4go.PlcConnection, error) {
	t.Helper()
	_options := []options.WithOption{options.WithCustomLogger(zerolog.Nop())}
	transport := test.NewTransport(_options...)
	transportInstance := test.NewTransportInstance(transport, _options...)
	transportInstance.SetWriteInterceptor(interceptor)
	transportUrl := url.URL{Scheme: "test", Host: host}
	require.NoError(t, transport.AddPreregisteredInstances(transportUrl, transportInstance))

	ctx := t.Context()
	if connectTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, connectTimeout)
		defer cancel()
	}
	// A pinned controller type skips the SZL identification probe.
	allOptions := map[string][]string{"controller-type": {"S7_1200"}}
	for name, value := range connectionOptions {
		allOptions[name] = value
	}
	connection, err := driver.GetConnection(ctx, transportUrl, map[string]transports.Transport{"test": transport}, allOptions)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection, nil
}

// A PLC that does not answer the COTP connection request: when the expectation timed out, its
// error handler closed the connection from inside the codec, and closing waits for the codec's
// handlers, that one included. The connect never returned, whatever deadline the caller had set.
func TestConnect_aPlcThatDoesNotAnswerFailsTheConnect(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	connectErr := make(chan error, 1)
	go func() {
		_, err := connectWithOptions(t, driver, t.Name(), func(*test.TransportInstance, []byte) {}, nil, 500*time.Millisecond)
		connectErr <- err
	}()
	select {
	case err := <-connectErr:
		// A timeout, which closeAfterSetupTimeout recognizes through the wrapping.
		var timeoutError utils.TimeoutError
		assert.ErrorAs(t, err, &timeoutError)
	case <-time.After(20 * time.Second):
		t.Fatal("the connect did not return")
	}
}

// A read the PLC never answers waited for the codec's own timeout (a minute) when the caller set no
// deadline; read-timeout-ms bounds it, as in plc4j.
func TestReadTimeout_boundsARequestTheCallerSetNoDeadlineFor(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	held := make(chan heldFrame, 1)
	interceptor, _ := holdingFakeS7Plc(t, 1, held)
	connection, err := connectWithOptions(t, driver, t.Name(), interceptor, map[string][]string{"read-timeout-ms": {"200"}}, 10*time.Second)
	require.NoError(t, err)

	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
	require.NoError(t, err)
	start := time.Now()
	select {
	case result := <-readRequest.Execute(t.Context()):
		// The codec's expectation timeout or the deadline of the exchange, whichever is seen first.
		assert.Error(t, result.GetErr())
		assert.Less(t, time.Since(start), 5*time.Second)
	case <-time.After(20 * time.Second):
		t.Fatal("the read was not bounded by read-timeout-ms")
	}
	<-held
}

// read-timeout-ms counts from when a request is sent, as in plc4j: a request that waits for a free
// slot (one parallel job here) does not spend its read timeout waiting.
func TestReadTimeout_doesNotCountTheWaitForASlot(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	held := make(chan heldFrame, 2)
	interceptor, answer := holdingFakeS7Plc(t, 1, held)
	connection, err := connectWithOptions(t, driver, t.Name(), interceptor, map[string][]string{"read-timeout-ms": {"1000"}}, 10*time.Second)
	require.NoError(t, err)

	execute := func() <-chan apiModel.PlcReadRequestResult {
		readRequest, err := connection.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
		require.NoError(t, err)
		return readRequest.Execute(t.Context())
	}
	first, second := execute(), execute()
	// Each is answered 700 ms after it was sent: within its read timeout, but the second one is
	// answered 1400 ms after it was asked for.
	for range 2 {
		frame := <-held
		time.Sleep(700 * time.Millisecond)
		answer(frame)
	}
	for _, results := range []<-chan apiModel.PlcReadRequestResult{first, second} {
		select {
		case result := <-results:
			require.NoError(t, result.GetErr())
			assert.Equal(t, int16(42), result.GetResponse().GetValue("value").GetInt16())
		case <-time.After(20 * time.Second):
			t.Fatal("the read did not complete")
		}
	}
}

// A caller's own deadline wins over read-timeout-ms, also when it is longer.
func TestReadTimeout_aDeadlineOfTheCallerIsKept(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	held := make(chan heldFrame, 1)
	interceptor, answer := holdingFakeS7Plc(t, 1, held)
	connection, err := connectWithOptions(t, driver, t.Name(), interceptor, map[string][]string{"read-timeout-ms": {"50"}}, 10*time.Second)
	require.NoError(t, err)

	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	results := readRequest.Execute(ctx)
	frame := <-held
	// Answered well after read-timeout-ms, well before the caller's deadline.
	time.Sleep(300 * time.Millisecond)
	answer(frame)
	select {
	case result := <-results:
		require.NoError(t, result.GetErr())
		assert.Equal(t, int16(42), result.GetResponse().GetValue("value").GetInt16())
	case <-time.After(20 * time.Second):
		t.Fatal("the read did not complete")
	}
}

// A PLC that never answers the COTP connection request kept a connect without a deadline waiting
// for the codec's own timeout; the setup waits at most twice read-timeout-ms, as in plc4j.
func TestReadTimeout_boundsTheConnectionSetup(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	start := time.Now()
	_, err := connectWithOptions(t, driver, t.Name(), func(*test.TransportInstance, []byte) {},
		map[string][]string{"read-timeout-ms": {"100"}}, 0)
	var timeoutError utils.TimeoutError
	assert.ErrorAs(t, err, &timeoutError)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// The setup communication reply of a PLC that offers 0 parallel jobs (max AMQ callee 0) set the
// number of concurrent requests of the driver's transaction manager to 0. From then on no read
// or write of any connection of that driver started; each waited until its context ended.
func TestConnect_zeroMaxAmqCalleeStillServesRequests(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	connection := connectToFakeS7Plc(t, driver, 0, 0, 240)

	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case result := <-readRequest.Execute(ctx):
		require.NoError(t, result.GetErr())
		assert.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"))
		assert.Equal(t, int16(42), result.GetResponse().GetValue("value").GetInt16())
	case <-time.After(10 * time.Second):
		t.Fatal("the read did not complete")
	}
}

// heldFrame is a read request the fake PLC has not answered yet.
type heldFrame struct {
	transportInstance *test.TransportInstance
	data              []byte
}

// holdingFakeS7Plc answers the connection setup like fakeS7Plc, but hands every read request to
// held instead of answering it; answer sends the reply.
func holdingFakeS7Plc(t *testing.T, maxAmqCallee uint16, held chan<- heldFrame) (interceptor func(*test.TransportInstance, []byte), answer func(heldFrame)) {
	plc := fakeS7Plc(t, maxAmqCallee, maxAmqCallee, 240)
	return func(transportInstance *test.TransportInstance, data []byte) {
			packet, err := readWriteModel.TPKTPacketParse(context.Background(), data)
			if err == nil {
				if cotp, ok := packet.GetPayload().(readWriteModel.COTPPacketData); ok {
					if request, ok := cotp.GetPayload().(readWriteModel.S7MessageRequest); ok {
						if _, ok := request.GetParameter().(readWriteModel.S7ParameterReadVarRequest); ok {
							held <- heldFrame{transportInstance, data}
							return
						}
					}
				}
			}
			plc(transportInstance, data)
		}, func(frame heldFrame) {
			plc(frame.transportInstance, frame.data)
		}
}

// The request limit came from one transaction manager the driver shared between all of its
// connections, so the setup communication of the PLC connected last set it for every S7 connection
// of that driver. Here the first PLC allows 2 parallel jobs and the second 1: both reads of the
// first connection have to reach its PLC before either is answered.
func TestConnect_requestLimitIsPerConnection(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))

	heldByWide := make(chan heldFrame, 4)
	wideInterceptor, answerWide := holdingFakeS7Plc(t, 2, heldByWide)
	wide := connectWithInterceptor(t, driver, t.Name()+"-wide", wideInterceptor)
	narrow := connectWithInterceptor(t, driver, t.Name()+"-narrow", fakeS7Plc(t, 1, 1, 240))

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var results []<-chan apiModel.PlcReadRequestResult
	for range 2 {
		readRequest, err := wide.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
		require.NoError(t, err)
		results = append(results, readRequest.Execute(ctx))
	}
	var frames []heldFrame
	for len(frames) < 2 {
		select {
		case frame := <-heldByWide:
			frames = append(frames, frame)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of 2 reads reached the PLC that allows 2 parallel jobs", len(frames))
		}
	}
	for _, frame := range frames {
		answerWide(frame)
	}
	for _, result := range results {
		select {
		case result := <-result:
			require.NoError(t, result.GetErr())
			assert.Equal(t, int16(42), result.GetResponse().GetValue("value").GetInt16())
		case <-ctx.Done():
			t.Fatal("a read of the first connection did not complete")
		}
	}

	// Closing one connection leaves the requests of the other alone.
	require.NoError(t, wide.Close())
	readRequest, err := narrow.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
	require.NoError(t, err)
	select {
	case result := <-readRequest.Execute(ctx):
		require.NoError(t, result.GetErr())
		assert.Equal(t, int16(42), result.GetResponse().GetValue("value").GetInt16())
	case <-ctx.Done():
		t.Fatal("the read of the second connection did not complete after the first one closed")
	}
}

// Closing the connection closes its transaction manager, and a request on a closed connection
// fails at once rather than waiting for its context: one in flight at close, ones still waiting
// for a request slot, and one made after close.
func TestConnect_closeFailsRequestsAtOnce(t *testing.T) {
	driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
	held := make(chan heldFrame, 4)
	interceptor, _ := holdingFakeS7Plc(t, 1, held)
	connection := connectWithInterceptor(t, driver, t.Name(), interceptor)

	read := func() <-chan apiModel.PlcReadRequestResult {
		readRequest, err := connection.ReadRequestBuilder().AddTagAddress("value", "%DB1.DBW0:INT").Build()
		require.NoError(t, err)
		// No deadline: the request has to end by itself.
		return readRequest.Execute(context.Background())
	}
	awaitError := func(result <-chan apiModel.PlcReadRequestResult, what string) {
		t.Helper()
		select {
		case result := <-result:
			assert.Error(t, result.GetErr(), what)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s never ended", what)
		}
	}

	// Four reads on a PLC that takes one at a time: one reaches the PLC, which does not answer,
	// and three wait for the slot. The one ending at close frees the slot for only one of them.
	var before []<-chan apiModel.PlcReadRequestResult
	for range 4 {
		before = append(before, read())
	}
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("no read reached the PLC")
	}
	require.NoError(t, connection.Close())
	for _, result := range before {
		awaitError(result, "a read made before close")
	}
	awaitError(read(), "a read after close")

	transaction := connection.(*Connection).tm.StartTransaction("after close")
	assert.True(t, transaction.IsCompleted(), "the transaction manager is closed")
}
