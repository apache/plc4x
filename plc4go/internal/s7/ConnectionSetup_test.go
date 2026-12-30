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
	_options := []options.WithOption{options.WithCustomLogger(zerolog.Nop())}
	transport := test.NewTransport(_options...)
	transportInstance := test.NewTransportInstance(transport, _options...)
	transportInstance.SetWriteInterceptor(fakeS7Plc(t, maxAmqCaller, maxAmqCallee, pduLength))
	transportUrl := url.URL{Scheme: "test", Host: t.Name()}
	require.NoError(t, transport.AddPreregisteredInstances(transportUrl, transportInstance))

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	connection, err := driver.GetConnection(ctx, transportUrl,
		map[string]transports.Transport{"test": transport},
		// A pinned controller type skips the SZL identification probe.
		map[string][]string{"controller-type": {"S7_1200"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return connection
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
