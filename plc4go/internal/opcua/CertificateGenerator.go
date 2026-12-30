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
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/url"
	"os"
	"time"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// certificateKeySize is the size of the RSA key of a generated certificate, as in plc4j.
const certificateKeySize = 2048

// generateCertificate generates a self-signed application instance certificate for the client,
// as plc4j's CertificateGenerator does: an end entity certificate (no CA) with the application URI
// and the host name as subject alternative names, signed with SHA-256 by its own key.
func generateCertificate() (*CertificateKeyPair, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, certificateKeySize)
	if err != nil {
		return nil, errors.Wrap(err, "error generating key")
	}
	// X.509 wants a positive serial of at most 20 octets.
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return nil, errors.Wrap(err, "error generating serial number")
	}
	serial.SetBit(serial, 126, 1)
	publicKeyBytes := x509.MarshalPKCS1PublicKey(&privateKey.PublicKey)
	subjectKeyId := sha1.Sum(publicKeyBytes)
	applicationUri, err := url.Parse(*APPLICATION_URI.GetStringValue())
	if err != nil {
		return nil, errors.Wrap(err, "error parsing the application URI")
	}
	subject := pkix.Name{
		CommonName:         "Apache PLC4X Driver Client",
		Organization:       []string{"Apache Software Foundation"},
		OrganizationalUnit: []string{"dev"},
		Province:           []string{"DE"},
		Country:            []string{"US"},
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		Issuer:                subject,
		NotBefore:             time.Now().AddDate(0, 0, -1),
		NotAfter:              time.Now().AddDate(25, 0, 0),
		IsCA:                  false,
		BasicConstraintsValid: true,
		// A self-signed application instance certificate signs itself: OPC UA (Part 6, 6.2.2) asks
		// for keyCertSign then, and a server refuses it without (Bad_CertificateUseNotAllowed).
		KeyUsage:           x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment | x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:        []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		SubjectKeyId:       subjectKeyId[:],
		AuthorityKeyId:     subjectKeyId[:],
		URIs:               []*url.URL{applicationUri},
		SignatureAlgorithm: x509.SHA256WithRSA,
	}
	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		template.DNSNames = []string{hostname}
	}
	certificateBytes, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, errors.Wrap(err, "error creating certificate")
	}
	certificate, err := x509.ParseCertificate(certificateBytes)
	if err != nil {
		return nil, errors.Wrap(err, "error parsing the generated certificate")
	}
	return NewCertificateKeyPair(privateKey, certificate), nil
}
