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
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// certificateVerifier decides whether the certificate a server presents is trusted. It is chosen
// from the configuration the way plc4j chooses its CertificateVerifier (OpcuaDriverContext):
// tls.verify=false trusts anything, tls.trust-store validates the chain, server-certificate-file
// pins one certificate, and with none of them nothing is trusted.
type certificateVerifier interface {
	// verify checks the chain the server sent: its own certificate first, then any issuers it sent
	// along. host is the host the client connected to (empty when none is known). A nil error means
	// the certificate is trusted.
	verify(chain []*x509.Certificate, host string) error
}

// errNoTrustAnchor is why a certificate is not trusted when nothing to trust was configured.
var errNoTrustAnchor = errors.New("no trust anchor is configured: set tls.trust-store (certificates to " +
	"validate the server's chain against) or server-certificate-file (the server's own certificate), " +
	"or tls.verify=false to trust any certificate (unsafe)")

// rejectingVerifier trusts nothing. It is what an unconfigured verifier means.
type rejectingVerifier struct{}

func (rejectingVerifier) verify([]*x509.Certificate, string) error {
	return errNoTrustAnchor
}

// permissiveVerifier trusts any certificate: tls.verify=false.
type permissiveVerifier struct{}

func (permissiveVerifier) verify([]*x509.Certificate, string) error {
	return nil
}

// trustStoreVerifier validates the chain against the certificates of tls.trust-store: the server's
// certificate has to be one of them or be issued (through the intermediates the server sent along)
// by one of them, has to be within its validity period, has to be usable by a server, and (when a
// host is given) has to name the host connected to in its subject alternative names.
type trustStoreVerifier struct {
	roots *x509.CertPool
	now   func() time.Time
}

func (v trustStoreVerifier) verify(chain []*x509.Certificate, host string) error {
	if len(chain) == 0 {
		return errors.New("the server presented no certificate")
	}
	intermediates := x509.NewCertPool()
	for _, issuer := range chain[1:] {
		intermediates.AddCert(issuer)
	}
	_, err := chain[0].Verify(x509.VerifyOptions{
		DNSName:       host,
		Roots:         v.roots,
		Intermediates: intermediates,
		CurrentTime:   v.now(),
		// The server question, not the client one: as plc4j's checkServerTrusted. A certificate
		// without extended key usages may be used for anything.
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		return errors.Wrap(err, "the server certificate does not validate against tls.trust-store")
	}
	return nil
}

// pinnedVerifier trusts exactly the certificate of server-certificate-file, within its validity
// period. A pinned certificate needs no host check.
type pinnedVerifier struct {
	pinned *x509.Certificate
	now    func() time.Time
}

func (v pinnedVerifier) verify(chain []*x509.Certificate, _ string) error {
	if len(chain) == 0 {
		return errors.New("the server presented no certificate")
	}
	if !bytes.Equal(chain[0].Raw, v.pinned.Raw) {
		return errors.New("the server certificate is not the one of server-certificate-file")
	}
	return checkValidityPeriod(chain[0], v.now())
}

// compositeVerifier requires every verifier in it to accept the certificate.
type compositeVerifier struct {
	verifiers []certificateVerifier
}

func (v compositeVerifier) verify(chain []*x509.Certificate, host string) error {
	for _, verifier := range v.verifiers {
		if err := verifier.verify(chain, host); err != nil {
			return err
		}
	}
	return nil
}

func checkValidityPeriod(certificate *x509.Certificate, now time.Time) error {
	if now.Before(certificate.NotBefore) {
		return errors.Errorf("the server certificate is not valid before %s", certificate.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(certificate.NotAfter) {
		return errors.Errorf("the server certificate expired at %s", certificate.NotAfter.UTC().Format(time.RFC3339))
	}
	return nil
}

// newCertificateVerifier builds the verifier the configuration asks for, reading the files it
// names. A file that cannot be read fails here, when the connection string is parsed, and not
// later when a server certificate arrives.
func newCertificateVerifier(log zerolog.Logger, c *Configuration) (certificateVerifier, error) {
	switch strings.ToLower(c.TrustStoreType) {
	case "", "pem", "der":
	default:
		return nil, errors.Errorf("tls.trust-store-type %s is not supported: the plc4go OPC UA driver reads "+
			"trust stores of PEM or DER certificates only (a file, or a directory of them)", c.TrustStoreType)
	}
	var pinned *x509.Certificate
	if c.ServerCertificateFile != "" {
		certificates, err := readCertificates(c.ServerCertificateFile)
		if err != nil {
			return nil, errors.Wrap(err, "error reading server-certificate-file")
		}
		pinned = certificates[0]
		// Known in advance, so it is also the certificate a secure channel is opened to, rather
		// than one learned over the unprotected discovery exchange.
		c.SenderCertificate = pinned.Raw
	}
	if !c.Verify {
		log.Warn().Msg("tls.verify is false: the OPC UA server certificate is NOT verified, any certificate is trusted")
		return permissiveVerifier{}, nil
	}
	var verifiers []certificateVerifier
	if pinned != nil {
		verifiers = append(verifiers, pinnedVerifier{pinned: pinned, now: time.Now})
	}
	if c.TrustStore != "" {
		roots, err := readTrustStore(c.TrustStore)
		if err != nil {
			return nil, errors.Wrap(err, "error reading tls.trust-store")
		}
		verifiers = append(verifiers, trustStoreVerifier{roots: roots, now: time.Now})
	}
	switch len(verifiers) {
	case 0:
		return rejectingVerifier{}, nil
	case 1:
		return verifiers[0], nil
	default:
		return compositeVerifier{verifiers: verifiers}, nil
	}
}

// readTrustStore reads the certificates of a trust store: one file, or every certificate file
// (.pem, .crt, .cer, .der) directly inside a directory, as an OPC UA "trusted/certs" folder holds
// them.
func readTrustStore(location string) (*x509.CertPool, error) {
	info, err := os.Stat(location)
	if err != nil {
		return nil, err
	}
	files := []string{location}
	if info.IsDir() {
		entries, err := os.ReadDir(location)
		if err != nil {
			return nil, err
		}
		files = nil
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			switch strings.ToLower(filepath.Ext(entry.Name())) {
			case ".pem", ".crt", ".cer", ".der":
				files = append(files, filepath.Join(location, entry.Name()))
			}
		}
		if len(files) == 0 {
			return nil, errors.Errorf("%s holds no certificate files (.pem, .crt, .cer, .der)", location)
		}
	}
	pool := x509.NewCertPool()
	for _, file := range files {
		certificates, err := readCertificates(file)
		if err != nil {
			return nil, err
		}
		for _, certificate := range certificates {
			pool.AddCert(certificate)
		}
	}
	return pool, nil
}

// readCertificates reads the certificates of a PEM file (every CERTIFICATE block) or a DER file
// (one certificate, or several written one after another).
func readCertificates(file string) ([]*x509.Certificate, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var certificates []*x509.Certificate
	if bytes.Contains(content, []byte("-----BEGIN")) {
		rest := content
		for {
			var block *pem.Block
			block, rest = pem.Decode(rest)
			if block == nil {
				break
			}
			if block.Type != "CERTIFICATE" {
				continue
			}
			certificate, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, errors.Wrapf(err, "error parsing a certificate in %s", file)
			}
			certificates = append(certificates, certificate)
		}
	} else {
		certificates, err = x509.ParseCertificates(content)
		if err != nil {
			return nil, errors.Wrapf(err, "%s is neither a PEM nor a DER certificate file (PKCS#12 and JKS are not read)", file)
		}
	}
	if len(certificates) == 0 {
		return nil, errors.Errorf("%s holds no certificate", file)
	}
	return certificates, nil
}

// parseCertificateChain parses a certificate field of the wire: the server's certificate, possibly
// followed by its issuers (OPC UA Part 6 allows a chain in one ByteString). An empty field is no
// certificate at all, which a server on a channel with security policy None may send.
func parseCertificateChain(der []byte) ([]*x509.Certificate, error) {
	if len(der) == 0 {
		return nil, nil
	}
	chain, err := x509.ParseCertificates(der)
	if err != nil {
		return nil, errors.Wrap(err, "error parsing the server certificate")
	}
	return chain, nil
}

// sameLeaf says whether two certificate fields carry the same certificate first. Only the leaf
// identifies the server; whether its issuers are sent along may differ from one message to the next.
func sameLeaf(a, b []byte) (bool, error) {
	chainA, err := parseCertificateChain(a)
	if err != nil {
		return false, err
	}
	chainB, err := parseCertificateChain(b)
	if err != nil {
		return false, err
	}
	if len(chainA) == 0 || len(chainB) == 0 {
		return false, nil
	}
	return bytes.Equal(chainA[0].Raw, chainB[0].Raw), nil
}
