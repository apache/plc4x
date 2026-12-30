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

package opcua

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// A service request gets the payload of the response handed to it. Reading the payload used to
// fail on every response (the message was taken for its payload), so no service request ever got
// an answer.
func TestSecureChannel_submit_handsOverThePayloadOfTheResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	server := newFakeServer(t, func(readWriteModel.OpcuaNodeIdServicesObject) readWriteModel.ExtensionObjectDefinition {
		return getEndpointsResponse()
	})
	transportInstance.SetWriteInterceptor(server.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, codec.Connect(ctx))
	t.Cleanup(func() { _ = codec.Disconnect() })
	channel := NewSecureChannel(log, DriverContext{}, Configuration{SecurityPolicy: "None", Host: "127.0.0.1", Port: credentialsTestPort})

	request := readWriteModel.NewGetEndpointsRequest(
		readWriteModel.NewRequestHeader(channel.getAuthenticationToken(), channel.getCurrentDateTime(), 0, 0, NULL_STRING, REQUEST_TIMEOUT_LONG, NULL_EXTENSION_OBJECT),
		readWriteModel.NewPascalString(new("opc.tcp://127.0.0.1:"+credentialsTestPort)), nil, nil)
	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	require.NoError(t, readWriteModel.NewRootExtensionObject(
		readWriteModel.NewExpandedNodeId(false, false, readWriteModel.NewNodeIdFourByte(0, uint16(request.GetExtensionId())), nil, nil),
		request,
	).SerializeWithWriteBuffer(ctx, buffer))

	responses := make(chan []byte, 1)
	errs := make(chan error, 1)
	channel.submit(ctx, codec, func(err error) { errs <- err }, func(response []byte) { responses <- response }, buffer)

	select {
	case response := <-responses:
		extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx,
			utils.NewReadBufferByteBased(response, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		require.NoError(t, err)
		assert.Implements(t, (*readWriteModel.GetEndpointsResponse)(nil), extensionObject.GetBody())
	case err := <-errs:
		t.Fatalf("the request failed: %v", err)
	case <-ctx.Done():
		t.Fatalf("no response reached the request; the server saw %v", server.saw())
	}
	assert.Equal(t, []string{"GetEndpoints"}, server.saw())
}
