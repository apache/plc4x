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
	"sync"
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

// basic256Sha256Configuration is a configuration with security policy Basic256Sha256 and a
// client certificate, without server-certificate-file.
func basic256Sha256Configuration(t *testing.T) Configuration {
	t.Helper()
	key, certificate := newServerCertificate(t)
	ckp := NewCertificateKeyPair(key, certificate)
	return Configuration{
		SecurityPolicy:                  "Basic256Sha256",
		AllowUnverifiedSecurityPolicies: true,
		IsEncrypted:                     true,
		Ckp:                             ckp,
		Verify:                          true,
	}
}

// fakeServer answers what the driver writes to a test transport: a Hello with an Acknowledge,
// and a service request with what answer returns for its type (nothing when it returns nil). It keeps
// the kinds of the messages it saw, in order.
type fakeServer struct {
	t      *testing.T
	answer func(requestType readWriteModel.OpcuaNodeIdServicesObject) readWriteModel.ExtensionObjectDefinition

	lock     sync.Mutex
	seen     []string
	sequence int32
	changed  chan struct{}
}

func newFakeServer(t *testing.T, answer func(requestType readWriteModel.OpcuaNodeIdServicesObject) readWriteModel.ExtensionObjectDefinition) *fakeServer {
	return &fakeServer{t: t, answer: answer, changed: make(chan struct{}, 100)}
}

func (f *fakeServer) saw() []string {
	f.lock.Lock()
	defer f.lock.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *fakeServer) record(kind string) {
	f.lock.Lock()
	f.seen = append(f.seen, kind)
	f.lock.Unlock()
	f.changed <- struct{}{}
}

func (f *fakeServer) intercept(transportInstance *test.TransportInstance, data []byte) {
	ctx := context.Background()
	apu, err := readWriteModel.OpcuaAPUParse(ctx, data, false, true)
	if err != nil {
		f.record("unparsable")
		return
	}
	var reply readWriteModel.MessagePDU
	switch message := apu.GetMessage().(type) {
	case readWriteModel.OpcuaHelloRequest:
		f.record("Hello")
		reply = readWriteModel.NewOpcuaAcknowledgeResponse(readWriteModel.ChunkType_FINAL, VERSION,
			readWriteModel.NewOpcuaProtocolLimits(DEFAULT_RECEIVE_BUFFER_SIZE, DEFAULT_SEND_BUFFER_SIZE, DEFAULT_MAX_MESSAGE_SIZE, DEFAULT_MAX_CHUNK_COUNT))
	case readWriteModel.OpcuaOpenRequest:
		f.record("OpenSecureChannel")
		return
	case readWriteModel.OpcuaCloseRequest:
		f.record("CloseSecureChannel")
		return
	case readWriteModel.OpcuaMessageRequest:
		payload, ok := message.GetMessage().(readWriteModel.BinaryPayload)
		// The type of the request is the four-byte node id it starts with.
		if !ok || len(payload.GetPayload()) < 4 || payload.GetPayload()[0] != 0x01 {
			f.record("unparsable")
			return
		}
		requestType := readWriteModel.OpcuaNodeIdServicesObject(binary.LittleEndian.Uint16(payload.GetPayload()[2:4]))
		switch requestType {
		case readWriteModel.OpcuaNodeIdServicesObject_GetEndpointsRequest_Encoding_DefaultBinary:
			f.record("GetEndpoints")
		case readWriteModel.OpcuaNodeIdServicesObject_CreateSessionRequest_Encoding_DefaultBinary:
			f.record("CreateSession")
		default:
			f.record("other")
		}
		body := f.answer(requestType)
		if body == nil {
			return
		}
		buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
		identifier := body.GetExtensionId()
		require.NoError(f.t, readWriteModel.NewRootExtensionObject(
			readWriteModel.NewExpandedNodeId(false, false, readWriteModel.NewNodeIdFourByte(0, uint16(identifier)), nil, nil),
			body,
		).SerializeWithWriteBuffer(ctx, buffer))
		f.lock.Lock()
		f.sequence++
		sequence := f.sequence
		f.lock.Unlock()
		requestId := payload.GetSequenceHeader().GetRequestId()
		reply = readWriteModel.NewOpcuaMessageResponse(readWriteModel.ChunkType_FINAL,
			readWriteModel.NewSecurityHeader(1, 1),
			readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(sequence, requestId), buffer.GetBytes()))
	default:
		f.record("other")
		return
	}
	bytes, err := readWriteModel.NewOpcuaAPU(reply).Serialize()
	require.NoError(f.t, err)
	transportInstance.FillReadBuffer(bytes)
}

// waitFor waits until the server saw count messages or the connect failed.
func (f *fakeServer) waitFor(t *testing.T, count int, errChan chan error) error {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		if len(f.saw()) >= count {
			return nil
		}
		select {
		case err := <-errChan:
			return err
		case <-f.changed:
		case <-timeout:
			t.Fatalf("timed out; the server saw %v", f.saw())
			return nil
		}
	}
}

// With discovery and a security policy other than None but no server-certificate-file, the
// connect fails as in plc4j. It says what is missing, and nothing goes out but the one Hello of
// the connection: discovery no longer sends a Hello of its own on the same connection.
func TestConnection_connect_discoveryWithoutAServerCertificate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	server := newFakeServer(t, func(readWriteModel.OpcuaNodeIdServicesObject) readWriteModel.ExtensionObjectDefinition { return nil })
	transportInstance.SetWriteInterceptor(server.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	t.Cleanup(func() { _ = codec.Disconnect() })

	configuration := basic256Sha256Configuration(t)
	configuration.Discovery = true
	configuration.Host = "127.0.0.1"
	configuration.Port = credentialsTestPort
	configuration.Endpoint = "opc.tcp://127.0.0.1:" + credentialsTestPort
	connection := NewConnection(codec, configuration, NewDriverContext(configuration), NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))

	err := connection.Connect(ctx)
	connection.channel.wg.Wait()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "server-certificate-file")
	assert.Equal(t, []string{"Hello"}, server.saw())
	assert.False(t, transportInstance.IsConnected())
}

// Discovery runs only when the connection string asks for it, and as in plc4j only for a channel
// with a security policy other than None.
func TestNewSecureChannel_discovery(t *testing.T) {
	for name, test := range map[string]struct {
		securityPolicy string
		discovery      bool
		want           bool
	}{
		"Basic256Sha256 with discovery":    {"Basic256Sha256", true, true},
		"Basic256Sha256 without discovery": {"Basic256Sha256", false, false},
		"None with discovery":              {"None", true, false},
		"None without discovery":           {"None", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			configuration := basic256Sha256Configuration(t)
			configuration.SecurityPolicy = test.securityPolicy
			configuration.Discovery = test.discovery

			assert.Equal(t, test.want, NewSecureChannel(zerolog.Nop(), NewDriverContext(configuration), configuration).discovery)
		})
	}
}

// The discovered endpoints are checked as in plc4j: one of them is the endpoint the connection is
// for, with the security policy and message security mode of the channel, and none of those names
// a certificate other than the one the channel was opened to.
func TestSecureChannel_checkDiscoveredEndpoints(t *testing.T) {
	pinned := newTestServer(t, nil)
	other := newTestServer(t, nil)
	signAndEncrypt := readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
	for name, test := range map[string]struct {
		endpoints []readWriteModel.EndpointDescription
		wantErr   string
	}{
		"the channel's certificate": {[]readWriteModel.EndpointDescription{
			anonymousEndpoint(basic256Sha256Uri, signAndEncrypt, pinned.certificate.Raw),
		}, ""},
		"no certificate named": {[]readWriteModel.EndpointDescription{
			anonymousEndpoint(basic256Sha256Uri, signAndEncrypt, nil),
		}, ""},
		"another certificate": {[]readWriteModel.EndpointDescription{
			anonymousEndpoint(basic256Sha256Uri, signAndEncrypt, other.certificate.Raw),
		}, "other than the one the secure channel was opened to"},
		"another certificate next to the channel's": {[]readWriteModel.EndpointDescription{
			anonymousEndpoint(basic256Sha256Uri, signAndEncrypt, pinned.certificate.Raw),
			anonymousEndpoint(basic256Sha256Uri, signAndEncrypt, other.certificate.Raw),
		}, "other than the one the secure channel was opened to"},
		"only None": {[]readWriteModel.EndpointDescription{
			anonymousEndpoint(securityPolicyNoneUri, readWriteModel.MessageSecurityMode_messageSecurityModeNone, nil),
		}, "could not find an endpoint"},
		"none at all": {nil, "could not find an endpoint"},
	} {
		t.Run(name, func(t *testing.T) {
			channel := encryptedChannel(zerolog.Nop(), trusting(pinned.certificate), pinned.certificate)
			channel.endpoint = readWriteModel.NewPascalString(new("opc.tcp://127.0.0.1:" + credentialsTestPort))

			err := channel.checkDiscoveredEndpoints(test.endpoints)

			if test.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), test.wantErr)
			}
		})
	}
}

// getEndpointsResponse answers GetEndpoints with the given endpoints.
func getEndpointsResponse(endpoints ...readWriteModel.EndpointDescription) readWriteModel.ExtensionObjectDefinition {
	// Empty, not absent (-1): the parser of this driver refuses an absent array.
	return readWriteModel.NewGetEndpointsResponse(responseHeader(0), append([]readWriteModel.EndpointDescription{}, endpoints...))
}

// responseHeader is the header of an answer with the given service result.
func responseHeader(serviceResult readWriteModel.OpcuaStatusCode) readWriteModel.ResponseHeader {
	return readWriteModel.NewResponseHeader(0, 0, readWriteModel.NewStatusCode(uint32(serviceResult)),
		readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
		[]readWriteModel.PascalString{}, NULL_EXTENSION_OBJECT)
}

// discoveryStep runs a step of the discovery on a channel with security policy None over a
// test transport (the messages then need no keys; the steps are the same on a channel with
// another security policy) and returns what the server saw and what the connect reported.
func discoveryStep(t *testing.T, step func(channel *SecureChannel, connection *Connection, okChan chan struct{}, errChan chan error), wantSeen int, wantErr bool) ([]string, error) {
	t.Helper()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	server := newFakeServer(t, func(readWriteModel.OpcuaNodeIdServicesObject) readWriteModel.ExtensionObjectDefinition { return nil })
	transportInstance.SetWriteInterceptor(server.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, codec.Connect(t.Context()))

	configuration := Configuration{SecurityPolicy: "None", Discovery: true, Host: "127.0.0.1", Port: credentialsTestPort,
		Endpoint: "opc.tcp://127.0.0.1:" + credentialsTestPort}
	connection := NewConnection(codec, configuration, NewDriverContext(configuration), NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))
	channel := connection.channel

	okChan := make(chan struct{}, 1)
	errChan := make(chan error, 1)
	channel.goWithRecover(connection, errChan, func() {
		step(channel, connection, okChan, errChan)
	})
	err := server.waitFor(t, wantSeen, errChan)
	if err == nil && wantErr {
		select {
		case err = <-errChan:
		case <-time.After(10 * time.Second):
		}
	}
	// Whatever else would follow has had the time to go out.
	time.Sleep(100 * time.Millisecond)
	if err == nil {
		select {
		case err = <-errChan:
		default:
		}
	}
	seen := server.saw()
	_ = codec.Disconnect()
	channel.wg.Wait()
	return seen, err
}

// The connect asks for the endpoints on the channel it opened - no Hello of its own - and waits
// for the answer: nothing else is sent until it arrives.
func TestSecureChannel_getEndpointsRequest_waitsForTheAnswer(t *testing.T) {
	seen, err := discoveryStep(t, func(channel *SecureChannel, connection *Connection, okChan chan struct{}, errChan chan error) {
		channel.onConnectGetEndpointsRequest(t.Context(), connection, okChan, errChan)
	}, 1, false)

	assert.NoError(t, err)
	assert.Equal(t, []string{"GetEndpoints"}, seen)
}

// The answer to GetEndpoints is checked before the session is created on the same channel; an
// answer without a matching endpoint, or a fault, fails the connect and no session is created.
func TestSecureChannel_getEndpointsResponse(t *testing.T) {
	none := readWriteModel.MessageSecurityMode_messageSecurityModeNone
	fault := readWriteModel.NewServiceFault(responseHeader(readWriteModel.OpcuaStatusCode_BadTimeout))
	for name, tc := range map[string]struct {
		answer   readWriteModel.ExtensionObjectDefinition
		wantSeen []string
		wantErr  string
	}{
		"a matching endpoint": {
			getEndpointsResponse(anonymousEndpoint(securityPolicyNoneUri, none, nil)),
			[]string{"CreateSession"}, "",
		},
		"no matching endpoint": {
			getEndpointsResponse(anonymousEndpoint(basic256Sha256Uri, readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt, nil)),
			nil, "could not find an endpoint",
		},
		"no endpoint at all": {getEndpointsResponse(), nil, "could not find an endpoint"},
		"an endpoint without a URL": {
			getEndpointsResponse(readWriteModel.NewEndpointDescription(readWriteModel.NewPascalString(nil),
				anonymousEndpoint(securityPolicyNoneUri, none, nil).GetServer(), byteString(nil), none,
				readWriteModel.NewPascalString(new(securityPolicyNoneUri)), anonymousEndpoint(securityPolicyNoneUri, none, nil).GetUserIdentityTokens(),
				readWriteModel.NewPascalString(nil), 0)),
			nil, "could not find an endpoint",
		},
		"a fault": {fault, nil, "BadTimeout"},
	} {
		t.Run(name, func(t *testing.T) {
			buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
			require.NoError(t, readWriteModel.NewRootExtensionObject(
				readWriteModel.NewExpandedNodeId(false, false, readWriteModel.NewNodeIdFourByte(0, uint16(tc.answer.GetExtensionId())), nil, nil),
				tc.answer,
			).SerializeWithWriteBuffer(t.Context(), buffer))

			seen, err := discoveryStep(t, func(channel *SecureChannel, connection *Connection, okChan chan struct{}, errChan chan error) {
				channel.onConnectGetEndpointsResponse(t.Context(), connection, okChan, errChan, buffer.GetBytes())
			}, len(tc.wantSeen), tc.wantErr != "")

			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			}
			assert.Equal(t, tc.wantSeen, seen)
		})
	}
}
