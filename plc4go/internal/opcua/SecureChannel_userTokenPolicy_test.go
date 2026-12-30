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
	"crypto/sha256"
	"hash"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
)

// The password is encrypted with the asymmetric encryption algorithm of the user token's security
// policy, and the token names that algorithm, as in plc4j.
func TestSecureChannel_getIdentityToken_encryptsWithTheTokensSecurityPolicy(t *testing.T) {
	for policy, want := range map[string]struct {
		algorithm string
		hash      func() hash.Hash
	}{
		"Basic256":              {"http://www.w3.org/2001/04/xmlenc#rsa-oaep", sha1.New},
		"Basic256Sha256":        {"http://www.w3.org/2001/04/xmlenc#rsa-oaep", sha1.New},
		"Aes128_Sha256_RsaOaep": {"http://www.w3.org/2001/04/xmlenc#rsa-oaep", sha1.New},
		"Aes256_Sha256_RsaPss":  {"http://opcfoundation.org/UA/security#rsa-oaep-sha2-256", sha256.New},
	} {
		t.Run(policy, func(t *testing.T) {
			key, certificate := newServerCertificate(t)
			configuration := passwordConfiguration(false)
			configuration.verifier = trusting(certificate)
			channel := newCredentialsTestChannel(zerolog.Nop(), configuration, certificate)

			token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"),
				securityPolicyUriPrefix+policy)

			require.NoError(t, err)
			userNameToken := token.GetBody().(readWriteModel.UserNameIdentityToken)
			assert.Equal(t, want.algorithm, *userNameToken.GetEncryptionAlgorithm().GetStringValue())
			decrypted, err := rsa.DecryptOAEP(want.hash(), nil, key, userNameToken.GetPassword().GetStringValue(), nil)
			require.NoError(t, err)
			assert.Contains(t, string(decrypted), credentialsTestPassword)
		})
	}
}

// A user token policy with security policy None has the password sent as it is: only with
// allow-insecure-credentials, also when the server certificate is trusted, as in plc4j.
func TestSecureChannel_getIdentityToken_refusesAnUnencryptedPasswordWithoutTheOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(certificate)
	channel := newCredentialsTestChannel(zerolog.Nop(), configuration, certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), securityPolicyNoneUri)

	require.ErrorIs(t, err, errPlaintextCredentials)
	assert.Contains(t, err.Error(), "allow-insecure-credentials=true", "the error names the way out")
	assert.Nil(t, token)
}

func TestSecureChannel_getIdentityToken_sendsAnUnencryptedPasswordWithTheOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	var logged bytes.Buffer
	channel := newCredentialsTestChannel(zerolog.New(&logged), passwordConfiguration(true), certificate)

	token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), securityPolicyNoneUri)

	require.NoError(t, err)
	userNameToken := token.GetBody().(readWriteModel.UserNameIdentityToken)
	assert.Equal(t, credentialsTestPassword, string(userNameToken.GetPassword().GetStringValue()),
		"the password alone, without length prefix or nonce")
	assert.Nil(t, userNameToken.GetEncryptionAlgorithm().GetStringValue(), "no encryption algorithm")
	assert.Contains(t, logged.String(), `"level":"warn"`, "the opt-in is reported")
	assert.NotContains(t, logged.String(), credentialsTestPassword)
}

// Basic128Rsa15 encrypts with RSA PKCS #1 v1.5, which this driver does not use; it fails instead
// of encrypting with another algorithm than the token names.
func TestSecureChannel_getIdentityToken_refusesAnUnsupportedTokenSecurityPolicy(t *testing.T) {
	_, certificate := newServerCertificate(t)
	channel := newCredentialsTestChannel(zerolog.Nop(), passwordConfiguration(true), certificate)

	for _, policy := range []string{securityPolicyUriPrefix + "Basic128Rsa15", "urn:unknown"} {
		token, err := channel.getIdentityToken(readWriteModel.UserTokenType_userTokenTypeUserName, new("username"), policy)

		require.Error(t, err, policy)
		assert.Contains(t, err.Error(), "not supported")
		assert.Nil(t, token)
	}
}

// The selected user token names its own security policy; without one the endpoint's applies.
// Among user token policies of the same type, one that encrypts the password is kept over one
// that does not, whichever comes first, and Basic128Rsa15, which fails the connection here, over
// None, which would send the password in a weaker form than plc4j does.
func TestSecureChannel_selectEndpoint_userTokenSecurityPolicy(t *testing.T) {
	_, certificate := newServerCertificate(t)
	for name, test := range map[string]struct {
		tokenSecurityPolicies []string
		want                  string
	}{
		"the token's own":                     {[]string{basic256Sha256Uri}, basic256Sha256Uri},
		"the endpoint's when it names none":   {[]string{""}, securityPolicyNoneUri},
		"the endpoint's for an unknown one":   {[]string{"urn:unknown"}, securityPolicyNoneUri},
		"an encrypting one before None":       {[]string{basic256Sha256Uri, securityPolicyNoneUri}, basic256Sha256Uri},
		"an encrypting one after None":        {[]string{securityPolicyNoneUri, basic256Sha256Uri}, basic256Sha256Uri},
		"an encrypting one after the absent":  {[]string{"", basic256Sha256Uri}, basic256Sha256Uri},
		"a supported one after Basic128Rsa15": {[]string{basic256Sha256Uri, securityPolicyUriPrefix + "Basic128Rsa15"}, basic256Sha256Uri},
		"Basic128Rsa15 before None":           {[]string{securityPolicyUriPrefix + "Basic128Rsa15", securityPolicyNoneUri}, securityPolicyUriPrefix + "Basic128Rsa15"},
		"Basic128Rsa15 after None":            {[]string{securityPolicyNoneUri, securityPolicyUriPrefix + "Basic128Rsa15"}, securityPolicyUriPrefix + "Basic128Rsa15"},
		"the last of equals":                  {[]string{securityPolicyUriPrefix + "Basic256", basic256Sha256Uri}, basic256Sha256Uri},
	} {
		t.Run(name, func(t *testing.T) {
			configuration := passwordConfiguration(false)
			configuration.Port = credentialsTestPort
			channel := newCredentialsTestChannel(zerolog.Nop(), configuration, certificate)

			// A choice left from an earlier session does not count.
			channel.policyId = readWriteModel.NewPascalString(new("earlier"))
			channel.tokenType = readWriteModel.UserTokenType_userTokenTypeUserName
			channel.userTokenSecurityPolicy = securityPolicyUriPrefix + "Aes256_Sha256_RsaPss"
			channel.selectEndpoint(createSessionResponse(certificate, readWriteModel.UserTokenType_userTokenTypeUserName,
				"username", test.tokenSecurityPolicies...).GetServerEndpoints())

			require.NotNil(t, channel.policyId)
			assert.Equal(t, test.want, channel.userTokenSecurityPolicy)
		})
	}
}

// End to end: a server whose user token policy has security policy None gets no ActivateSession
// request without allow-insecure-credentials, and the connect fails with the reason.
func TestSecureChannel_activateSession_refusesAnUnencryptedPasswordWithoutTheOptIn(t *testing.T) {
	_, certificate := newServerCertificate(t)
	configuration := passwordConfiguration(false)
	configuration.verifier = trusting(certificate)

	written, connectErr, _ := activateSession(t, configuration,
		createSessionResponse(certificate, readWriteModel.UserTokenType_userTokenTypeUserName, "username", ""))

	require.Error(t, connectErr)
	assert.True(t, errors.Is(connectErr, errPlaintextCredentials), "with the reason: %v", connectErr)
	assert.Empty(t, written, "no ActivateSession request reaches the server")
}

// anonymousEndpoint is an endpoint at the test address with the given security policy and message
// security mode that offers anonymous access and names certificate.
func anonymousEndpoint(policyUri string, mode readWriteModel.MessageSecurityMode, certificate []byte) readWriteModel.EndpointDescription {
	nullString := readWriteModel.NewPascalString(nil)
	server := readWriteModel.NewApplicationDescription(nullString, nullString,
		readWriteModel.NewLocalizedText(false, false, nil, nil),
		readWriteModel.ApplicationType_applicationTypeServer, nullString, nullString, []readWriteModel.PascalString{})
	return readWriteModel.NewEndpointDescription(
		readWriteModel.NewPascalString(new("opc.tcp://127.0.0.1:"+credentialsTestPort)),
		server,
		byteString(certificate),
		mode,
		readWriteModel.NewPascalString(new(policyUri)),
		[]readWriteModel.UserTokenPolicy{
			readWriteModel.NewUserTokenPolicy(readWriteModel.NewPascalString(new("anonymous")), readWriteModel.UserTokenType_userTokenTypeAnonymous, nullString, nullString, nullString),
		},
		nullString,
		0,
	)
}

// Only an endpoint with both the security policy and the message security mode of the channel is
// selected, as in plc4j; one with either alone would give a session with less protection than
// the configuration asked for.
func TestSecureChannel_selectEndpoint_takesOnlyTheSecurityOfTheChannel(t *testing.T) {
	signAndEncrypt := readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
	sign := readWriteModel.MessageSecurityMode_messageSecurityModeSign
	none := readWriteModel.MessageSecurityMode_messageSecurityModeNone
	for name, test := range map[string]struct {
		encrypted bool
		policyUri string
		mode      readWriteModel.MessageSecurityMode
		selected  bool
	}{
		"Basic256Sha256 channel, same policy and mode":    {true, basic256Sha256Uri, signAndEncrypt, true},
		"Basic256Sha256 channel, endpoint only signs":     {true, basic256Sha256Uri, sign, false},
		"Basic256Sha256 channel, endpoint with None":      {true, securityPolicyNoneUri, none, false},
		"Basic256Sha256 channel, None with encryption":    {true, securityPolicyNoneUri, signAndEncrypt, false},
		"Basic256Sha256 channel, another policy":          {true, securityPolicyUriPrefix + "Basic256", signAndEncrypt, false},
		"None channel, same policy and mode":              {false, securityPolicyNoneUri, none, true},
		"None channel, endpoint with Basic256Sha256":      {false, basic256Sha256Uri, signAndEncrypt, false},
		"None channel, endpoint with None but encrypting": {false, securityPolicyNoneUri, signAndEncrypt, false},
	} {
		t.Run(name, func(t *testing.T) {
			var channel *SecureChannel
			if test.encrypted {
				channel = encryptedChannel(zerolog.Nop(), rejectingVerifier{}, nil)
			} else {
				channel = newCredentialsTestChannel(zerolog.Nop(), Configuration{SecurityPolicy: "None", Port: credentialsTestPort}, nil)
			}

			channel.selectEndpoint([]readWriteModel.EndpointDescription{anonymousEndpoint(test.policyUri, test.mode, nil)})

			if test.selected {
				require.NotNil(t, channel.policyId)
				assert.Equal(t, "anonymous", *channel.policyId.GetStringValue())
			} else {
				assert.Nil(t, channel.policyId)
			}
		})
	}
}
