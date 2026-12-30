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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testCertificate is a certificate with the key that signed it or that it was issued for.
type testCertificate struct {
	certificate *x509.Certificate
	key         *rsa.PrivateKey
}

var testSerial = big.NewInt(100)

// newTestCertificate issues a certificate: a CA when isCA, signed by issuer (or by itself when
// issuer is nil), valid from notBefore to notAfter.
func newTestCertificate(t *testing.T, name string, issuer *testCertificate, isCA bool, notBefore, notAfter time.Time, usages ...x509.ExtKeyUsage) testCertificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	testSerial = new(big.Int).Add(testSerial, big.NewInt(1))
	template := &x509.Certificate{
		SerialNumber:          testSerial,
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		ExtKeyUsage:           usages,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	if isCA {
		template.KeyUsage |= x509.KeyUsageCertSign
	}
	parent, signer := template, key
	if issuer != nil {
		parent, signer = issuer.certificate, issuer.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return testCertificate{certificate: certificate, key: key}
}

func validNow() (time.Time, time.Time) {
	return time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
}

func newTestCA(t *testing.T, name string) testCertificate {
	from, to := validNow()
	return newTestCertificate(t, name, nil, true, from, to)
}

func newTestServer(t *testing.T, issuer *testCertificate) testCertificate {
	from, to := validNow()
	return newTestCertificate(t, "server", issuer, false, from, to, x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth)
}

func newTestServerForHosts(t *testing.T, issuer *testCertificate, dnsNames []string, ipAddresses ...net.IP) testCertificate {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	testSerial = new(big.Int).Add(testSerial, big.NewInt(1))
	from, to := validNow()
	template := &x509.Certificate{
		SerialNumber:          testSerial,
		Subject:               pkix.Name{CommonName: "server"},
		DNSNames:              dnsNames,
		IPAddresses:           ipAddresses,
		NotBefore:             from,
		NotAfter:              to,
		BasicConstraintsValid: true,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	parent, signer := template, key
	if issuer != nil {
		parent, signer = issuer.certificate, issuer.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return testCertificate{certificate: certificate, key: key}
}

func writePEM(t *testing.T, file string, certificates ...*x509.Certificate) string {
	t.Helper()
	var content bytes.Buffer
	for _, certificate := range certificates {
		require.NoError(t, pem.Encode(&content, &pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw}))
	}
	require.NoError(t, os.WriteFile(file, content.Bytes(), 0o600))
	return file
}

func verifierFor(t *testing.T, options map[string][]string) (certificateVerifier, Configuration) {
	t.Helper()
	configuration, err := ParseFromOptions(zerolog.Nop(), options)
	require.NoError(t, err)
	return configuration.certificateVerifier(), configuration
}

// A certificate issued by a CA of the trust store is trusted.
func TestCertificateVerifier_trustsACertificateIssuedByATrustedCA(t *testing.T) {
	ca := newTestCA(t, "ca")
	server := newTestServer(t, &ca)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)}})

	assert.NoError(t, verifier.verify([]*x509.Certificate{server.certificate}, ""))
}

// The intermediates the server sends along complete the chain; without them it does not reach the CA.
func TestCertificateVerifier_usesTheIntermediatesTheServerSends(t *testing.T) {
	root := newTestCA(t, "root")
	from, to := validNow()
	intermediate := newTestCertificate(t, "intermediate", &root, true, from, to)
	server := newTestServer(t, &intermediate)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "root.pem"), root.certificate)}})

	assert.NoError(t, verifier.verify([]*x509.Certificate{server.certificate, intermediate.certificate}, ""))
	assert.Error(t, verifier.verify([]*x509.Certificate{server.certificate}, ""))
}

// OPC UA servers often present a self-signed certificate, trusted by putting it in the trust store.
func TestCertificateVerifier_trustsASelfSignedCertificateInTheTrustStore(t *testing.T) {
	server := newTestServer(t, nil)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "server.pem"), server.certificate)}})

	assert.NoError(t, verifier.verify([]*x509.Certificate{server.certificate}, ""))
}

func TestCertificateVerifier_refusesACertificateOfAnotherCA(t *testing.T) {
	trusted := newTestCA(t, "trusted")
	other := newTestCA(t, "other")
	server := newTestServer(t, &other)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), trusted.certificate)}})

	err := verifier.verify([]*x509.Certificate{server.certificate}, "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "tls.trust-store")
}

// A self-signed certificate that is not in the trust store is not trusted, whatever it says.
func TestCertificateVerifier_refusesASelfSignedCertificateNotInTheTrustStore(t *testing.T) {
	ca := newTestCA(t, "ca")
	stranger := newTestServer(t, nil)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)}})

	assert.Error(t, verifier.verify([]*x509.Certificate{stranger.certificate}, ""))
}

func TestCertificateVerifier_refusesAnExpiredCertificate(t *testing.T) {
	ca := newTestCA(t, "ca")
	expired := newTestCertificate(t, "server", &ca, false, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), x509.ExtKeyUsageServerAuth)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)}})

	err := verifier.verify([]*x509.Certificate{expired.certificate}, "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "expired")
}

// An expired certificate stays expired when it is itself in the trust store.
func TestCertificateVerifier_refusesAnExpiredCertificateInTheTrustStore(t *testing.T) {
	expired := newTestCertificate(t, "server", nil, false, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), x509.ExtKeyUsageServerAuth)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "server.pem"), expired.certificate)}})

	assert.Error(t, verifier.verify([]*x509.Certificate{expired.certificate}, ""))
}

// The server question, as plc4j asks it: a certificate only for client authentication is refused.
func TestCertificateVerifier_refusesACertificateNotMeantForAServer(t *testing.T) {
	ca := newTestCA(t, "ca")
	from, to := validNow()
	clientOnly := newTestCertificate(t, "client", &ca, false, from, to, x509.ExtKeyUsageClientAuth)
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)}})

	assert.Error(t, verifier.verify([]*x509.Certificate{clientOnly.certificate}, ""))
}

// A directory is read as an OPC UA trusted/certs folder: every certificate file in it, PEM or DER.
func TestCertificateVerifier_readsATrustStoreDirectory(t *testing.T) {
	pemCA := newTestCA(t, "pem ca")
	derCA := newTestCA(t, "der ca")
	directory := t.TempDir()
	writePEM(t, filepath.Join(directory, "a.pem"), pemCA.certificate)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "b.der"), derCA.certificate.Raw, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "README.txt"), []byte("not a certificate"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(directory, "crl"), 0o700))
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {directory}})

	assert.NoError(t, verifier.verify([]*x509.Certificate{newTestServer(t, &pemCA).certificate}, ""))
	assert.NoError(t, verifier.verify([]*x509.Certificate{newTestServer(t, &derCA).certificate}, ""))
}

func TestCertificateVerifier_pinsTheServerCertificateFile(t *testing.T) {
	server := newTestServer(t, nil)
	other := newTestServer(t, nil)
	file := filepath.Join(t.TempDir(), "server.der")
	require.NoError(t, os.WriteFile(file, server.certificate.Raw, 0o600))
	verifier, configuration := verifierFor(t, map[string][]string{"server-certificate-file": {file}})

	assert.NoError(t, verifier.verify([]*x509.Certificate{server.certificate}, "127.0.0.1"))
	assert.Error(t, verifier.verify([]*x509.Certificate{other.certificate}, "127.0.0.1"))
	assert.Equal(t, server.certificate.Raw, configuration.SenderCertificate, "and the channel is opened to it")
}

func TestCertificateVerifier_refusesAnExpiredPinnedCertificate(t *testing.T) {
	expired := newTestCertificate(t, "server", nil, false, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour))
	verifier, _ := verifierFor(t, map[string][]string{"server-certificate-file": {writePEM(t, filepath.Join(t.TempDir(), "server.pem"), expired.certificate)}})

	err := verifier.verify([]*x509.Certificate{expired.certificate}, "")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "expired")
}

// With nothing to trust configured, nothing is trusted, and the error says what to configure.
func TestCertificateVerifier_trustsNothingWithoutATrustAnchor(t *testing.T) {
	verifier, _ := verifierFor(t, map[string][]string{})

	err := verifier.verify([]*x509.Certificate{newTestServer(t, nil).certificate}, "")

	require.ErrorIs(t, err, errNoTrustAnchor)
	assert.Contains(t, err.Error(), "tls.trust-store")
	assert.Contains(t, err.Error(), "server-certificate-file")
	assert.ErrorIs(t, (&Configuration{}).certificateVerifier().verify(nil, ""), errNoTrustAnchor, "nor does a configuration not parsed")
}

// tls.verify=false trusts any certificate, as in plc4j, and says so.
func TestCertificateVerifier_trustsAnythingWithVerifyFalse(t *testing.T) {
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{"tls.verify": {"false"}})
	require.NoError(t, err)

	assert.NoError(t, configuration.certificateVerifier().verify([]*x509.Certificate{newTestServer(t, nil).certificate}, "127.0.0.1"))
	assert.Contains(t, logged.String(), `"level":"warn"`)
	assert.Contains(t, logged.String(), "tls.verify")
}

// With tls.trust-store, the leaf certificate has to name the host connected to in its subject
// alternative names (DNS name or IP address); CommonName alone does not match.
func TestCertificateVerifier_checksHostAgainstSANs(t *testing.T) {
	ca := newTestCA(t, "ca")
	verifier, _ := verifierFor(t, map[string][]string{"tls.trust-store": {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)}})

	forHost := newTestServerForHosts(t, &ca, []string{"plc.example.com"}, net.ParseIP("127.0.0.1"), net.ParseIP("::1"))
	assert.NoError(t, verifier.verify([]*x509.Certificate{forHost.certificate}, "plc.example.com"))
	assert.NoError(t, verifier.verify([]*x509.Certificate{forHost.certificate}, "127.0.0.1"))
	assert.NoError(t, verifier.verify([]*x509.Certificate{forHost.certificate}, "::1"))
	assert.Error(t, verifier.verify([]*x509.Certificate{forHost.certificate}, "other.example.com"))
	assert.Error(t, verifier.verify([]*x509.Certificate{forHost.certificate}, "127.0.0.2"))

	// A certificate with the host only in CommonName and no SANs is refused.
	from, to := validNow()
	cnOnly := newTestCertificate(t, "plc.example.com", &ca, false, from, to, x509.ExtKeyUsageServerAuth)
	assert.Error(t, verifier.verify([]*x509.Certificate{cnOnly.certificate}, "plc.example.com"))
}

// With both tls.trust-store and server-certificate-file set, the certificate has to be the pinned
// one and also validate against the trust store.
func TestCertificateVerifier_keepsPinAlongsideTrustStore(t *testing.T) {
	ca := newTestCA(t, "ca")
	otherCA := newTestCA(t, "other")
	pinned := newTestServerForHosts(t, &ca, nil, net.ParseIP("127.0.0.1"))
	sameCAOther := newTestServerForHosts(t, &ca, nil, net.ParseIP("127.0.0.1"))
	directory := t.TempDir()

	verifier, _ := verifierFor(t, map[string][]string{
		"tls.trust-store":         {writePEM(t, filepath.Join(directory, "ca.pem"), ca.certificate)},
		"server-certificate-file": {writePEM(t, filepath.Join(directory, "server.pem"), pinned.certificate)},
	})
	assert.NoError(t, verifier.verify([]*x509.Certificate{pinned.certificate}, "127.0.0.1"))
	assert.Error(t, verifier.verify([]*x509.Certificate{sameCAOther.certificate}, "127.0.0.1"))
	assert.Error(t, verifier.verify([]*x509.Certificate{pinned.certificate}, "127.0.0.2"))

	untrustedPinVerifier, _ := verifierFor(t, map[string][]string{
		"tls.trust-store":         {writePEM(t, filepath.Join(directory, "other-ca.pem"), otherCA.certificate)},
		"server-certificate-file": {writePEM(t, filepath.Join(directory, "server2.pem"), pinned.certificate)},
	})
	assert.Error(t, untrustedPinVerifier.verify([]*x509.Certificate{pinned.certificate}, "127.0.0.1"))
}

func TestCertificateVerifier_refusesATrustStoreTypeItCannotRead(t *testing.T) {
	ca := newTestCA(t, "ca")

	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"tls.trust-store":      {writePEM(t, filepath.Join(t.TempDir(), "ca.pem"), ca.certificate)},
		"tls.trust-store-type": {"pkcs12"},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "PEM or DER")
}

// A trust store that cannot be read fails the connection string, not a later connect.
func TestCertificateVerifier_refusesAnUnreadableTrustStore(t *testing.T) {
	notACertificate := filepath.Join(t.TempDir(), "store.p12")
	require.NoError(t, os.WriteFile(notACertificate, []byte{0x30, 0x03, 0x02, 0x01, 0x03}, 0o600))

	for name, options := range map[string]map[string][]string{
		"missing file":       {"tls.trust-store": {filepath.Join(t.TempDir(), "missing.pem")}},
		"not a certificate":  {"tls.trust-store": {notACertificate}},
		"empty directory":    {"tls.trust-store": {t.TempDir()}},
		"missing pinned":     {"server-certificate-file": {filepath.Join(t.TempDir(), "missing.der")}},
		"pem without a cert": {"server-certificate-file": {writePEM(t, filepath.Join(t.TempDir(), "empty.pem"))}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFromOptions(zerolog.Nop(), options)
			assert.Error(t, err)
		})
	}
}

// A certificate field of the wire may carry the server's issuers after its own certificate.
func TestParseCertificateChain(t *testing.T) {
	ca := newTestCA(t, "ca")
	server := newTestServer(t, &ca)

	chain, err := parseCertificateChain(append(append([]byte{}, server.certificate.Raw...), ca.certificate.Raw...))
	require.NoError(t, err)
	require.Len(t, chain, 2)
	assert.Equal(t, server.certificate.Raw, chain[0].Raw)

	none, err := parseCertificateChain(nil)
	assert.NoError(t, err)
	assert.Empty(t, none)

	_, err = parseCertificateChain([]byte{1, 2, 3})
	assert.Error(t, err)

	same, err := sameLeaf(append(append([]byte{}, server.certificate.Raw...), ca.certificate.Raw...), server.certificate.Raw)
	assert.NoError(t, err)
	assert.True(t, same)
	same, err = sameLeaf(nil, server.certificate.Raw)
	assert.NoError(t, err)
	assert.False(t, same)
}
