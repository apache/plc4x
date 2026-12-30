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
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

const basic256Sha256Uri = "http://opcfoundation.org/UA/SecurityPolicy#Basic256Sha256"

func trusting(certificates ...*x509.Certificate) certificateVerifier {
	roots := x509.NewCertPool()
	for _, certificate := range certificates {
		roots.AddCert(certificate)
	}
	return trustStoreVerifier{roots: roots, now: time.Now}
}

func byteString(der []byte) readWriteModel.PascalByteString {
	if der == nil {
		return readWriteModel.NewPascalByteString(-1, nil)
	}
	return readWriteModel.NewPascalByteString(int32(len(der)), der)
}

// encryptedChannel is a secure channel with security policy Basic256Sha256 opened to channelCertificate.
func encryptedChannel(log zerolog.Logger, verifier certificateVerifier, channelCertificate *x509.Certificate) *SecureChannel {
	configuration := Configuration{SecurityPolicy: "Basic256Sha256", Port: credentialsTestPort, verifier: verifier}
	channel := &SecureChannel{
		configuration:     configuration,
		securityPolicy:    basic256Sha256Uri,
		isEncrypted:       true,
		encryptionHandler: NewEncryptionHandler(log, nil),
		log:               log,
	}
	if channelCertificate != nil {
		channel.senderCertificate = channelCertificate.Raw
	}
	return channel
}

// sessionResponse is a CreateSession response presenting sessionCertificate, with one endpoint of
// the given security policy naming endpointCertificate.
func sessionResponse(sessionCertificate, endpointCertificate []byte, policyUri string) readWriteModel.CreateSessionResponse {
	mode := readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
	if policyUri == securityPolicyNoneUri {
		mode = readWriteModel.MessageSecurityMode_messageSecurityModeNone
	}
	nullString := readWriteModel.NewPascalString(nil)
	server := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nullString, nullString),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, nil)
	endpoint := readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://127.0.0.1:"+credentialsTestPort)),
		server,
		byteString(endpointCertificate),
		mode,
		readWriteModel.NewPascalString(new(policyUri)),
		[]readWriteModel.UserTokenPolicy{
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("anonymous")), readWriteModel.UserTokenType_userTokenTypeAnonymous, nullString, nullString, nullString),
		},
		nullString,
		0,
	)
	return readWriteModel.NewCreateSessionResponse(
		readWriteModel.NewResponseHeader(0, 0, readWriteModel.NewStatusCode(0),
			readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
			nil, NULL_EXTENSION_OBJECT),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdTwoByte(0)),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdTwoByte(0)),
		120000,
		readWriteModel.NewPascalByteString(int32(len(testServerNonce)), testServerNonce),
		byteString(sessionCertificate),
		[]readWriteModel.EndpointDescription{endpoint},
		nil,
		readWriteModel.NewSignatureData(nullString, readWriteModel.NewPascalByteString(-1, nil)),
		0,
	)
}

func openResponse(senderCertificate []byte) readWriteModel.OpcuaOpenResponse {
	return readWriteModel.NewOpcuaOpenResponse(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewOpenChannelMessageResponse(1, readWriteModel.NewPascalString(new(basic256Sha256Uri)), byteString(senderCertificate), byteString(nil)),
		readWriteModel.NewBinaryPayload(readWriteModel.NewSequenceHeader(1, 1), nil),
	)
}

// On a channel with a security policy other than None, the certificate of the CreateSession
// response is the one the channel was opened to, it is trusted, and it is adopted.
func TestSecureChannel_adoptSessionCertificate_acceptsTheChannelsTrustedCertificate(t *testing.T) {
	server := newTestServer(t, nil)
	channel := encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)

	require.NoError(t, channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, server.certificate.Raw, basic256Sha256Uri)))

	assert.Equal(t, server.certificate.Raw, channel.encryptionHandler.serverCertificate.Raw)
}

// A certificate other than the channel's is refused, even a trusted one.
func TestSecureChannel_adoptSessionCertificate_refusesAnotherCertificateThanTheChannels(t *testing.T) {
	server := newTestServer(t, nil)
	other := newTestServer(t, nil)
	channel := encryptedChannel(zerolog.Nop(), trusting(server.certificate, other.certificate), server.certificate)

	err := channel.adoptSessionCertificate(sessionResponse(other.certificate.Raw, other.certificate.Raw, basic256Sha256Uri))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not the one the secure channel was opened to")
	assert.Nil(t, channel.encryptionHandler.serverCertificate, "nothing is adopted")
}

func TestSecureChannel_adoptSessionCertificate_refusesAnUntrustedCertificate(t *testing.T) {
	server := newTestServer(t, nil)
	channel := encryptedChannel(zerolog.Nop(), rejectingVerifier{}, server.certificate)

	err := channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, server.certificate.Raw, basic256Sha256Uri))

	require.ErrorIs(t, err, errNoTrustAnchor)
	assert.Contains(t, err.Error(), "not trusted")
}

func TestSecureChannel_adoptSessionCertificate_refusesNoCertificateOnAnEncryptedChannel(t *testing.T) {
	server := newTestServer(t, nil)
	channel := encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)

	assert.Error(t, channel.adoptSessionCertificate(sessionResponse(nil, nil, basic256Sha256Uri)))
}

// The endpoint the session is for names the channel's certificate, or none at all.
func TestSecureChannel_adoptSessionCertificate_checksTheEndpointCertificate(t *testing.T) {
	server := newTestServer(t, nil)
	other := newTestServer(t, nil)

	channel := encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)
	err := channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, other.certificate.Raw, basic256Sha256Uri))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "opc.tcp://127.0.0.1:"+credentialsTestPort)

	channel = encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)
	assert.NoError(t, channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, nil, basic256Sha256Uri)), "an endpoint naming none")

	channel = encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)
	assert.NoError(t, channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, other.certificate.Raw,
		"http://opcfoundation.org/UA/SecurityPolicy#None")), "an endpoint of another security policy is not the one the session is for")
}

// On a channel with security policy None, the certificate is adopted unchecked: only a password
// that is about to be encrypted to it needs it trusted. A server may also send none at all.
func TestSecureChannel_adoptSessionCertificate_checksNothingOnAChannelWithSecurityPolicyNone(t *testing.T) {
	server := newTestServer(t, nil)
	channel := newCredentialsTestChannel(zerolog.Nop(), Configuration{SecurityPolicy: "None"}, nil)

	require.NoError(t, channel.adoptSessionCertificate(sessionResponse(server.certificate.Raw, nil, basic256Sha256Uri)))
	assert.Equal(t, server.certificate.Raw, channel.encryptionHandler.serverCertificate.Raw)

	channel = newCredentialsTestChannel(zerolog.Nop(), Configuration{SecurityPolicy: "None"}, nil)
	assert.NoError(t, channel.adoptSessionCertificate(sessionResponse(nil, nil, basic256Sha256Uri)))
	require.NoError(t, channel.adoptSessionCertificate(sessionResponse([]byte{1, 2, 3}, nil, basic256Sha256Uri)), "bytes that are no certificate")
	_, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)
	assert.Error(t, err, "and no password is encrypted to them")

	encrypted := encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)
	assert.Error(t, encrypted.adoptSessionCertificate(sessionResponse([]byte{1, 2, 3}, nil, basic256Sha256Uri)), "unlike on an encrypted channel")
}

func TestSecureChannel_checkOpenResponseCertificate(t *testing.T) {
	server := newTestServer(t, nil)
	other := newTestServer(t, nil)
	channel := encryptedChannel(zerolog.Nop(), trusting(server.certificate), server.certificate)

	assert.NoError(t, channel.checkOpenResponseCertificate(openResponse(server.certificate.Raw)))
	err := channel.checkOpenResponseCertificate(openResponse(other.certificate.Raw))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OpenSecureChannel")
	assert.Error(t, channel.checkOpenResponseCertificate(openResponse(nil)))

	unencrypted := newCredentialsTestChannel(zerolog.Nop(), Configuration{SecurityPolicy: "None"}, nil)
	assert.NoError(t, unencrypted.checkOpenResponseCertificate(openResponse(nil)), "nothing to compare on a None channel")
}

// runConnectStep runs one step of the connect on a running codec over a test transport, as
// activateSession does, after prepare has adjusted the channel.
func runConnectStep(t *testing.T, configuration Configuration, prepare func(channel *SecureChannel),
	step func(channel *SecureChannel, connection *Connection, okChan chan struct{}, errChan chan error)) (written []byte, connectErr error, transportInstance *test.TransportInstance) {
	t.Helper()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance = test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	recorder := &writeRecorder{}
	transportInstance.SetWriteInterceptor(recorder.record)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, codec.Connect(t.Context()))
	t.Cleanup(func() { _ = codec.Disconnect() })

	configuration.Host = "127.0.0.1"
	configuration.Port = credentialsTestPort
	connection := NewConnection(codec, configuration, NewDriverContext(configuration), NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))
	prepare(connection.channel)

	okChan := make(chan struct{}, 1)
	errChan := make(chan error, 1)
	connection.channel.goWithRecover(connection, errChan, func() {
		step(connection.channel, connection, okChan, errChan)
	})
	connection.channel.wg.Wait()

	select {
	case connectErr = <-errChan:
	default:
	}
	return recorder.get(), connectErr, transportInstance
}

// A server on a channel with security policy None may send no certificate at all; anonymous
// access needs none, so the session is activated. This used to fail the connect on parsing the
// empty certificate.
func TestSecureChannel_activateSession_anonymousWithoutAServerCertificate(t *testing.T) {
	written, connectErr, _ := activateSession(t, Configuration{SecurityPolicy: "None"},
		sessionResponse(nil, nil, "http://opcfoundation.org/UA/SecurityPolicy#None"))

	require.NoError(t, connectErr)
	assert.NotEmpty(t, written, "the ActivateSession request is sent")
}

// End to end on a channel with security policy None: a username login whose server certificate
// is trusted sends the ActivateSession request without allow-insecure-credentials.
func TestSecureChannel_activateSession_sendsAPasswordToATrustedCertificate(t *testing.T) {
	_, certificate := newServerCertificate(t)
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(certificate)

	written, connectErr, _ := activateSession(t, configuration,
		createSessionResponse(certificate, readWriteModel.UserTokenType_userTokenTypeUserName, "username", basic256Sha256Uri))

	require.NoError(t, connectErr)
	assert.NotEmpty(t, written)
	assert.NotContains(t, string(written), credentialsTestPassword)
}

// A channel with security policy Basic256Sha256 cannot be opened to a certificate it does not
// have: the connect fails with the reason instead of sending anything.
func TestSecureChannel_openSecureChannel_failsWithoutAChannelCertificate(t *testing.T) {
	written, connectErr, transportInstance := runConnectStep(t, basic256Sha256Configuration(t), func(channel *SecureChannel) {}, func(channel *SecureChannel, connection *Connection, okChan chan struct{}, errChan chan error) {
		channel.onConnectOpenSecureChannel(t.Context(), connection, okChan, errChan, nil)
	})

	require.Error(t, connectErr)
	assert.Contains(t, connectErr.Error(), "server-certificate-file")
	assert.Empty(t, written)
	assert.False(t, transportInstance.IsConnected())
}

// With a trust anchor, a password is encrypted to a trusted certificate on a channel with
// security policy None without allow-insecure-credentials, and nothing is warned about.
func TestSecureChannel_getIdentityToken_sendsThePasswordToATrustedCertificate(t *testing.T) {
	server := newTestServer(t, nil)
	var logged bytes.Buffer
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(server.certificate)
	channel := newCredentialsTestChannel(zerolog.New(&logged), configuration, server.certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.NoError(t, err)
	encrypted := token.GetBody().(readWriteModel.UserNameIdentityToken).GetPassword().GetStringValue()
	decrypted, err := rsa.DecryptOAEP(sha1.New(), nil, server.key, encrypted, nil)
	require.NoError(t, err)
	// The length of password and server nonce, then the password, then the server nonce (Part 4, UserNameIdentityToken).
	want := binary.LittleEndian.AppendUint32(nil, uint32(len(credentialsTestPassword)+len(testServerNonce)))
	want = append(append(want, credentialsTestPassword...), testServerNonce...)
	assert.Equal(t, want, decrypted)
	assert.Empty(t, logged.String())
}

// A trust anchor that does not vouch for the certificate: refused, with the reason, without the opt-in.
func TestSecureChannel_getIdentityToken_refusesAnUntrustedCertificate(t *testing.T) {
	trusted := newTestServer(t, nil)
	presented := newTestServer(t, nil)
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(trusted.certificate)
	channel := newCredentialsTestChannel(zerolog.Nop(), configuration, presented.certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.ErrorIs(t, err, errInsecureCredentials)
	assert.Contains(t, err.Error(), "not trusted")
	assert.Nil(t, token)
}

// The issuers the server sent with the CreateSession certificate go into the check.
func TestSecureChannel_getIdentityToken_checksTheWholeChain(t *testing.T) {
	root := newTestCA(t, "root")
	from, to := validNow()
	intermediate := newTestCertificate(t, "intermediate", &root, true, from, to)
	server := newTestServer(t, &intermediate)
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(root.certificate)
	channel := newCredentialsTestChannel(zerolog.Nop(), configuration, nil)
	require.NoError(t, channel.adoptSessionCertificate(sessionResponse(
		append(append([]byte{}, server.certificate.Raw...), intermediate.certificate.Raw...), nil, basic256Sha256Uri)))

	_, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	assert.NoError(t, err)
}

// A username needs no allow-insecure-credentials once something can make the certificate trusted.
func TestParseFromOptions_acceptsAUsernameWithATrustAnchor(t *testing.T) {
	server := newTestServer(t, nil)
	file := writePEM(t, filepath.Join(t.TempDir(), "server.pem"), server.certificate)

	for name, options := range map[string]map[string][]string{
		"tls.trust-store":         {"username": {"operator"}, "tls.trust-store": {file}},
		"server-certificate-file": {"username": {"operator"}, "server-certificate-file": {file}},
		"tls.verify=false":        {"username": {"operator"}, "tls.verify": {"false"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFromOptions(zerolog.Nop(), options)
			assert.NoError(t, err)
		})
	}
}

// With tls.trust-store, a certificate the trust store vouches for still has to name the host
// connected to (OPC UA Part 4, certificate validation, host name): on a channel with security
// policy None the CreateSession certificate arrives unauthenticated, and any certificate the same
// CA issued for another server would otherwise get the password.
func TestSecureChannel_getIdentityToken_refusesATrustedCertificateForAnotherHost(t *testing.T) {
	ca := newTestCA(t, "ca")
	other := newTestServer(t, &ca) // names no host at all, and so not 127.0.0.1
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username":        {credentialsTestUser},
		"password":        {credentialsTestPassword},
		"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)},
	})
	require.NoError(t, err)
	configuration.Host = "127.0.0.1"
	channel := newCredentialsTestChannel(zerolog.Nop(), configuration, nil)
	require.NoError(t, channel.adoptSessionCertificate(sessionResponse(other.certificate.Raw, nil, basic256Sha256Uri)))

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.Error(t, err)
	assert.Nil(t, token)
}

// server-certificate-file pins the server certificate also when tls.trust-store is set: on a
// channel with security policy None, a CreateSession certificate other than the pinned one is not
// encrypted to, even when the trust store vouches for it.
func TestSecureChannel_getIdentityToken_keepsThePinnedCertificateNextToATrustStore(t *testing.T) {
	ca := newTestCA(t, "ca")
	pinned := newTestServer(t, &ca)
	other := newTestServer(t, &ca)
	directory := t.TempDir()
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username":                {credentialsTestUser},
		"password":                {credentialsTestPassword},
		"tls.trust-store":         {writePEM(t, filepath.Join(directory, "ca.pem"), ca.certificate)},
		"server-certificate-file": {writePEM(t, filepath.Join(directory, "server.pem"), pinned.certificate)},
	})
	require.NoError(t, err)
	channel := newCredentialsTestChannel(zerolog.Nop(), configuration, nil)
	channel.senderCertificate = configuration.SenderCertificate

	err = channel.adoptSessionCertificate(sessionResponse(other.certificate.Raw, nil, basic256Sha256Uri))
	var token readWriteModel.ExtensionObject
	if err == nil {
		token, err = channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)
	}

	require.Error(t, err)
	assert.Nil(t, token)
}

// The host checked against tls.trust-store is the host the client connected to, not a host the
// server names in its CreateSession endpoint descriptions (which selectEndpoint reads when
// discovery is disabled).
func TestSecureChannel_activateSession_checksConnectedHostNotEndpointHost(t *testing.T) {
	ca := newTestCA(t, "ca")
	otherHostCert := newTestServerForHosts(t, &ca, []string{"other.example.com"})
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username":        {credentialsTestUser},
		"password":        {credentialsTestPassword},
		"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)},
	})
	require.NoError(t, err)

	nullString := readWriteModel.NewPascalString(nil)
	serverDesc := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nullString, nullString),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, nil)
	endpoint := readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://other.example.com:"+credentialsTestPort)),
		serverDesc,
		byteString(nil),
		readWriteModel.MessageSecurityMode_messageSecurityModeNone,
		readWriteModel.NewPascalString(new(securityPolicyNoneUri)),
		[]readWriteModel.UserTokenPolicy{
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("username")), readWriteModel.UserTokenType_userTokenTypeUserName, nullString, nullString, readWriteModel.NewPascalString(new(basic256Sha256Uri))),
		},
		nullString,
		0,
	)
	response := readWriteModel.NewCreateSessionResponse(
		readWriteModel.NewResponseHeader(0, 0, readWriteModel.NewStatusCode(0),
			readWriteModel.NewDiagnosticInfo(false, false, false, false, false, false, false, nil, nil, nil, nil, nil, nil, nil),
			nil, NULL_EXTENSION_OBJECT),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdTwoByte(0)),
		readWriteModel.NewNodeId(readWriteModel.NewNodeIdTwoByte(0)),
		120000,
		readWriteModel.NewPascalByteString(int32(len(testServerNonce)), testServerNonce),
		byteString(otherHostCert.certificate.Raw),
		[]readWriteModel.EndpointDescription{endpoint},
		nil,
		readWriteModel.NewSignatureData(nullString, byteString(nil)),
		0,
	)

	written, connectErr, _ := activateSession(t, configuration, response)

	require.Error(t, connectErr)
	assert.Empty(t, written)
}

// On a secured channel with tls.trust-store, adoptSessionCertificate also checks the leaf
// certificate against the host connected to.
func TestSecureChannel_adoptSessionCertificate_checksHostOnEncryptedChannel(t *testing.T) {
	ca := newTestCA(t, "ca")
	forOtherHost := newTestServerForHosts(t, &ca, []string{"other.example.com"})
	forConnectedHost := newTestServerForHosts(t, &ca, nil, net.ParseIP("127.0.0.1"))

	channel := encryptedChannel(zerolog.Nop(), trusting(ca.certificate), forOtherHost.certificate)
	channel.host = "127.0.0.1"
	assert.Error(t, channel.adoptSessionCertificate(sessionResponse(forOtherHost.certificate.Raw, forOtherHost.certificate.Raw, basic256Sha256Uri)))

	channel = encryptedChannel(zerolog.Nop(), trusting(ca.certificate), forConnectedHost.certificate)
	channel.host = "127.0.0.1"
	assert.NoError(t, channel.adoptSessionCertificate(sessionResponse(forConnectedHost.certificate.Raw, forConnectedHost.certificate.Raw, basic256Sha256Uri)))
}

// With server-certificate-file configured, a None channel enforces the pin in
// adoptSessionCertificate: another, missing, or unreadable certificate is refused, and the pinned
// one is adopted.
func TestSecureChannel_adoptSessionCertificate_enforcesPinOnNoneChannel(t *testing.T) {
	ca := newTestCA(t, "ca")
	pinned := newTestServer(t, &ca)
	other := newTestServer(t, &ca)
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"server-certificate-file": {writePEM(t, filepath.Join(t.TempDir(), "server.pem"), pinned.certificate)},
	})
	require.NoError(t, err)

	for name, presented := range map[string][]byte{
		"another certificate": other.certificate.Raw,
		"no certificate":      nil,
		"unreadable bytes":    {1, 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			channel := NewSecureChannel(zerolog.Nop(), NewDriverContext(configuration), configuration)
			err := channel.adoptSessionCertificate(sessionResponse(presented, nil, securityPolicyNoneUri))
			require.Error(t, err)
			assert.Nil(t, channel.encryptionHandler.serverCertificate)
		})
	}

	channel := NewSecureChannel(zerolog.Nop(), NewDriverContext(configuration), configuration)
	require.NoError(t, channel.adoptSessionCertificate(sessionResponse(pinned.certificate.Raw, nil, securityPolicyNoneUri)))
	assert.Equal(t, pinned.certificate.Raw, channel.encryptionHandler.serverCertificate.Raw)
}
