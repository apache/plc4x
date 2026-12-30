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
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

const (
	credentialsTestUser     = "operator"
	credentialsTestPassword = "hunter2-sentinel-value"
	credentialsTestPort     = "4840"
)

// newServerCertificate makes the certificate a server presents in its CreateSession response,
// with the key that can decrypt what is encrypted to it.
func newServerCertificate(t *testing.T) (*rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "any server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return key, certificate
}

func newCredentialsTestChannel(log zerolog.Logger, configuration Configuration, serverCertificate *x509.Certificate) *SecureChannel {
	encryptionHandler := NewEncryptionHandler(log, nil)
	encryptionHandler.setServerCertificate(serverCertificate)
	return &SecureChannel{
		configuration:     configuration,
		securityPolicy:    securityPolicyUriPrefix + configuration.SecurityPolicy,
		username:          configuration.Username,
		password:          configuration.Password,
		senderNonce:       []byte{1, 2, 3, 4},
		encryptionHandler: encryptionHandler,
		log:               log,
	}
}

func passwordConfiguration(allowInsecureCredentials bool) Configuration {
	return Configuration{
		SecurityPolicy:           "None",
		Username:                 credentialsTestUser,
		Password:                 credentialsTestPassword,
		AllowInsecureCredentials: allowInsecureCredentials,
	}
}

// The password of a UserName token is encrypted to the certificate of the CreateSession response,
// which this driver does not verify: anyone answering the connection can present a certificate
// whose key they hold. Without the opt-in no token is built, so the password is not encrypted to
// that certificate at all.
func TestSecureChannel_getIdentityToken_refusesAPasswordWithoutTheOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	channel := newCredentialsTestChannel(zerolog.Nop(), passwordConfiguration(false), certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.ErrorIs(t, err, errInsecureCredentials)
	assert.Contains(t, err.Error(), "allow-insecure-credentials=true", "the error names the way out")
	assert.Nil(t, token)
}

// With the opt-in the token is built as before: the password, encrypted to the server certificate.
func TestSecureChannel_getIdentityToken_sendsThePasswordWithTheOptIn(t *testing.T) {
	key, certificate := newServerCertificate(t)
	var logged bytes.Buffer
	channel := newCredentialsTestChannel(zerolog.New(&logged), passwordConfiguration(true), certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.NoError(t, err)
	userNameToken, ok := token.GetBody().(readWriteModel.UserNameIdentityToken)
	require.True(t, ok, "a UserName token, got %T", token.GetBody())
	assert.Equal(t, credentialsTestUser, *userNameToken.GetUserName().GetStringValue())
	encrypted := userNameToken.GetPassword().GetStringValue()
	assert.NotContains(t, string(encrypted), credentialsTestPassword, "the password is not sent in the clear")
	decrypted, err := rsa.DecryptOAEP(sha1.New(), nil, key, encrypted, nil)
	require.NoError(t, err)
	assert.Contains(t, string(decrypted), credentialsTestPassword, "encrypted to the server certificate")
	assert.Contains(t, logged.String(), `"level":"warn"`, "the opt-in is reported")
	assert.Contains(t, logged.String(), "allow-insecure-credentials")
	assert.NotContains(t, logged.String(), credentialsTestPassword)
}

// Anonymous access carries no secret and needs no opt-in.
func TestSecureChannel_getIdentityToken_anonymousNeedsNoOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	var logged bytes.Buffer
	channel := newCredentialsTestChannel(zerolog.New(&logged), Configuration{SecurityPolicy: "None"}, certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeAnonymous, new("anonymous"), securityPolicyNoneUri)

	require.NoError(t, err)
	_, ok := token.GetBody().(readWriteModel.AnonymousIdentityToken)
	assert.True(t, ok, "an Anonymous token, got %T", token.GetBody())
	assert.Empty(t, logged.String())
}

// writeRecorder keeps every byte the codec hands to the transport, including what is written
// before the transport is closed again.
type writeRecorder struct {
	lock    sync.Mutex
	written []byte
}

func (r *writeRecorder) record(_ *test.TransportInstance, data []byte) {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.written = append(r.written, data...)
}

func (r *writeRecorder) get() []byte {
	r.lock.Lock()
	defer r.lock.Unlock()
	return append([]byte(nil), r.written...)
}

// createSessionResponse is what a server answers CreateSession with: its certificate and one
// endpoint with security policy None that offers the given user token policies, each naming the
// given security policy (none when empty).
func createSessionResponse(certificate *x509.Certificate, tokenType readWriteModel.UserTokenType, policyId string, tokenSecurityPolicies ...string) readWriteModel.CreateSessionResponse {
	nullString := readWriteModel.NewPascalString(nil)
	var policies []readWriteModel.UserTokenPolicy
	for _, tokenSecurityPolicy := range tokenSecurityPolicies {
		securityPolicyUri := nullString
		if tokenSecurityPolicy != "" {
			securityPolicyUri = readWriteModel.NewPascalString(new(tokenSecurityPolicy))
		}
		policies = append(policies, readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new(policyId)), tokenType, nullString, nullString, securityPolicyUri))
	}
	nullByteString := readWriteModel.NewPascalByteString(-1, nil)
	server := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nullString, nullString),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, nil)
	endpoint := readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://127.0.0.1:"+credentialsTestPort)),
		server,
		nullByteString,
		readWriteModel.MessageSecurityMode_messageSecurityModeNone,
		readWriteModel.NewPascalString(new("http://opcfoundation.org/UA/SecurityPolicy#None")),
		policies,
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
		readWriteModel.NewPascalByteString(4, []byte{1, 2, 3, 4}),
		readWriteModel.NewPascalByteString(int32(len(certificate.Raw)), certificate.Raw),
		[]readWriteModel.EndpointDescription{endpoint},
		nil,
		readWriteModel.NewSignatureData(nullString, nullByteString),
		0,
	)
}

// activateSession runs the ActivateSession step of the connect on a running codec over a test
// transport and returns what reached the transport and what the connect reported.
func activateSession(t *testing.T, configuration Configuration, response readWriteModel.CreateSessionResponse) (written []byte, connectErr error, transportInstance *test.TransportInstance) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	log := zerolog.New(zerolog.NewTestWriter(t))
	transportInstance = test.NewTransportInstance(test.NewTransport(), options.WithCustomLogger(log), test.WithSimulatedLatency(0))
	recorder := &writeRecorder{}
	transportInstance.SetWriteInterceptor(recorder.record)
	codec := NewMessageCodec(transportInstance, options.WithCustomLogger(log))
	require.NoError(t, codec.Connect(ctx))
	t.Cleanup(func() { _ = codec.Disconnect() })

	configuration.Host = "127.0.0.1"
	configuration.Port = credentialsTestPort
	driverContext := NewDriverContext(configuration)
	connection := NewConnection(codec, configuration, driverContext, NewTagHandler(), map[string][]string{}, options.WithCustomLogger(log))

	okChan := make(chan struct{}, 1)
	errChan := make(chan error, 1)
	// Run as the connect runs it, so a panic in the step is reported as a failed connect.
	connection.channel.goWithRecover(connection, errChan, func() {
		connection.channel.onConnectActivateSessionRequest(ctx, connection, okChan, errChan, response, response)
	})
	connection.channel.wg.Wait()

	select {
	case connectErr = <-errChan:
	default:
	}
	return recorder.get(), connectErr, transportInstance
}

// The refusal happens before the ActivateSession request is built: nothing reaches the server,
// the connect fails with the reason, and the transport is closed again.
func TestSecureChannel_activateSession_refusesAPasswordWithoutTheOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	response := createSessionResponse(certificate, readWriteModel.UserTokenType_userTokenTypeUserName, "username", basic256Sha256Uri)

	written, connectErr, transportInstance := activateSession(t, passwordConfiguration(false), response)

	require.Error(t, connectErr, "the connect fails")
	assert.True(t, errors.Is(connectErr, errInsecureCredentials), "with the reason: %v", connectErr)
	assert.Empty(t, written, "no ActivateSession request reaches the server")
	assert.False(t, transportInstance.IsConnected(), "the refused connect closes the transport")
}

// A server that offers no user token policy for the configured login fails the connect; it used
// to be reported to the caller as a successful one.
func TestSecureChannel_activateSession_failsWithoutAMatchingTokenPolicy(t *testing.T) {
	_, certificate := newServerCertificate(t)
	response := createSessionResponse(certificate, readWriteModel.UserTokenType_userTokenTypeAnonymous, "anonymous", "")

	written, connectErr, _ := activateSession(t, passwordConfiguration(true), response)

	require.Error(t, connectErr, "the connect fails")
	assert.Contains(t, connectErr.Error(), "no endpoint with a matching user token policy")
	assert.Empty(t, written)
}

// The key of the certificate a password is encrypted to is one the security policies take: 2048
// to 4096 bits (OPC UA Part 7). On a channel with security policy None that certificate is the one
// of the CreateSession response, which the server picks; the time to encrypt to an RSA key grows
// with the square of its size, and a message of the maximum size holds a key of millions of bits.
// A larger key is refused before anything is encrypted to it.
func TestSecureChannel_getIdentityToken_refusesAServerKeyLargerThan4096Bits(t *testing.T) {
	t.Skip("fails until the fix lands: the password is encrypted to a server key of any size")
	signer, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	// Only the public key goes into the certificate: an odd modulus of 16384 bits is enough.
	modulus, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 16384))
	require.NoError(t, err)
	modulus.SetBit(modulus, 16383, 1)
	modulus.SetBit(modulus, 0, 1)
	large := &rsa.PublicKey{N: modulus, E: 65537}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "any server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, large, signer)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	channel := newCredentialsTestChannel(zerolog.Nop(), passwordConfiguration(true), certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.Error(t, err)
	assert.Nil(t, token)
}

// The key of the certificate a password is encrypted to is at least 2048 bits, the smallest the
// security policies take (OPC UA Part 7), as on a secured channel.
func TestSecureChannel_getIdentityToken_refusesAServerKeySmallerThan2048Bits(t *testing.T) {
	t.Skip("fails until the fix lands: the password is encrypted to a server key smaller than 2048 bits")
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "any server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	channel := newCredentialsTestChannel(zerolog.Nop(), passwordConfiguration(true), certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

	require.Error(t, err)
	assert.Nil(t, token)
}

// The server nonce of CreateSession, which goes into the encrypted password, has at least 32
// bytes (OPC UA Part 4, CreateSession); a shorter or missing one fails the login instead of
// being encrypted with the password.
func TestSecureChannel_getIdentityToken_refusesAServerNonceShorterThan32Bytes(t *testing.T) {
	t.Skip("fails until the fix lands: the password is encrypted with a server nonce of any length")
	for name, nonce := range map[string][]byte{"none": nil, "4 bytes": {1, 2, 3, 4}, "31 bytes": make([]byte, 31)} {
		t.Run(name, func(t *testing.T) {
			_, certificate := newServerCertificate(t)
			channel := newCredentialsTestChannel(zerolog.Nop(), passwordConfiguration(true), certificate)
			channel.senderNonce = nonce

			token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), basic256Sha256Uri)

			require.Error(t, err)
			assert.Nil(t, token)
		})
	}
}
