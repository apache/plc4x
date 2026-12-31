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
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

const peerTestPort = "12686"

// opcuaPeer is an OPC UA server with security policy None and anonymous access on a test
// transport. It answers what the driver sends for a connect, a read, a write and a close, built
// from the requests it gets, through the codec of the protocol: the bytes go both ways.
type opcuaPeer struct {
	t *testing.T

	lock     sync.Mutex
	seen     []string
	sequence int32
	values   map[string]readWriteModel.Variant
	// faultOn names the service the peer answers with a service fault.
	faultOn string
	// otherAnswerOn names the service the peer answers with the answer to another service.
	otherAnswerOn string
	// noResults has the peer answer a read or a write without results.
	noResults bool
	// readServiceResult sets the ServiceResult in ReadResponse.ResponseHeader when non-zero.
	readServiceResult readWriteModel.OpcuaStatusCode
	// lifetime is the revised lifetime of the channel in ms; 0 for an hour.
	lifetime uint32
	// channelOpen is set once the channel is open; a later OpenSecureChannel is a renewal.
	channelOpen bool
	// errorOnOpen has the peer answer OpenSecureChannel with an Error message, as a server that
	// refuses the channel does before it closes the connection.
	errorOnOpen bool
}

func newOpcuaPeer(t *testing.T) *opcuaPeer {
	return &opcuaPeer{t: t, values: map[string]readWriteModel.Variant{}}
}

func (p *opcuaPeer) saw() []string {
	p.lock.Lock()
	defer p.lock.Unlock()
	return append([]string(nil), p.seen...)
}

func (p *opcuaPeer) record(kind string) {
	p.lock.Lock()
	defer p.lock.Unlock()
	p.seen = append(p.seen, kind)
}

func (p *opcuaPeer) nextSequence() int32 {
	p.lock.Lock()
	defer p.lock.Unlock()
	p.sequence++
	return p.sequence
}

func (p *opcuaPeer) intercept(transportInstance *test.TransportInstance, data []byte) {
	ctx := context.Background()
	apu, err := readWriteModel.OpcuaAPUParse(ctx, data, false, true)
	if err != nil {
		p.record("unparsable")
		return
	}
	var reply readWriteModel.MessagePDU
	switch message := apu.GetMessage().(type) {
	case readWriteModel.OpcuaHelloRequest:
		p.record("Hello")
		reply = readWriteModel.NewOpcuaAcknowledgeResponse(readWriteModel.ChunkType_FINAL, VERSION,
			readWriteModel.NewOpcuaProtocolLimits(8196, 8196, 524544, 64))
	case readWriteModel.OpcuaOpenRequest:
		if p.errorOnOpen {
			p.record("OpenSecureChannel refused")
			reply = readWriteModel.NewOpcuaMessageError(readWriteModel.ChunkType_FINAL, readWriteModel.OpcuaStatusCode_BadSecurityChecksFailed,
				readWriteModel.NewPascalString(new("no certificate for provided thumbprint")))
			break
		}
		payload, ok := message.GetMessage().(readWriteModel.BinaryPayload)
		require.True(p.t, ok)
		request, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx,
			utils.NewReadBufferByteBased(payload.GetPayload(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		require.NoError(p.t, err)
		openRequest, ok := request.GetBody().(readWriteModel.OpenSecureChannelRequest)
		require.True(p.t, ok)
		channelId := message.GetOpenRequest().(readWriteModel.OpenChannelMessageRequest).GetSecureChannelId()
		p.lock.Lock()
		renewal := p.channelOpen
		p.channelOpen = true
		lifetime := p.lifetime
		p.lock.Unlock()
		if lifetime == 0 {
			lifetime = 3600000
		}
		var body readWriteModel.ExtensionObjectDefinition
		switch {
		case !renewal:
			p.record("OpenSecureChannel")
			body = readWriteModel.NewOpenSecureChannelResponse(peerResponseHeader(0), VERSION,
				readWriteModel.NewChannelSecurityToken(7, 9, 0, lifetime), NULL_BYTE_STRING)
		case openRequest.GetRequestType() == readWriteModel.SecurityTokenRequestType_securityTokenRequestTypeRenew && channelId == 7:
			// A renewal keeps the channel and gives a new token.
			p.record("RenewSecureChannel")
			body = readWriteModel.NewOpenSecureChannelResponse(peerResponseHeader(0), VERSION,
				readWriteModel.NewChannelSecurityToken(7, 10, 0, lifetime), NULL_BYTE_STRING)
		default:
			p.record("OpenSecureChannel again")
			body = readWriteModel.NewServiceFault(readWriteModel.NewResponseHeader(0, 0,
				readWriteModel.NewStatusCode(uint32(readWriteModel.OpcuaStatusCode_BadSecureChannelIdInvalid)),
				readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
				nil, NULL_EXTENSION_OBJECT))
		}
		reply = readWriteModel.NewOpcuaOpenResponse(readWriteModel.ChunkType_FINAL,
			readWriteModel.NewOpenChannelMessageResponse(7, readWriteModel.NewPascalString(new(securityPolicyNoneUri)), NULL_BYTE_STRING, NULL_BYTE_STRING),
			readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(p.nextSequence(), payload.GetSequenceHeader().GetRequestId()), p.serialize(body)))
	case readWriteModel.OpcuaMessageRequest:
		payload, ok := message.GetMessage().(readWriteModel.BinaryPayload)
		require.True(p.t, ok)
		request, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx,
			utils.NewReadBufferByteBased(payload.GetPayload(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			p.record("unparsable")
			return
		}
		body := p.answer(request.GetBody())
		if body == nil {
			return
		}
		reply = readWriteModel.NewOpcuaMessageResponse(readWriteModel.ChunkType_FINAL,
			readWriteModel.NewSecurityHeader(7, 9),
			readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(p.nextSequence(), payload.GetSequenceHeader().GetRequestId()), p.serialize(body)))
	case readWriteModel.OpcuaCloseRequest:
		// The server closes the channel without an answer.
		p.record("CloseSecureChannel")
		return
	default:
		p.record("other")
		return
	}
	bytes, err := readWriteModel.NewOpcuaAPU(reply).Serialize()
	require.NoError(p.t, err)
	transportInstance.FillReadBuffer(bytes)
}

// answer is the body of the answer to a service request; nil for none.
func (p *opcuaPeer) answer(request readWriteModel.ExtensionObjectDefinition) readWriteModel.ExtensionObjectDefinition {
	if p.faultOn != "" && strings.TrimSuffix(fmt.Sprintf("%T", request), "Request") == "*model._"+p.faultOn {
		p.record(p.faultOn)
		return readWriteModel.NewServiceFault(readWriteModel.NewResponseHeader(0, 0,
			readWriteModel.NewStatusCode(uint32(readWriteModel.OpcuaStatusCode_BadIdentityTokenRejected)),
			readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
			nil, NULL_EXTENSION_OBJECT))
	}
	if p.otherAnswerOn != "" && strings.TrimSuffix(fmt.Sprintf("%T", request), "Request") == "*model._"+p.otherAnswerOn {
		p.record(p.otherAnswerOn)
		return readWriteModel.NewCloseSessionResponse(peerResponseHeader(0))
	}
	switch request := request.(type) {
	case readWriteModel.CreateSessionRequest:
		p.record("CreateSession")
		return p.createSessionResponse()
	case readWriteModel.ActivateSessionRequest:
		p.record("ActivateSession")
		return readWriteModel.NewActivateSessionResponse(peerResponseHeader(requestHandle(request.GetRequestHeader())), NULL_BYTE_STRING, nil, nil)
	case readWriteModel.ReadRequest:
		p.record("Read")
		var results []readWriteModel.DataValue
		p.lock.Lock()
		for _, item := range request.GetNodesToRead() {
			if peerNodeKey(item.GetNodeId()) == "Empty" {
				// Neither a value nor a status.
				results = append(results, readWriteModel.NewDataValue(false, false, false, false, false, false, nil, nil, nil, nil, nil, nil))
			} else if value, ok := p.values[peerNodeKey(item.GetNodeId())]; ok {
				results = append(results, readWriteModel.NewDataValue(false, false, false, false, false, true, value, nil, nil, nil, nil, nil))
			} else {
				results = append(results, readWriteModel.NewDataValue(false, false, false, false, true, false, nil,
					readWriteModel.NewStatusCode(uint32(readWriteModel.OpcuaStatusCode_BadNodeIdUnknown)), nil, nil, nil, nil))
			}
		}
		if p.noResults {
			results = nil
		}
		serviceResult := p.readServiceResult
		p.lock.Unlock()
		header := peerResponseHeader(requestHandle(request.GetRequestHeader()))
		if serviceResult != 0 {
			header = readWriteModel.NewResponseHeader(0, requestHandle(request.GetRequestHeader()),
				readWriteModel.NewStatusCode(uint32(serviceResult)),
				readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
				nil, NULL_EXTENSION_OBJECT)
		}
		return readWriteModel.NewReadResponse(header, results, nil)
	case readWriteModel.WriteRequest:
		p.record("Write")
		var results []readWriteModel.StatusCode
		p.lock.Lock()
		for _, item := range request.GetNodesToWrite() {
			p.values[peerNodeKey(item.GetNodeId())] = item.GetValue().GetValue()
			results = append(results, readWriteModel.NewStatusCode(uint32(readWriteModel.OpcuaStatusCode_Good)))
		}
		if p.noResults {
			results = nil
		}
		p.lock.Unlock()
		return readWriteModel.NewWriteResponse(peerResponseHeader(requestHandle(request.GetRequestHeader())), results, nil)
	case readWriteModel.CloseSessionRequest:
		p.record("CloseSession")
		return readWriteModel.NewCloseSessionResponse(peerResponseHeader(requestHandle(request.GetRequestHeader())))
	default:
		p.record("other")
		return nil
	}
}

func (p *opcuaPeer) createSessionResponse() readWriteModel.CreateSessionResponse {
	nullString := readWriteModel.NewPascalString(nil)
	server := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nil, nil),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, nil)
	endpoint := readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://localhost:"+peerTestPort+"/milo")),
		server,
		NULL_BYTE_STRING,
		readWriteModel.MessageSecurityMode_messageSecurityModeNone,
		readWriteModel.NewPascalString(new(securityPolicyNoneUri)),
		[]readWriteModel.UserTokenPolicy{
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("anonymous")), readWriteModel.UserTokenType_userTokenTypeAnonymous, nullString, nullString, nullString),
		},
		nullString,
		0,
	)
	return readWriteModel.NewCreateSessionResponse(
		peerResponseHeader(0),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdNumeric(1, 4711)),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdNumeric(1, 4712)),
		120000,
		readWriteModel.NewPascalByteString(4, []byte{1, 2, 3, 4}),
		NULL_BYTE_STRING,
		[]readWriteModel.EndpointDescription{endpoint},
		nil,
		readWriteModel.NewSignatureData(nullString, NULL_BYTE_STRING),
		0,
	)
}

func (p *opcuaPeer) serialize(body readWriteModel.ExtensionObjectDefinition) []byte {
	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	require.NoError(p.t, readWriteModel.NewRootExtensionObject(
		readWriteModel.NewExpandedNodeId(false, false, readWriteModel.NewNodeIdFourByte(0, uint16(body.GetExtensionId())), nil, nil),
		body,
	).SerializeWithWriteBuffer(context.Background(), buffer))
	return buffer.GetBytes()
}

func requestHandle(header readWriteModel.RequestHeader) uint32 {
	if header == nil {
		return 0
	}
	return header.GetRequestHandle()
}

func peerResponseHeader(requestHandle uint32) readWriteModel.ResponseHeader {
	return readWriteModel.NewResponseHeader(0, requestHandle, readWriteModel.NewStatusCode(0),
		readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
		nil, NULL_EXTENSION_OBJECT)
}

// peerNodeKey is the string identifier of a node id, which is all the peer addresses values by.
func peerNodeKey(nodeId readWriteModel.NodeId) string {
	if nodeId == nil {
		return ""
	}
	if id, ok := nodeId.GetNodeId().(readWriteModel.NodeIdString); ok && id.GetId().GetStringValue() != nil {
		return *id.GetId().GetStringValue()
	}
	return ""
}

// connectToPeer connects a connection over a test transport to a new peer.
func connectToPeer(t *testing.T) (*Connection, *opcuaPeer, *test.TransportInstance) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	connection, peer, transportInstance := newPeerConnection(t, newOpcuaPeer(t))
	start := time.Now()
	require.NoError(t, connection.Connect(ctx))
	require.True(t, connection.IsConnected())
	require.Less(t, time.Since(start), 3*time.Second, "the connect returns when the session is activated")
	return connection, peer, transportInstance
}

// newPeerConnection is a connection, not yet connected, over a test transport to peer.
func newPeerConnection(t *testing.T, peer *opcuaPeer) (*Connection, *opcuaPeer, *test.TransportInstance) {
	t.Helper()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	transportInstance.SetWriteInterceptor(peer.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))

	configuration := createDefaultConfiguration()
	configuration.Host = "localhost"
	configuration.Port = peerTestPort
	configuration.TransportEndpoint = "/milo"
	configuration.Endpoint = "opc.tcp://localhost:" + peerTestPort + "/milo"
	driverContext := NewDriverContext(configuration)
	driverContext.awaitSetupComplete = true
	connection := NewConnection(codec, configuration, driverContext, NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))
	t.Cleanup(func() { _ = codec.Disconnect() })
	return connection, peer, transportInstance
}

// peerTags are scalar nodes of a few types, with the data type of each.
var peerTags = map[string]string{
	"bool":   "ns=2;s=Boolean;BOOL",
	"int16":  "ns=2;s=Int16;INT",
	"int32":  "ns=2;s=Int32;DINT",
	"uint32": "ns=2;s=UInt32;UDINT",
	"float":  "ns=2;s=Float;REAL",
	"double": "ns=2;s=Double;LREAL",
	"string": "ns=2;s=String;STRING",
}

func readFromPeer(t *testing.T, ctx context.Context, connection *Connection, tags map[string]string) apiModel.PlcReadResponse {
	t.Helper()
	readBuilder := connection.ReadRequestBuilder()
	for name, address := range tags {
		readBuilder.AddTagAddress(name, address)
	}
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	require.NoError(t, readResult.GetErr())
	return readResult.GetResponse()
}

// A connect runs Hello, OpenSecureChannel, CreateSession and ActivateSession and returns when the
// session is activated. It used to wait for an event it had already missed, so every connect ran
// into its timeout.
func TestConnection_connect_toAPeer(t *testing.T) {
	_, peer, _ := connectToPeer(t)
	assert.Equal(t, []string{"Hello", "OpenSecureChannel", "CreateSession", "ActivateSession"}, peer.saw())
}

// A server that refuses the session, or answers it with something else, fails the connect at once
// and stops the codec. The other answer used to panic in the response handler.
func TestConnection_connect_failsWhenTheSessionIsRefused(t *testing.T) {
	for _, service := range []string{"CreateSession", "ActivateSession"} {
		for _, answer := range []string{"fault", "other"} {
			t.Run(service+"/"+answer, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				peer := newOpcuaPeer(t)
				if answer == "fault" {
					peer.faultOn = service
				} else {
					peer.otherAnswerOn = service
				}
				connection, _, _ := newPeerConnection(t, peer)

				start := time.Now()
				require.Error(t, connection.Connect(ctx))
				assert.Less(t, time.Since(start), 3*time.Second, "the connect does not run into its timeout")
				assert.False(t, connection.IsConnected())
				assert.Eventually(t, func() bool { return !connection.messageCodec.IsRunning() }, 3*time.Second, 10*time.Millisecond, "the codec is stopped")
				require.NoError(t, connection.Close())
			})
		}
	}
}

// A read of scalar nodes of a few types gives each value as a scalar of the type of the tag, a null
// string as an empty one, and a node the server does not know as an error code of its own.
func TestConnection_read_withAPeer(t *testing.T) {
	connection, peer, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer.lock.Lock()
	peer.values["Boolean"] = readWriteModel.NewVariantBoolean(false, false, nil, nil, nil, []byte{1})
	peer.values["Int16"] = readWriteModel.NewVariantInt16(false, false, nil, nil, nil, []int16{-16})
	peer.values["Int32"] = readWriteModel.NewVariantInt32(false, false, nil, nil, nil, []int32{-32})
	peer.values["UInt32"] = readWriteModel.NewVariantUInt32(false, false, nil, nil, nil, []uint32{32})
	peer.values["Float"] = readWriteModel.NewVariantFloat(false, false, nil, nil, nil, []float32{3.5})
	peer.values["Double"] = readWriteModel.NewVariantDouble(false, false, nil, nil, nil, []float64{6.25})
	peer.values["String"] = readWriteModel.NewVariantString(false, false, nil, nil, nil, []readWriteModel.PascalString{readWriteModel.NewPascalString(new("text"))})
	peer.values["NullString"] = readWriteModel.NewVariantString(false, false, nil, nil, nil, []readWriteModel.PascalString{readWriteModel.NewPascalString(nil)})
	peer.lock.Unlock()

	tags := map[string]string{"nullString": "ns=2;s=NullString;STRING", "unknown": "ns=2;s=Unknown;DINT"}
	for name, address := range peerTags {
		tags[name] = address
	}
	response := readFromPeer(t, ctx, connection, tags)
	for name := range peerTags {
		require.Equal(t, "OK", response.GetResponseCode(name).GetName(), "read %s", name)
		assert.False(t, response.GetValue(name).IsList(), "%s is a scalar", name)
	}
	assert.Equal(t, true, response.GetValue("bool").GetBool())
	assert.Equal(t, int16(-16), response.GetValue("int16").GetInt16())
	assert.Equal(t, int32(-32), response.GetValue("int32").GetInt32())
	assert.Equal(t, uint32(32), response.GetValue("uint32").GetUint32())
	assert.Equal(t, float32(3.5), response.GetValue("float").GetFloat32())
	assert.Equal(t, 6.25, response.GetValue("double").GetFloat64())
	assert.Equal(t, "text", response.GetValue("string").GetString())
	require.Equal(t, "OK", response.GetResponseCode("nullString").GetName())
	assert.Equal(t, "", response.GetValue("nullString").GetString())
	assert.NotEqual(t, "OK", response.GetResponseCode("unknown").GetName())
}

// Values written to scalar nodes of a few types reach the server and read back the same.
func TestConnection_write_withAPeer(t *testing.T) {
	connection, _, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	values := map[string]any{
		"bool":   true,
		"int16":  int16(-1234),
		"int32":  int32(-12345678),
		"uint32": uint32(305419896),
		"float":  float32(3.25),
		"double": 2.718281828459045,
		"string": "Hello PLC4X",
	}
	writeBuilder := connection.WriteRequestBuilder()
	for name, value := range values {
		writeBuilder.AddTagAddress(name, peerTags[name], value)
	}
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	for name := range values {
		assert.Equal(t, "OK", writeResult.GetResponse().GetResponseCode(name).GetName(), "write %s", name)
	}

	response := readFromPeer(t, ctx, connection, peerTags)
	assert.Equal(t, true, response.GetValue("bool").GetBool())
	assert.Equal(t, int16(-1234), response.GetValue("int16").GetInt16())
	assert.Equal(t, int32(-12345678), response.GetValue("int32").GetInt32())
	assert.Equal(t, uint32(305419896), response.GetValue("uint32").GetUint32())
	assert.Equal(t, float32(3.25), response.GetValue("float").GetFloat32())
	assert.Equal(t, 2.718281828459045, response.GetValue("double").GetFloat64())
	assert.Equal(t, "Hello PLC4X", response.GetValue("string").GetString())
}

// Several values written to one node go out as an array with its length and read back as a list.
func TestConnection_write_anArray(t *testing.T) {
	connection, _, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	writeBuilder := connection.WriteRequestBuilder()
	writeBuilder.AddTagAddress("int32s", "ns=2;s=Int32Array;DINT", spiValues.NewPlcList([]apiValues.PlcValue{
		spiValues.NewPlcDINT(1), spiValues.NewPlcDINT(-2), spiValues.NewPlcDINT(3),
	}))
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	require.Equal(t, "OK", writeResult.GetResponse().GetResponseCode("int32s").GetName())

	response := readFromPeer(t, ctx, connection, map[string]string{"int32s": "ns=2;s=Int32Array;DINT"})
	require.Equal(t, "OK", response.GetResponseCode("int32s").GetName())
	value := response.GetValue("int32s")
	require.True(t, value.IsList(), "%v", value)
	require.Len(t, value.GetList(), 3)
	assert.Equal(t, int32(1), value.GetIndex(0).GetInt32())
	assert.Equal(t, int32(-2), value.GetIndex(1).GetInt32())
	assert.Equal(t, int32(3), value.GetIndex(2).GetInt32())
}

// A server that answers a read with fewer results than items fails the items without one.
func TestConnection_read_withoutResults(t *testing.T) {
	connection, peer, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer.lock.Lock()
	peer.noResults = true
	peer.lock.Unlock()

	response := readFromPeer(t, ctx, connection, map[string]string{"int32": peerTags["int32"]})
	assert.Equal(t, "INTERNAL_ERROR", response.GetResponseCode("int32").GetName())
}

// A result with neither a value nor a status, which OPC UA allows (status Good, value null), reads
// as a null value; it used to dereference the missing status and the read never returned.
func TestConnection_read_withoutValueAndStatus(t *testing.T) {
	connection, _, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	response := readFromPeer(t, ctx, connection, map[string]string{"empty": "ns=2;s=Empty;DINT"})
	assert.Equal(t, "OK", response.GetResponseCode("empty").GetName())
	assert.Nil(t, response.GetValue("empty"))
}

// A write request is built with the values converted by the value handler of the driver; the
// driver had none, and the build failed on it.
func TestConnection_writeRequest_isBuilt(t *testing.T) {
	connection, _, _ := connectToPeer(t)
	writeBuilder := connection.WriteRequestBuilder()
	writeBuilder.AddTagAddress("int32", peerTags["int32"], int32(1))
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	assert.Equal(t, int32(1), writeRequest.GetValue("int32").GetInt32())
}

// A server that answers a write with fewer results than items fails the items without one; the
// write used to index past the results.
func TestConnection_write_withoutResults(t *testing.T) {
	connection, peer, _ := connectToPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer.lock.Lock()
	peer.noResults = true
	peer.lock.Unlock()

	writeBuilder := connection.WriteRequestBuilder()
	writeBuilder.AddTagAddress("int32", peerTags["int32"], int32(1))
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	assert.Equal(t, "INTERNAL_ERROR", writeResult.GetResponse().GetResponseCode("int32").GetName())
}

// The close closes the session and then the channel on the server before the transport, does not
// wait for an answer to CloseSecureChannel, which the server never sends, and ends the keepalive.
func TestConnection_close_withAPeer(t *testing.T) {
	connection, peer, transportInstance := connectToPeer(t)
	require.True(t, connection.channel.keepAliveIndicator.Load(), "the keepalive runs")

	start := time.Now()
	require.NoError(t, connection.Close())
	assert.Less(t, time.Since(start), 3*time.Second, "the close does not run into its timeout")
	assert.False(t, connection.IsConnected())
	assert.False(t, transportInstance.IsConnected())
	assert.False(t, connection.channel.keepAliveIndicator.Load(), "the keepalive has ended")
	assert.Equal(t, []string{"Hello", "OpenSecureChannel", "CreateSession", "ActivateSession", "CloseSession", "CloseSecureChannel"}, peer.saw())
}

// Without awaitSetupComplete (as the driver test runner connects) the connect returns at once and
// the setup goes on; once it is done the connection stays up. The setup used to wait for a result
// it is not given in that mode, ran into the connect timeout and then stopped the codec.
func TestConnection_connect_withoutAwaitingTheSetup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	connection, peer, _ := newPeerConnection(t, newOpcuaPeer(t))
	connection.driverContext.awaitSetupComplete = false
	connection.connectTimeout = 300 * time.Millisecond

	require.NoError(t, connection.Connect(ctx))
	require.Eventually(t, func() bool { return len(peer.saw()) == 4 }, 3*time.Second, 10*time.Millisecond, "the setup runs: %v", peer.saw())
	time.Sleep(2 * connection.connectTimeout)
	assert.True(t, connection.messageCodec.IsRunning(), "the codec runs after the connect timeout")

	peer.lock.Lock()
	peer.values["Int32"] = readWriteModel.NewVariantInt32(false, false, nil, nil, nil, []int32{7})
	peer.lock.Unlock()
	response := readFromPeer(t, ctx, connection, map[string]string{"int32": peerTags["int32"]})
	assert.Equal(t, int32(7), response.GetValue("int32").GetInt32())
	require.NoError(t, connection.Close())
}

// The channel is renewed before its lifetime ends, as in plc4j: a Renew of the open channel. The
// server counts the renewal in its sequence numbers, and requests after it still work. The renewal
// used to ask for a new channel (Issue, channel id 0) and did not take the sequence number of its
// answer, so every later request failed.
func TestConnection_renewsTheChannel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newOpcuaPeer(t)
	peer.lifetime = 400
	connection, _, _ := newPeerConnection(t, peer)
	connection.channel.configuration.MinChannelLifetime = 100
	require.NoError(t, connection.Connect(ctx))
	peer.lock.Lock()
	peer.values["Int32"] = readWriteModel.NewVariantInt32(false, false, nil, nil, nil, []int32{7})
	peer.lock.Unlock()

	require.Eventually(t, func() bool { return len(peer.saw()) >= 5 }, 3*time.Second, 10*time.Millisecond, "a renewal: %v", peer.saw())
	assert.Equal(t, "RenewSecureChannel", peer.saw()[4])
	response := readFromPeer(t, ctx, connection, map[string]string{"int32": peerTags["int32"]})
	require.Equal(t, "OK", response.GetResponseCode("int32").GetName())
	assert.Equal(t, int32(7), response.GetValue("int32").GetInt32())
	require.NoError(t, connection.Close())
}

// A server that answers with an Error message fails the connect at once, with its reason; the
// connect used to wait for an answer to OpenSecureChannel until its timeout.
func TestConnection_connect_failsOnAnErrorMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newOpcuaPeer(t)
	peer.errorOnOpen = true
	connection, _, _ := newPeerConnection(t, peer)

	start := time.Now()
	err := connection.Connect(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no certificate for provided thumbprint")
	assert.Less(t, time.Since(start), 3*time.Second, "the connect does not run into its timeout")
	assert.Eventually(t, func() bool { return !connection.messageCodec.IsRunning() }, 3*time.Second, 10*time.Millisecond, "the codec is stopped")
	require.NoError(t, connection.Close())
}

// A lifetime the server gives that is shorter than min-channel-lifetime-ms is raised to it, as in
// plc4j: the channel is not renewed over and over.
func TestConnection_raisesAShortChannelLifetime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newOpcuaPeer(t)
	peer.lifetime = 1
	connection, _, _ := newPeerConnection(t, peer)
	require.Equal(t, DEFAULT_MIN_CONNECTION_LIFETIME, connection.channel.configuration.MinChannelLifetime)
	require.NoError(t, connection.Connect(ctx))
	time.Sleep(300 * time.Millisecond)
	assert.NotContains(t, peer.saw(), "RenewSecureChannel")
	assert.Equal(t, DEFAULT_MIN_CONNECTION_LIFETIME, connection.channel.lifetime.Load())
	require.NoError(t, connection.Close())
}
