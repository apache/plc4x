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
	"crypto/sha256"
	"crypto/x509"
	"hash"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// EncryptionHandler encrypts the password of a UserName token to the server certificate. The
// messages of the channel are secured by the codec (channelSecurity).
type EncryptionHandler struct {
	serverCertificate *x509.Certificate

	log zerolog.Logger
}

func NewEncryptionHandler(log zerolog.Logger, senderCertificate []byte) *EncryptionHandler {
	e := &EncryptionHandler{
		log: log,
	}
	if senderCertificate != nil {
		var err error
		e.serverCertificate, err = e.getCertificateX509(senderCertificate)
		if err != nil {
			e.log.Error().Err(err).Msg("error getting sender certificate")
		}
	}
	return e
}

func (h *EncryptionHandler) getCertificateX509(senderCertificate []byte) (*x509.Certificate, error) {
	return x509.ParseCertificate(senderCertificate)
}

func (h *EncryptionHandler) setServerCertificate(serverCertificate *x509.Certificate) {
	h.serverCertificate = serverCertificate
}

// getServerPublicKey returns the RSA public key of the server certificate. x509 parsing
// yields a *rsa.PublicKey, so this must never be asserted to the value type rsa.PublicKey
// (that assertion always fails and would panic).
func (h *EncryptionHandler) getServerPublicKey() (*rsa.PublicKey, error) {
	if h.serverCertificate == nil {
		return nil, errors.New("no server certificate available")
	}
	publicKey, ok := h.serverCertificate.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.Errorf("server certificate public key is not an RSA key but %T", h.serverCertificate.PublicKey)
	}
	return publicKey, nil
}

// userTokenEncryption is how a security policy encrypts the secret of a user identity token: the
// asymmetric encryption algorithm of the policy (OPC UA Part 7), with the hash OAEP uses.
type userTokenEncryption struct {
	// algorithm is the URI the token names as its encryptionAlgorithm; empty for security policy
	// None, which sends the secret as it is.
	algorithm string
	// oaepHash makes the OAEP hash function.
	oaepHash func() hash.Hash
	// unsupported says why this driver does not encrypt with this policy.
	unsupported string
}

const (
	securityPolicyUriPrefix = "http://opcfoundation.org/UA/SecurityPolicy#"
	securityPolicyNoneUri   = securityPolicyUriPrefix + "None"
)

var (
	rsaOaepSha1   = userTokenEncryption{algorithm: PASSWORD_ENCRYPTION_ALGORITHM, oaepHash: sha1.New}
	rsaOaepSha256 = userTokenEncryption{algorithm: "http://opcfoundation.org/UA/security#rsa-oaep-sha2-256", oaepHash: sha256.New}
	// userTokenEncryptions are the security policies a user token may name, as plc4j knows them.
	userTokenEncryptions = map[string]userTokenEncryption{
		securityPolicyNoneUri:                             {},
		securityPolicyUriPrefix + "Basic128Rsa15":         {unsupported: "it encrypts with RSA PKCS #1 v1.5, which this driver does not use"},
		securityPolicyUriPrefix + "Basic256":              rsaOaepSha1,
		securityPolicyUriPrefix + "Basic256Sha256":        rsaOaepSha1,
		securityPolicyUriPrefix + "Aes128_Sha256_RsaOaep": rsaOaepSha1,
		securityPolicyUriPrefix + "Aes256_Sha256_RsaPss":  rsaOaepSha256,
	}
)

// checkRsaKeySize checks that an RSA public key is within the 2048 to 4096 bit range the
// supported OPC UA security policies take (OPC UA Part 7).
func checkRsaKeySize(key *rsa.PublicKey) error {
	if key == nil || key.N == nil {
		return errors.New("RSA public key has no modulus")
	}
	bits := key.N.BitLen()
	if bits < minimumRsaKeyBits {
		return errors.Errorf("an RSA key of %d bits is too small (minimum %d bits)", bits, minimumRsaKeyBits)
	}
	if bits > maximumRsaKeyBits {
		return errors.Errorf("an RSA key of %d bits is too large (maximum %d bits)", bits, maximumRsaKeyBits)
	}
	return nil
}

// encryptPassword encrypts a UserName token secret to the server certificate with the given
// encryption, the one of the user token's security policy.
func (h *EncryptionHandler) encryptPassword(password []byte, encryption userTokenEncryption) ([]byte, error) {
	publicKey, err := h.getServerPublicKey()
	if err != nil {
		return nil, err
	}
	if err := checkRsaKeySize(publicKey); err != nil {
		return nil, err
	}
	encryptOAEP, err := rsa.EncryptOAEP(encryption.oaepHash(), rand.Reader, publicKey, password, nil)
	if err != nil {
		return nil, errors.Wrap(err, "error EncryptOAEP")
	}
	return encryptOAEP, nil
}

func (h *EncryptionHandler) String() string {
	return "EncryptionHandler"
}
