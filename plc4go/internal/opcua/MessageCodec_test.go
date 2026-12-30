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
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// A Hello goes out with its chunk type as the letter "F" (OPC UA Part 6, message header) and with
// the length of the whole message, as the bytes of the shared DriverTestsuite say.
func TestMessageCodec_helloOnTheWire(t *testing.T) {
	hello := readWriteModel.NewOpcuaHelloRequest(
		readWriteModel.ChunkType_FINAL,
		VERSION,
		readWriteModel.NewOpcuaProtocolLimits(DEFAULT_RECEIVE_BUFFER_SIZE, DEFAULT_SEND_BUFFER_SIZE, DEFAULT_MAX_MESSAGE_SIZE, DEFAULT_MAX_CHUNK_COUNT),
		readWriteModel.NewPascalString(new("opc.test://hurz")),
	)
	bytes, err := readWriteModel.NewOpcuaAPU(hello).Serialize()
	require.NoError(t, err)

	expected, err := hex.DecodeString("48454c462f00000000000000ffff0000ffff00000000200040000000" + "0f0000006f70632e746573743a2f2f6875727a")
	require.NoError(t, err)
	assert.Equal(t, expected, bytes)
	assert.Equal(t, "HELF", string(bytes[:4]))
	assert.Equal(t, uint32(len(bytes)), binary.LittleEndian.Uint32(bytes[4:8]))

	// And it parses back as what it was.
	parsed, err := readWriteModel.OpcuaAPUParse(t.Context(), bytes, false, false)
	require.NoError(t, err)
	assert.Equal(t, readWriteModel.ChunkType_FINAL, parsed.GetMessage().GetChunk())
}

// A string counts with its characters in the length of the message that carries it.
func TestMessageCodec_pascalStringLength(t *testing.T) {
	assert.Equal(t, uint64(4+5), readWriteModel.NewPascalString(new("hello")).GetLengthInBytes(t.Context()))
	assert.Equal(t, uint64(4), readWriteModel.NewPascalString(nil).GetLengthInBytes(t.Context()))
}

// lockedBuffer is a log output the codec and the test can use at once.
type lockedBuffer struct {
	lock sync.Mutex
	buf  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.buf.String()
}

// The body of a message sent stays out of the log at every level: it can carry the password of a
// UserName token, which allow-insecure-credentials sends as it is when the user token policy has
// security policy None.
func TestMessageCodec_sendLogsNoBody(t *testing.T) {
	output := &lockedBuffer{}
	log := zerolog.New(output).Level(zerolog.TraceLevel)
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(zerolog.Nop()), test.WithSimulatedLatency(0))
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, transportInstance.Connect(t.Context()))

	body := []byte("not-in-the-log-0123456789")
	message := readWriteModel.NewOpcuaAPU(readWriteModel.NewOpcuaMessageRequest(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewSecurityHeader(1, 2),
		readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(3, 3), body),
	))
	require.NoError(t, codec.Send(t.Context(), "test", message))

	logged := output.String()
	assert.NotEmpty(t, logged, "the send is traced")
	for _, encoded := range []string{string(body), base64.StdEncoding.EncodeToString(body), hex.EncodeToString(body)} {
		assert.NotContains(t, logged, encoded)
	}
}

// The body of a message received stays out of the log at every level: the answer to
// OpenSecureChannel carries the server nonce the keys of the channel are derived from.
func TestMessageCodec_receiveLogsNoBody(t *testing.T) {
	output := &lockedBuffer{}
	log := zerolog.New(output).Level(zerolog.TraceLevel)
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(zerolog.Nop()), test.WithSimulatedLatency(0))
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, transportInstance.Connect(t.Context()))

	body := []byte("not-in-the-log-0123456789")
	message := readWriteModel.NewOpcuaAPU(readWriteModel.NewOpcuaMessageResponse(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewSecurityHeader(1, 2),
		readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(3, 3), body),
	))
	wire, err := message.Serialize()
	require.NoError(t, err)
	transportInstance.FillReadBuffer(wire)

	received, err := codec.Receive(t.Context())
	require.NoError(t, err)
	require.NotNil(t, received)

	logged := output.String()
	for _, encoded := range []string{string(body), base64.StdEncoding.EncodeToString(body), hex.EncodeToString(body)} {
		assert.NotContains(t, logged, encoded)
	}
}

// CreateSessionResponse and ActivateSessionResponse carry server nonces and the session's
// authentication token: none of those reach the log, even at trace level.
func TestSecureChannel_sessionResponsesLogNoSecrets(t *testing.T) {
	output := &lockedBuffer{}
	log := zerolog.New(output).Level(zerolog.TraceLevel)
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(zerolog.Nop()), test.WithSimulatedLatency(0))
	peer := newOpcuaPeer(t)
	transportInstance.SetWriteInterceptor(peer.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	t.Cleanup(func() { _ = codec.Disconnect() })

	configuration := createDefaultConfiguration()
	configuration.Host = "localhost"
	configuration.Port = peerTestPort
	configuration.TransportEndpoint = "/milo"
	configuration.Endpoint = "opc.tcp://localhost:" + peerTestPort + "/milo"
	driverContext := NewDriverContext(configuration)
	driverContext.awaitSetupComplete = true
	connection := NewConnection(codec, configuration, driverContext, NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))

	require.NoError(t, connection.Connect(t.Context()))
	require.NoError(t, connection.Close())

	logged := output.String()
	assert.Contains(t, logged, "looking at message")
	assert.NotContains(t, logged, "ServerNonce")
	assert.NotContains(t, logged, "AuthenticationToken")
}
