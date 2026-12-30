//go:build integration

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

package opcua_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
)

const (
	// envSecurityDir is the security directory of the server (mounted into the container at
	// /tmp/server/security): the client certificate the tests use is put into its trust list.
	envSecurityDir = "OPCUA_IT_SECURITY_DIR"
	// envServerCertificate is the server's certificate (PEM or DER), exported from its key store.
	envServerCertificate = "OPCUA_IT_SERVER_CERTIFICATE"
)

// secureSetup is what a connection with a security policy needs: the server certificate to pin and
// a client certificate the server trusts, in a PEM key store.
type secureSetup struct {
	serverCertificate string
	keyStore          string
}

// setUpSecurity creates a client certificate and key, writes them to a key store and puts the
// certificate into the server's trust list.
func setUpSecurity(t *testing.T) secureSetup {
	t.Helper()
	securityDir, serverCertificate := os.Getenv(envSecurityDir), os.Getenv(envServerCertificate)
	if securityDir == "" || serverCertificate == "" {
		t.Skipf("%s and %s are not set; see the README", envSecurityDir, envServerCertificate)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	applicationUri, err := url.Parse("urn:apache:plc4x:client")
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	require.NoError(t, err)
	subject := pkix.Name{CommonName: "plc4go integration test " + t.Name()}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment | x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		URIs:                  []*url.URL{applicationUri},
		DNSNames:              []string{"localhost"},
	}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	trusted := filepath.Join(securityDir, "pki", "trusted", "certs", "plc4go-it-"+serial.Text(16)+".der")
	require.NoError(t, os.WriteFile(trusted, certificate, 0o644))
	t.Cleanup(func() { _ = os.Remove(trusted) })

	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	keyStore := filepath.Join(t.TempDir(), "client.pem")
	content := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})
	content = append(content, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})...)
	require.NoError(t, os.WriteFile(keyStore, content, 0o600))
	return secureSetup{serverCertificate: serverCertificate, keyStore: keyStore}
}

func (s secureSetup) parameters(policy, mode string, extra ...string) string {
	parameters := []string{
		"security-policy=" + policy,
		"message-security=" + mode,
		"server-certificate-file=" + s.serverCertificate,
		"tls.keystore=" + s.keyStore,
	}
	return strings.Join(append(parameters, extra...), "&")
}

// readWriteReadBack writes values of a few types, reads them back, and checks them.
func readWriteReadBack(t *testing.T, ctx context.Context, connection plc4go.PlcConnection, text string) {
	t.Helper()
	tags := map[string]string{
		"int32":  "ns=2;s=HelloWorld/ScalarTypes/Int32;DINT",
		"double": "ns=2;s=HelloWorld/ScalarTypes/Double;LREAL",
		"string": "ns=2;s=HelloWorld/ScalarTypes/String;STRING",
	}
	values := map[string]any{"int32": int32(-7654321), "double": 1.5, "string": text}
	writeBuilder := connection.WriteRequestBuilder()
	for name, value := range values {
		writeBuilder.AddTagAddress(name, tags[name], value)
	}
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	for name := range values {
		require.Equal(t, apiModel.PlcResponseCode_OK, writeResult.GetResponse().GetResponseCode(name), "write %s", name)
	}

	readBuilder := connection.ReadRequestBuilder()
	for name, address := range tags {
		readBuilder.AddTagAddress(name, address)
	}
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	require.NoError(t, readResult.GetErr())
	response := readResult.GetResponse()
	for name := range tags {
		require.Equal(t, apiModel.PlcResponseCode_OK, response.GetResponseCode(name), "read %s", name)
	}
	assert.Equal(t, int32(-7654321), response.GetValue("int32").GetInt32())
	assert.Equal(t, 1.5, response.GetValue("double").GetFloat64())
	assert.Equal(t, text, response.GetValue("string").GetString())
}

// Basic256Sha256 with SignAndEncrypt and a username login: connect, write, read back, a value too
// large for one chunk in both directions, a renewal of the channel with new keys, and close.
func TestOpcua_basic256Sha256SignAndEncrypt_username(t *testing.T) {
	skipIfDisabled(t)
	setup := setUpSecurity(t)
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()

	connection := connect(t, ctx, setup.parameters("Basic256Sha256", "SIGN_ENCRYPT",
		"username=user", "password=password1", "channel-lifetime-ms=5000"))
	readWriteReadBack(t, ctx, connection, "Hello encrypted PLC4X")
	// The server takes chunks of 8196 bytes: this goes out, and comes back, in several.
	readWriteReadBack(t, ctx, connection, strings.Repeat("0123456789abcdef", 2048))

	// The driver renews the channel within the lifetime the server gives it, with new keys; a request
	// after that goes out with the new token, which the server only takes from a renewed channel.
	time.Sleep(12 * time.Second)
	readWriteReadBack(t, ctx, connection, "after the renewal")

	require.NoError(t, connection.Close())
	assert.False(t, connection.IsConnected())
}

// A wrong password is refused by the server, over the encrypted channel.
func TestOpcua_basic256Sha256SignAndEncrypt_wrongPassword(t *testing.T) {
	skipIfDisabled(t)
	setup := setUpSecurity(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, err := connectErr(ctx, setup.parameters("Basic256Sha256", "SIGN_ENCRYPT", "username=user", "password=wrong"))
	require.Error(t, err)
}

// The other supported policies and Sign only, anonymous.
func TestOpcua_secured_anonymous(t *testing.T) {
	skipIfDisabled(t)
	setup := setUpSecurity(t)
	for _, test := range []struct{ policy, mode string }{
		{"Basic256Sha256", "SIGN"},
		{"Aes128_Sha256_RsaOaep", "SIGN_ENCRYPT"},
		{"Aes256_Sha256_RsaPss", "SIGN_ENCRYPT"},
		{"Aes256_Sha256_RsaPss", "SIGN"},
	} {
		t.Run(test.policy+"/"+test.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			connection := connect(t, ctx, setup.parameters(test.policy, test.mode))
			readWriteReadBack(t, ctx, connection, "Hello "+test.policy)
			require.NoError(t, connection.Close())
		})
	}
}

// A server certificate other than the one of server-certificate-file fails the connect.
func TestOpcua_secured_otherServerCertificate(t *testing.T) {
	skipIfDisabled(t)
	setup := setUpSecurity(t)
	other := setUpSecurity(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	// The client's own certificate stands in for a server certificate that is not the server's.
	otherCertificate := filepath.Join(t.TempDir(), "other.pem")
	content, err := os.ReadFile(other.keyStore)
	require.NoError(t, err)
	block, _ := pem.Decode(content)
	require.NoError(t, os.WriteFile(otherCertificate, pem.EncodeToMemory(block), 0o600))
	setup.serverCertificate = otherCertificate
	_, err = connectErr(ctx, setup.parameters("Basic256Sha256", "SIGN_ENCRYPT"))
	require.Error(t, err)
}

// Security policy None with a username and a trusted server certificate: the server offers its
// UserName token policy there only with Basic128Rsa15 (RSA PKCS #1 v1.5), which the driver does not
// encrypt with, so the connect fails before a password goes out. (Its discovery path, which offers
// Basic256, takes no session.) The encryption of a password on such a channel is tested with a
// scripted server in the driver's own tests.
func TestOpcua_none_usernameIsRefusedForBasic128Rsa15(t *testing.T) {
	skipIfDisabled(t)
	setup := setUpSecurity(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	_, err := connectErr(ctx, "username=user&password=password1&server-certificate-file="+setup.serverCertificate)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Basic128Rsa15")
}
