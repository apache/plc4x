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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
)

// The supported security policies need no opt-in any more; the ones that need SHA-1 signatures
// or RSA PKCS #1 v1.5 encryption are refused, opt-in or not. message-security says Sign or
// SignAndEncrypt, and None does not go with a security policy.
func TestParseFromOptions_securityPolicyAndMessageSecurity(t *testing.T) {
	for _, test := range []struct {
		policy, messageSecurity string
		allowUnverified         bool
		expectedPolicy          string
		expectedMode            readWriteModel.MessageSecurityMode
		refused                 string
	}{
		{policy: "None", expectedPolicy: "None", expectedMode: modeNone},
		{policy: "basic256sha256", expectedPolicy: "Basic256Sha256", expectedMode: modeSignAndEncrypt},
		{policy: "Basic256Sha256", messageSecurity: "SIGN", expectedPolicy: "Basic256Sha256", expectedMode: modeSign},
		{policy: "Basic256Sha256", messageSecurity: "sign_encrypt", expectedPolicy: "Basic256Sha256", expectedMode: modeSignAndEncrypt},
		{policy: "Aes128_Sha256_RsaOaep", expectedPolicy: "Aes128_Sha256_RsaOaep", expectedMode: modeSignAndEncrypt},
		{policy: "Aes256_Sha256_RsaPss", messageSecurity: "SIGN", expectedPolicy: "Aes256_Sha256_RsaPss", expectedMode: modeSign},
		{policy: "Basic256Sha256", messageSecurity: "NONE", refused: "message-security NONE"},
		{policy: "Basic256Sha256", messageSecurity: "ENCRYPT", refused: "not known"},
		{policy: "Basic128Rsa15", refused: "PKCS #1 v1.5"},
		{policy: "Basic128Rsa15", allowUnverified: true, refused: "PKCS #1 v1.5"},
		{policy: "Basic256", allowUnverified: true, refused: "SHA-1"},
		{policy: "Basic512", refused: "not known"},
	} {
		t.Run(test.policy+"/"+test.messageSecurity, func(t *testing.T) {
			options := map[string][]string{"security-policy": {test.policy}}
			if test.messageSecurity != "" {
				options["message-security"] = []string{test.messageSecurity}
			}
			if test.allowUnverified {
				options["allow-unverified-security-policies"] = []string{"true"}
			}
			configuration, err := ParseFromOptions(zerolog.Nop(), options)
			if test.refused != "" {
				assert.ErrorContains(t, err, test.refused)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.expectedPolicy, configuration.SecurityPolicy)
			assert.Equal(t, test.expectedMode, configuration.messageSecurityMode())
		})
	}
}

// channel-lifetime-ms is the lifetime asked for, min-channel-lifetime-ms the shortest one taken from
// the server, both by default those of plc4j; 0 is refused.
func TestParseFromOptions_channelLifetime(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, uint32(3600000), configuration.ChannelLifetime)
	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"channel-lifetime-ms": {"60000"}})
	require.NoError(t, err)
	assert.Equal(t, uint32(60000), configuration.ChannelLifetime)
	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"channel-lifetime-ms": {"0"}})
	assert.Error(t, err)
	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"channel-lifetime-ms": {"4294967296"}})
	assert.Error(t, err)

	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, uint32(5000), configuration.MinChannelLifetime, "plc4j's default")
	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"min-channel-lifetime-ms": {"1000"}})
	require.NoError(t, err)
	assert.Equal(t, uint32(1000), configuration.MinChannelLifetime)
}

func pemBlock(blockType string, bytes []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: bytes})
}

func writeTestFile(t *testing.T, content ...[]byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "client.pem")
	var all []byte
	for _, part := range content {
		all = append(all, part...)
	}
	require.NoError(t, os.WriteFile(file, all, 0o600))
	return file
}

// tls.keystore is a PEM file with the client certificate, the certificates that issued it, and
// its RSA key, unencrypted, PKCS #8 or PKCS #1, in any order.
func TestReadKeyStore(t *testing.T) {
	pairs, err := testCertificates()
	require.NoError(t, err)
	pair, other := pairs[0], pairs[1]
	pkcs8, err := x509.MarshalPKCS8PrivateKey(pair.getKeyPair())
	require.NoError(t, err)
	pkcs1 := x509.MarshalPKCS1PrivateKey(pair.getKeyPair())
	certificate := pemBlock("CERTIFICATE", pair.getCertificate().Raw)
	issuer := pemBlock("CERTIFICATE", other.getCertificate().Raw)

	t.Run("PKCS #8 key after the certificate", func(t *testing.T) {
		ckp, err := readKeyStore(writeTestFile(t, certificate, pemBlock("PRIVATE KEY", pkcs8)))
		require.NoError(t, err)
		assert.True(t, ckp.getKeyPair().Equal(pair.getKeyPair()))
		assert.Equal(t, pair.getCertificate().Raw, ckp.getCertificate().Raw)
		assert.Equal(t, pair.getThumbprint(), ckp.getThumbprint())
		assert.Equal(t, pair.getCertificate().Raw, ckp.getEncodedChain())
	})
	t.Run("PKCS #1 key before the certificate and its issuer", func(t *testing.T) {
		ckp, err := readKeyStore(writeTestFile(t, pemBlock("RSA PRIVATE KEY", pkcs1), certificate, issuer))
		require.NoError(t, err)
		assert.Equal(t, append(append([]byte(nil), pair.getCertificate().Raw...), other.getCertificate().Raw...), ckp.getEncodedChain(),
			"the chain is sent: the certificate, then its issuers")
	})

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecPkcs8, err := x509.MarshalPKCS8PrivateKey(ecKey)
	require.NoError(t, err)
	otherPkcs8, err := x509.MarshalPKCS8PrivateKey(other.getKeyPair())
	require.NoError(t, err)
	for name, test := range map[string]struct {
		content [][]byte
		refused string
	}{
		"an encrypted PKCS #8 key":       {[][]byte{certificate, pemBlock("ENCRYPTED PRIVATE KEY", []byte{1, 2, 3})}, "encrypted"},
		"an encrypted legacy key":        {[][]byte{certificate, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-256-CBC,00"}, Bytes: []byte{1}})}, "encrypted"},
		"the key of another certificate": {[][]byte{certificate, pemBlock("PRIVATE KEY", otherPkcs8)}, "not the one of the private key"},
		"the issuer first":               {[][]byte{issuer, certificate, pemBlock("PRIVATE KEY", pkcs8)}, "not the one of the private key"},
		"an EC key":                      {[][]byte{certificate, pemBlock("PRIVATE KEY", ecPkcs8)}, "not an RSA key"},
		"two keys":                       {[][]byte{certificate, pemBlock("PRIVATE KEY", pkcs8), pemBlock("PRIVATE KEY", pkcs8)}, "more than one"},
		"no key":                         {[][]byte{certificate}, "no private key"},
		"no certificate":                 {[][]byte{pemBlock("PRIVATE KEY", pkcs8)}, "no certificate"},
		"a PKCS #12 store":               {[][]byte{{0x30, 0x82, 0x01, 0x00}}, "PKCS#12"},
		"a broken certificate":           {[][]byte{pemBlock("CERTIFICATE", []byte{0x30, 0x03, 1, 2, 3}), pemBlock("PRIVATE KEY", pkcs8)}, "certificate"},
		"a broken key":                   {[][]byte{certificate, pemBlock("PRIVATE KEY", []byte{0x30, 0x03, 1, 2, 3})}, "cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readKeyStore(writeTestFile(t, test.content...))
			assert.ErrorContains(t, err, test.refused)
		})
	}
	_, err = readKeyStore(filepath.Join(t.TempDir(), "missing.pem"))
	assert.Error(t, err)
}

// Without tls.keystore the client certificate is generated: with cert-directory once, kept there
// for the owner only and read again the next time, without it for the connection only.
func TestConfiguration_loadClientCertificate(t *testing.T) {
	t.Run("from tls.keystore", func(t *testing.T) {
		pairs, err := testCertificates()
		require.NoError(t, err)
		pkcs8, err := x509.MarshalPKCS8PrivateKey(pairs[0].getKeyPair())
		require.NoError(t, err)
		configuration := Configuration{KeyStoreFile: writeTestFile(t, pemBlock("CERTIFICATE", pairs[0].getCertificate().Raw), pemBlock("PRIVATE KEY", pkcs8))}
		require.NoError(t, configuration.loadClientCertificate())
		assert.Equal(t, pairs[0].getThumbprint(), configuration.Ckp.getThumbprint())
	})
	t.Run("a broken tls.keystore is an error, not a generated certificate", func(t *testing.T) {
		configuration := Configuration{KeyStoreFile: writeTestFile(t, []byte("nothing")), CertDirectory: t.TempDir()}
		assert.Error(t, configuration.loadClientCertificate())
		assert.Nil(t, configuration.Ckp)
	})
	t.Run("kept in cert-directory", func(t *testing.T) {
		directory := filepath.Join(t.TempDir(), "certs")
		first := Configuration{CertDirectory: directory}
		require.NoError(t, first.loadClientCertificate())
		require.NotNil(t, first.Ckp)
		info, err := os.Stat(filepath.Join(directory, generatedCertificateFile))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		info, err = os.Stat(directory)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

		second := Configuration{CertDirectory: directory}
		require.NoError(t, second.loadClientCertificate())
		assert.Equal(t, first.Ckp.getThumbprint(), second.Ckp.getThumbprint(), "the same certificate the next time")
	})
	t.Run("a broken file in cert-directory is an error, not overwritten", func(t *testing.T) {
		directory := t.TempDir()
		file := filepath.Join(directory, generatedCertificateFile)
		require.NoError(t, os.WriteFile(file, []byte("broken"), 0o600))
		configuration := Configuration{CertDirectory: directory}
		assert.Error(t, configuration.loadClientCertificate())
		content, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.Equal(t, "broken", string(content))
	})
	t.Run("generated for the connection", func(t *testing.T) {
		configuration := Configuration{}
		require.NoError(t, configuration.loadClientCertificate())
		require.NotNil(t, configuration.Ckp)
		assert.True(t, configuration.IsEncrypted)
	})
}

// message-security with security policy None has no effect, as in plc4j: a warning says so.
func TestParseFromOptions_messageSecurityWithoutAPolicy(t *testing.T) {
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{"message-security": {"SIGN"}})
	require.NoError(t, err)
	assert.Equal(t, modeNone, configuration.messageSecurityMode())
	assert.Contains(t, logged.String(), "message-security has no effect")
}
