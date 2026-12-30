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
	"crypto/sha1"
	"crypto/x509"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The generated certificate is a self-signed end entity certificate of the client's own key, which
// names the application URI, as plc4j generates it.
func TestGenerateCertificate(t *testing.T) {
	ckp, err := generateCertificate()
	require.NoError(t, err)
	require.NotNil(t, ckp)

	certificate := ckp.getCertificate()
	require.NotNil(t, certificate)
	require.NotEmpty(t, certificate.Raw, "the certificate is the one that was signed, not its template")
	parsed, err := x509.ParseCertificate(certificate.Raw)
	require.NoError(t, err)

	assert.Equal(t, ckp.getKeyPair().Public(), parsed.PublicKey, "the certificate is of the key it comes with")
	assert.NoError(t, parsed.CheckSignature(parsed.SignatureAlgorithm, parsed.RawTBSCertificate, parsed.Signature), "self-signed")
	assert.Equal(t, x509.SHA256WithRSA, parsed.SignatureAlgorithm)
	assert.False(t, parsed.IsCA)
	assert.NotZero(t, parsed.KeyUsage&x509.KeyUsageCertSign, "self-signed: a server refuses it without")
	assert.NotZero(t, parsed.KeyUsage&x509.KeyUsageDigitalSignature)
	assert.NotZero(t, parsed.KeyUsage&x509.KeyUsageKeyEncipherment)
	require.Len(t, parsed.URIs, 1)
	assert.Equal(t, *APPLICATION_URI.GetStringValue(), parsed.URIs[0].String())
	assert.Equal(t, 1, parsed.SerialNumber.Sign(), "positive serial")
	assert.LessOrEqual(t, len(parsed.SerialNumber.Bytes()), 20)
	assert.True(t, parsed.NotBefore.Before(parsed.NotAfter))

	thumbprint := sha1.Sum(certificate.Raw)
	assert.Equal(t, thumbprint[:], ckp.getThumbprint())
}
