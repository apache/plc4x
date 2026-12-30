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
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// securePeer is an OPC UA server with a security policy on a test transport, the server side of
// the secure conversation of the driver: it opens and renews the channel with its own certificate,
// signs CreateSession, checks the client signature of ActivateSession, decrypts the password of a
// UserName token, and answers reads and writes as opcuaPeer does. Every byte goes through the
// channel security of the server role. What it finds wrong it lists in refused.
type securePeer struct {
	*opcuaPeer
	policy *securityPolicy // nil for a channel with security policy None
	// userTokenPolicyUri is the security policy of the UserName token policy offered.
	userTokenPolicyUri string

	key               *rsa.PrivateKey
	certificate       *x509.Certificate
	clientCertificate *x509.Certificate
	security          *channelSecurity

	peerLock    sync.Mutex
	tokenId     uint32
	serverNonce []byte
	userName    string
	password    string
	refused     []string
	// badServerSignature has the peer sign CreateSession wrongly; tamperNextChunk has it flip a
	// bit of the next chunk it sends.
	badServerSignature bool
	tamperNextChunk    bool
	// abortNext has the peer abandon its next answer with an Abort chunk (mode Sign only).
	abortNext bool
	// renewalHeld, if set, holds the answer to a renewal back until it is closed; the peer
	// secures its next answers with the new token at once.
	renewalHeld chan struct{}
	held        sync.WaitGroup
}

func newSecurePeer(t *testing.T, policy *securityPolicy, mode readWriteModel.MessageSecurityMode) *securePeer {
	t.Helper()
	pairs, err := testCertificates()
	require.NoError(t, err)
	client, server := pairs[0], pairs[1]
	var security *channelSecurity
	if policy == nil {
		security, err = newChannelSecurity(zerolog.Nop(), nil, modeNone, nil, nil, nil)
	} else {
		security, err = newChannelSecurity(zerolog.Nop(), policy, mode, server.getKeyPair(), server.getEncodedChain(), client.getCertificate())
	}
	require.NoError(t, err)
	security.server = true
	userTokenPolicyUri := securityPolicyUriPrefix + "Basic256Sha256"
	if policy != nil {
		userTokenPolicyUri = policy.uri
	}
	return &securePeer{
		opcuaPeer:          newOpcuaPeer(t),
		policy:             policy,
		userTokenPolicyUri: userTokenPolicyUri,
		key:                server.getKeyPair(),
		certificate:        server.getCertificate(),
		clientCertificate:  client.getCertificate(),
		security:           security,
	}
}

func (p *securePeer) refusals() []string {
	p.peerLock.Lock()
	defer p.peerLock.Unlock()
	return append([]string(nil), p.refused...)
}

func (p *securePeer) policyUri() string {
	if p.policy == nil {
		return securityPolicyNoneUri
	}
	return p.policy.uri
}

func (p *securePeer) intercept(transportInstance *test.TransportInstance, data []byte) {
	ctx := context.Background()
	frame, err := p.security.decode(data)
	if err != nil {
		p.peerLock.Lock()
		p.refused = append(p.refused, "a chunk of the client")
		p.peerLock.Unlock()
		return
	}
	if frame == nil {
		return
	}
	apu, err := readWriteModel.OpcuaAPUParse(ctx, frame, false, true)
	if err != nil {
		p.record("unparsable")
		return
	}
	switch message := apu.GetMessage().(type) {
	case readWriteModel.OpcuaHelloRequest:
		p.record("Hello")
		own := readWriteModel.NewOpcuaProtocolLimits(8196, 8196, 524544, 64)
		p.security.negotiate(own, message.GetLimits())
		p.send(transportInstance, readWriteModel.NewOpcuaAcknowledgeResponse(readWriteModel.ChunkType_FINAL, VERSION, own))
	case readWriteModel.OpcuaOpenRequest:
		p.open(transportInstance, message)
	case readWriteModel.OpcuaMessageRequest:
		payload := message.GetMessage().(readWriteModel.BinaryPayload)
		request, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx,
			utils.NewReadBufferByteBased(payload.GetPayload(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			p.record("unparsable")
			return
		}
		var body readWriteModel.ExtensionObjectDefinition
		switch request := request.GetBody().(type) {
		case readWriteModel.CreateSessionRequest:
			p.record("CreateSession")
			body = p.createSession(request)
		case readWriteModel.ActivateSessionRequest:
			p.record("ActivateSession")
			body = p.activateSession(request)
		default:
			body = p.answer(request)
		}
		if body == nil {
			return
		}
		p.peerLock.Lock()
		tokenId := p.tokenId
		p.peerLock.Unlock()
		p.send(transportInstance, readWriteModel.NewOpcuaMessageResponse(readWriteModel.ChunkType_FINAL,
			readWriteModel.NewSecurityHeader(7, tokenId),
			readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(0, payload.GetSequenceHeader().GetRequestId()), p.serialize(body))))
	case readWriteModel.OpcuaCloseRequest:
		p.record("CloseSecureChannel")
	default:
		p.record("other")
	}
}

// send secures a message as the channel says and hands its chunks to the client.
func (p *securePeer) send(transportInstance *test.TransportInstance, message readWriteModel.MessagePDU) {
	frame, err := readWriteModel.NewOpcuaAPU(message).Serialize()
	require.NoError(p.t, err)
	chunks, err := p.security.encode(frame)
	require.NoError(p.t, err)
	p.peerLock.Lock()
	if p.tamperNextChunk {
		p.tamperNextChunk = false
		chunks[0][len(chunks[0])-1] ^= 1
	}
	if p.abortNext && len(chunks) == 1 && p.policy != nil && p.security.mode == modeSign {
		// The chunk type is signed with the rest: sign the Abort chunk again.
		p.abortNext = false
		signatureStart := len(chunks[0]) - p.policy.symmetricSignatureSize()
		abort := chunks[0][:signatureStart]
		abort[3] = 'A'
		p.security.lock.Lock()
		mac := hmac.New(p.policy.newHash, p.security.current.sending.signingKey)
		p.security.lock.Unlock()
		mac.Write(abort)
		chunks[0] = mac.Sum(abort)
	}
	p.peerLock.Unlock()
	for _, chunk := range chunks {
		transportInstance.FillReadBuffer(chunk)
	}
}

func (p *securePeer) open(transportInstance *test.TransportInstance, message readWriteModel.OpcuaOpenRequest) {
	payload := message.GetMessage().(readWriteModel.BinaryPayload)
	request, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](context.Background(),
		utils.NewReadBufferByteBased(payload.GetPayload(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
	require.NoError(p.t, err)
	openRequest := request.GetBody().(readWriteModel.OpenSecureChannelRequest)
	p.lock.Lock()
	renewal := p.channelOpen
	p.channelOpen = true
	lifetime := p.lifetime
	p.lock.Unlock()
	if lifetime == 0 {
		lifetime = 3600000
	}
	if renewal {
		p.record("RenewSecureChannel")
	} else {
		p.record("OpenSecureChannel")
	}
	p.peerLock.Lock()
	if openRequest.GetSecurityMode() != p.security.mode {
		p.refused = append(p.refused, "the security mode of OpenSecureChannel")
	}
	if renewal {
		p.tokenId++
	} else {
		p.tokenId = 9
	}
	tokenId := p.tokenId
	p.peerLock.Unlock()

	var clientNonce, serverNonce []byte
	senderCertificate, thumbprint, nonce := NULL_BYTE_STRING, NULL_BYTE_STRING, NULL_BYTE_STRING
	if p.policy != nil {
		clientNonce = openRequest.GetClientNonce().GetStringValue()
		serverNonce = utils.RandomBytes(p.policy.nonceLength)
		nonce = readWriteModel.NewPascalByteString(int32(len(serverNonce)), serverNonce)
		senderCertificate = readWriteModel.NewPascalByteString(int32(len(p.certificate.Raw)), p.certificate.Raw)
		digest := sha1.Sum(p.clientCertificate.Raw)
		thumbprint = readWriteModel.NewPascalByteString(int32(len(digest)), digest[:])
	}
	body := readWriteModel.NewOpenSecureChannelResponse(peerResponseHeader(0), VERSION,
		readWriteModel.NewChannelSecurityToken(7, tokenId, 0, lifetime), nonce)
	frame, err := readWriteModel.NewOpcuaAPU(readWriteModel.NewOpcuaOpenResponse(readWriteModel.ChunkType_FINAL,
		readWriteModel.NewOpenChannelMessageResponse(7, readWriteModel.NewPascalString(new(p.policyUri())), senderCertificate, thumbprint),
		readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(0, payload.GetSequenceHeader().GetRequestId()), p.serialize(body)))).Serialize()
	require.NoError(p.t, err)
	chunks, err := p.security.encode(frame)
	require.NoError(p.t, err)
	// The token is taken up before the client gets the answer, as the client may use it at once.
	require.NoError(p.t, p.security.installToken(7, tokenId, clientNonce, serverNonce))
	p.peerLock.Lock()
	held := p.renewalHeld
	p.peerLock.Unlock()
	if renewal && held != nil {
		p.held.Go(func() {
			<-held
			transportInstance.FillReadBuffer(chunks[0])
		})
		return
	}
	transportInstance.FillReadBuffer(chunks[0])
}

func (p *securePeer) createSession(request readWriteModel.CreateSessionRequest) readWriteModel.ExtensionObjectDefinition {
	p.peerLock.Lock()
	defer p.peerLock.Unlock()
	p.serverNonce = utils.RandomBytes(32)
	signature := readWriteModel.NewSignatureData(NULL_STRING, NULL_BYTE_STRING)
	if p.policy != nil {
		clientCertificate := request.GetClientCertificate().GetStringValue()
		if same, err := sameLeaf(clientCertificate, p.clientCertificate.Raw); err != nil || !same {
			p.refused = append(p.refused, "the client certificate of CreateSession")
		}
		if uri := request.GetClientDescription().GetApplicationUri().GetStringValue(); uri == nil || *uri != p.clientCertificate.URIs[0].String() {
			p.refused = append(p.refused, "the application URI of CreateSession")
		}
		signed, err := p.policy.asymmetricSign(p.key, append(append([]byte(nil), clientCertificate...), request.GetClientNonce().GetStringValue()...))
		require.NoError(p.t, err)
		if p.badServerSignature {
			signed[0] ^= 1
		}
		signature = readWriteModel.NewSignatureData(readWriteModel.NewPascalString(new(p.policy.asymmetricSignatureAlgorithm)),
			readWriteModel.NewPascalByteString(int32(len(signed)), signed))
	}
	nullString := readWriteModel.NewPascalString(nil)
	server := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nil, nil),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, nil)
	certificate := readWriteModel.NewPascalByteString(int32(len(p.certificate.Raw)), p.certificate.Raw)
	endpoint := readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://localhost:"+peerTestPort+"/milo")),
		server,
		certificate,
		p.security.mode,
		readWriteModel.NewPascalString(new(p.policyUri())),
		[]readWriteModel.UserTokenPolicy{
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("anonymous")), readWriteModel.UserTokenType_userTokenTypeAnonymous, nullString, nullString, nullString),
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("username")), readWriteModel.UserTokenType_userTokenTypeUserName, nullString, nullString, readWriteModel.NewPascalString(new(p.userTokenPolicyUri))),
		},
		nullString,
		0,
	)
	return readWriteModel.NewCreateSessionResponse(
		peerResponseHeader(0),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdNumeric(1, 4711)),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdNumeric(1, 4712)),
		120000,
		readWriteModel.NewPascalByteString(int32(len(p.serverNonce)), p.serverNonce),
		certificate,
		[]readWriteModel.EndpointDescription{endpoint},
		nil,
		signature,
		0,
	)
}

func (p *securePeer) activateSession(request readWriteModel.ActivateSessionRequest) readWriteModel.ExtensionObjectDefinition {
	p.peerLock.Lock()
	defer p.peerLock.Unlock()
	if p.policy != nil {
		signature := request.GetClientSignature()
		signed := append(append([]byte(nil), p.certificate.Raw...), p.serverNonce...)
		if signature.GetAlgorithm().GetStringValue() == nil || *signature.GetAlgorithm().GetStringValue() != p.policy.asymmetricSignatureAlgorithm ||
			p.policy.asymmetricVerify(p.clientCertificate.PublicKey.(*rsa.PublicKey), signed, signature.GetSignature().GetStringValue()) != nil {
			p.refused = append(p.refused, "the client signature of ActivateSession")
		}
	}
	if token, ok := request.GetUserIdentityToken().GetBody().(readWriteModel.UserNameIdentityToken); ok {
		p.userName = *token.GetUserName().GetStringValue()
		encryption := userTokenEncryptions[p.userTokenPolicyUri]
		if algorithm := token.GetEncryptionAlgorithm().GetStringValue(); algorithm == nil || *algorithm != encryption.algorithm {
			p.refused = append(p.refused, "the encryption algorithm of the UserName token")
		}
		plain, err := rsa.DecryptOAEP(encryption.oaepHash(), nil, p.key, token.GetPassword().GetStringValue(), nil)
		if err != nil || len(plain) < 4 || int(binary.LittleEndian.Uint32(plain)) != len(plain)-4 || !strings.HasSuffix(string(plain), string(p.serverNonce)) {
			p.refused = append(p.refused, "the password of the UserName token")
		} else {
			p.password = string(plain[4 : len(plain)-len(p.serverNonce)])
		}
	}
	return readWriteModel.NewActivateSessionResponse(peerResponseHeader(requestHandle(request.GetRequestHeader())), NULL_BYTE_STRING, nil, nil)
}

// newSecurePeerConnection is a connection, not yet connected, over a test transport to the peer,
// configured as from a connection string: the server certificate pinned with
// server-certificate-file and the client certificate from tls.keystore.
func newSecurePeerConnection(t *testing.T, peer *securePeer, parameters map[string][]string) *Connection {
	t.Helper()
	directory := t.TempDir()
	serverCertificateFile := filepath.Join(directory, "server.pem")
	require.NoError(t, os.WriteFile(serverCertificateFile, pemBlock("CERTIFICATE", peer.certificate.Raw), 0o600))
	pairs, err := testCertificates()
	require.NoError(t, err)
	key, err := x509.MarshalPKCS8PrivateKey(pairs[0].getKeyPair())
	require.NoError(t, err)
	keyStore := filepath.Join(directory, "client.pem")
	require.NoError(t, os.WriteFile(keyStore, append(pemBlock("CERTIFICATE", pairs[0].getCertificate().Raw), pemBlock("PRIVATE KEY", key)...), 0o600))

	connectionOptions := map[string][]string{"server-certificate-file": {serverCertificateFile}, "tls.keystore": {keyStore}}
	for name, value := range parameters {
		connectionOptions[name] = value
	}
	log := zerolog.New(zerolog.NewTestWriter(t))
	configuration, err := ParseFromOptions(log, connectionOptions)
	require.NoError(t, err)
	if configuration.SecurityPolicy != "None" {
		require.NoError(t, configuration.loadClientCertificate())
	}
	configuration.Host = "localhost"
	configuration.Port = peerTestPort
	configuration.TransportEndpoint = "/milo"
	configuration.Endpoint = "opc.tcp://localhost:" + peerTestPort + "/milo"

	transportInstance := test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	transportInstance.SetWriteInterceptor(peer.intercept)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	driverContext := NewDriverContext(configuration)
	driverContext.awaitSetupComplete = true
	connection := NewConnection(codec, configuration, driverContext, NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))
	t.Cleanup(func() { _ = codec.Disconnect() })
	return connection
}

func writeAndReadBack(t *testing.T, ctx context.Context, connection *Connection, value string) {
	t.Helper()
	writeBuilder := connection.WriteRequestBuilder()
	writeBuilder.AddTagAddress("string", peerTags["string"], value)
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	require.Equal(t, "OK", writeResult.GetResponse().GetResponseCode("string").GetName())
	response := readFromPeer(t, ctx, connection, map[string]string{"string": peerTags["string"]})
	require.Equal(t, "OK", response.GetResponseCode("string").GetName())
	assert.Equal(t, value, response.GetValue("string").GetString())
}

// sendingKeys are the keys the connection sends with now.
func sendingKeys(connection *Connection) symmetricKeys {
	security := connection.channel.codec.security.Load()
	security.lock.Lock()
	defer security.lock.Unlock()
	return security.current.sending
}

func messageSecurityOption(mode readWriteModel.MessageSecurityMode) string {
	if mode == modeSign {
		return "SIGN"
	}
	return "SIGN_ENCRYPT"
}

// A connect with each supported policy, in both modes, with a username: the channel is opened with
// the certificates of both sides, the session signed both ways, the password decrypted by the
// server. A string larger than a chunk is written and read back, in several chunks each way. The
// channel is renewed with new keys, while requests go on, and the close closes session and channel.
func TestConnection_secured_withAPeer(t *testing.T) {
	for _, test := range securedCases() {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			peer := newSecurePeer(t, test.policy, test.mode)
			peer.lifetime = 600
			connection := newSecurePeerConnection(t, peer, map[string][]string{
				"security-policy":         {test.policy.name},
				"message-security":        {messageSecurityOption(test.mode)},
				"username":                {credentialsTestUser},
				"password":                {credentialsTestPassword},
				"min-channel-lifetime-ms": {"100"},
			})
			require.NoError(t, connection.Connect(ctx))
			require.True(t, connection.IsConnected())
			assert.Equal(t, []string{"Hello", "OpenSecureChannel", "CreateSession", "ActivateSession"}, peer.saw()[:4])
			assert.Empty(t, peer.refusals())
			assert.Equal(t, credentialsTestUser, peer.userName)
			assert.Equal(t, credentialsTestPassword, peer.password, "the server decrypted the password")

			// 32000 bytes: several chunks of at most 8196 bytes each way.
			writeAndReadBack(t, ctx, connection, strings.Repeat("0123456789abcdef", 2000))
			keys := sendingKeys(connection)
			require.Eventually(t, func() bool { return slices.Contains(peer.saw(), "RenewSecureChannel") }, 5*time.Second, 10*time.Millisecond, "a renewal: %v", peer.saw())
			assert.Eventually(t, func() bool { return !assert.ObjectsAreEqual(keys, sendingKeys(connection)) }, 5*time.Second, 10*time.Millisecond, "new keys")
			writeAndReadBack(t, ctx, connection, "after the renewal")
			writeAndReadBack(t, ctx, connection, strings.Repeat("after the renewal ", 1000))

			require.NoError(t, connection.Close())
			assert.Contains(t, peer.saw(), "CloseSession")
			assert.Equal(t, "CloseSecureChannel", peer.saw()[len(peer.saw())-1])
			assert.Empty(t, peer.refusals())
		})
	}
}

// Anonymous over an encrypted channel: no password goes out.
func TestConnection_secured_anonymous(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	connection := newSecurePeerConnection(t, peer, map[string][]string{"security-policy": {"Basic256Sha256"}})
	require.NoError(t, connection.Connect(ctx))
	assert.Empty(t, peer.refusals())
	assert.Empty(t, peer.userName)
	writeAndReadBack(t, ctx, connection, "anonymous")
	require.NoError(t, connection.Close())
}

// Security policy None with a username and the server certificate trusted (server-certificate-file):
// the password is encrypted to it as the user token policy says, and the server decrypts it.
func TestConnection_none_usernameToATrustedCertificate(t *testing.T) {
	for _, policy := range supportedSecurityPolicies {
		t.Run(policy.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			peer := newSecurePeer(t, nil, modeNone)
			peer.userTokenPolicyUri = policy.uri
			connection := newSecurePeerConnection(t, peer, map[string][]string{
				"username": {credentialsTestUser},
				"password": {credentialsTestPassword},
			})
			require.NoError(t, connection.Connect(ctx))
			assert.Empty(t, peer.refusals())
			assert.Equal(t, credentialsTestPassword, peer.password, "the server decrypted the password")
			writeAndReadBack(t, ctx, connection, "over None")
			require.NoError(t, connection.Close())
		})
	}
}

// A server that does not prove it holds the key of its certificate fails the connect before
// ActivateSession, at once.
func TestConnection_secured_refusesABadServerSignature(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	peer.badServerSignature = true
	connection := newSecurePeerConnection(t, peer, map[string][]string{
		"security-policy": {"Basic256Sha256"},
		"username":        {credentialsTestUser},
		"password":        {credentialsTestPassword},
	})
	start := time.Now()
	err := connection.Connect(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server signature")
	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Equal(t, []string{"Hello", "OpenSecureChannel", "CreateSession"}, peer.saw(), "no ActivateSession, so no password")
	assert.Empty(t, peer.password)
}

// A chunk that fails the checks of the channel ends the connection at once: the request waiting
// for it fails, with an error that does not say which check, and nothing hangs.
func TestConnection_secured_endsOnAChunkThatFailsTheChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	connection := newSecurePeerConnection(t, peer, map[string][]string{"security-policy": {"Basic256Sha256"}})
	require.NoError(t, connection.Connect(ctx))

	peer.peerLock.Lock()
	peer.tamperNextChunk = true
	peer.peerLock.Unlock()
	start := time.Now()
	readBuilder := connection.ReadRequestBuilder()
	readBuilder.AddTagAddress("int32", peerTags["int32"])
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	assert.Less(t, time.Since(start), 3*time.Second, "the read does not run into its timeout")
	if readResult.GetErr() == nil {
		assert.NotEqual(t, "OK", readResult.GetResponse().GetResponseCode("int32").GetName())
	}
	assert.Eventually(t, func() bool { return !connection.messageCodec.IsRunning() }, 3*time.Second, 10*time.Millisecond, "the connection ends")
	require.NoError(t, connection.Close())
}

// A close while a renewal is in flight: the server already secures its answers with the token it
// issued, so the close waits for the answer that brings that token before it closes the session.
// Canceled instead, the renewal would drop that answer and the answer to CloseSession would fail
// the checks of the channel.
func TestConnection_secured_closeDuringARenewal(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	peer.lifetime = 1000
	held := make(chan struct{})
	peer.renewalHeld = held
	t.Cleanup(peer.held.Wait)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(held) }) }
	defer release()
	connection := newSecurePeerConnection(t, peer, map[string][]string{
		"security-policy":         {"Basic256Sha256"},
		"min-channel-lifetime-ms": {"100"},
	})
	require.NoError(t, connection.Connect(ctx))
	require.Eventually(t, func() bool { return slices.Contains(peer.saw(), "RenewSecureChannel") }, 5*time.Second, 5*time.Millisecond)

	closed := make(chan error, 1)
	go func() { closed <- connection.Close() }()
	// The answer to the renewal comes once the session is closed, or after a while: a close that
	// waits for the renewal sends CloseSession only after that answer.
	sessionClosed := func() bool { return slices.Contains(peer.saw(), "CloseSession") }
	assert.Never(t, sessionClosed, 300*time.Millisecond, 5*time.Millisecond, "CloseSession before the renewal is answered")
	release()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("the close does not end")
	}
	saw := peer.saw()
	assert.Equal(t, []string{"CloseSession", "CloseSecureChannel"}, saw[len(saw)-2:])
	assert.Empty(t, peer.refusals())
}

// A read or a write runs on a goroutine of the connection, which the close waits for: the answer
// can arrive while that goroutine is still on its way out of the send, so the caller may go on
// and close while it runs. A read or a write after the close is refused at once.
func TestConnection_secured_closeWaitsForRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	connection := newSecurePeerConnection(t, peer, map[string][]string{"security-policy": {"Basic256Sha256"}})
	require.NoError(t, connection.Connect(ctx))

	// The next send is answered by the peer and then held in the transport.
	var holdNext atomic.Bool
	held := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(held) }) }
	defer release()
	transportInstance := connection.messageCodec.GetTransportInstance().(*test.TransportInstance)
	transportInstance.SetWriteInterceptor(func(transportInstance *test.TransportInstance, data []byte) {
		peer.intercept(transportInstance, data)
		if holdNext.CompareAndSwap(true, false) {
			<-held
		}
	})

	holdNext.Store(true)
	writeBuilder := connection.WriteRequestBuilder()
	writeBuilder.AddTagAddress("string", peerTags["string"], "held")
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	require.Equal(t, "OK", writeResult.GetResponse().GetResponseCode("string").GetName())

	// The answer is in, the goroutine of the write is still in the send.
	requestsEnded := make(chan struct{})
	go func() {
		connection.wg.Wait()
		close(requestsEnded)
	}()
	assert.Never(t, func() bool {
		select {
		case <-requestsEnded:
			return true
		default:
			return false
		}
	}, 200*time.Millisecond, 5*time.Millisecond, "the goroutine of the write is not waited for")
	release()
	select {
	case <-requestsEnded:
	case <-ctx.Done():
		t.Fatal("the goroutine of the write does not end")
	}

	require.NoError(t, connection.Close())
	readBuilder := connection.ReadRequestBuilder()
	readBuilder.AddTagAddress("int32", peerTags["int32"])
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	require.Error(t, readResult.GetErr())
	assert.Contains(t, readResult.GetErr().Error(), "the connection is closed")
	writeResult = <-writeRequest.Execute(ctx)
	require.Error(t, writeResult.GetErr())
	assert.Contains(t, writeResult.GetErr().Error(), "the connection is closed")
}

// An answer the server abandons (an Abort chunk) fails the request at once, and the connection
// goes on.
func TestConnection_secured_abortedAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := newSecurePeer(t, supportedSecurityPolicies[0], modeSign)
	connection := newSecurePeerConnection(t, peer, map[string][]string{"security-policy": {"Basic256Sha256"}, "message-security": {"SIGN"}})
	require.NoError(t, connection.Connect(ctx))

	peer.peerLock.Lock()
	peer.abortNext = true
	peer.peerLock.Unlock()
	start := time.Now()
	readBuilder := connection.ReadRequestBuilder()
	readBuilder.AddTagAddress("int32", peerTags["int32"])
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	assert.Less(t, time.Since(start), 3*time.Second, "the read does not run into its timeout")
	peer.peerLock.Lock()
	assert.False(t, peer.abortNext, "the answer was abandoned")
	peer.peerLock.Unlock()
	if readResult.GetErr() == nil {
		assert.NotEqual(t, "OK", readResult.GetResponse().GetResponseCode("int32").GetName())
	}
	writeAndReadBack(t, ctx, connection, "after the abort")
	require.NoError(t, connection.Close())
}
