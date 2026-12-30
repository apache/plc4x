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
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"hash"
	"strings"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// securityPolicy is what a security policy of OPC UA Part 7 takes to secure a channel: the
// asymmetric algorithms of OpenSecureChannel, the symmetric ones of every other message, and the
// sizes of the keys derived for them (OPC UA Part 6, 6.7.5). Only policies that need neither
// SHA-1 signatures nor RSA PKCS #1 v1.5 encryption are here.
type securityPolicy struct {
	// name is the name of the policy as the security-policy option gives it.
	name string
	// uri names the policy on the wire.
	uri string
	// nonceLength is the length of the nonces of OpenSecureChannel and CreateSession.
	nonceLength int
	// newHash is the hash of the HMAC that signs a symmetric message and of the P_hash that
	// derives the keys.
	newHash func() hash.Hash
	// signatureKeyLength, encryptionKeyLength and encryptionBlockSize are the sizes of the keys
	// and the initialization vector derived for each side.
	signatureKeyLength  int
	encryptionKeyLength int
	encryptionBlockSize int
	// asymmetricSignatureAlgorithm is the URI of the RSA signature of OpenSecureChannel and of
	// the session signatures; asymmetricSignaturePss says whether it is RSA-PSS rather than
	// RSA PKCS #1 v1.5, both with SHA-256.
	asymmetricSignatureAlgorithm string
	asymmetricSignaturePss       bool
	// newOaepHash is the hash of the RSA-OAEP encryption of OpenSecureChannel.
	newOaepHash func() hash.Hash
}

var supportedSecurityPolicies = []*securityPolicy{
	{
		name: "Basic256Sha256", uri: securityPolicyUriPrefix + "Basic256Sha256", nonceLength: 32,
		newHash: sha256.New, signatureKeyLength: 32, encryptionKeyLength: 32, encryptionBlockSize: 16,
		asymmetricSignatureAlgorithm: "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		newOaepHash:                  sha1.New,
	},
	{
		name: "Aes128_Sha256_RsaOaep", uri: securityPolicyUriPrefix + "Aes128_Sha256_RsaOaep", nonceLength: 32,
		newHash: sha256.New, signatureKeyLength: 32, encryptionKeyLength: 16, encryptionBlockSize: 16,
		asymmetricSignatureAlgorithm: "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
		newOaepHash:                  sha1.New,
	},
	{
		name: "Aes256_Sha256_RsaPss", uri: securityPolicyUriPrefix + "Aes256_Sha256_RsaPss", nonceLength: 32,
		newHash: sha256.New, signatureKeyLength: 32, encryptionKeyLength: 32, encryptionBlockSize: 16,
		asymmetricSignatureAlgorithm: "http://opcfoundation.org/UA/security/rsa-pss-sha2-256",
		asymmetricSignaturePss:       true,
		newOaepHash:                  sha256.New,
	},
}

// unsupportedSecurityPolicies says why the policies OPC UA knows besides these are refused.
var unsupportedSecurityPolicies = map[string]string{
	"basic128rsa15": "it encrypts with RSA PKCS #1 v1.5 and signs with SHA-1",
	"basic256":      "it signs with SHA-1",
}

// securityPolicyByName is the policy of the security-policy option, in any case; nil for None.
func securityPolicyByName(name string) (*securityPolicy, error) {
	if name == "" || strings.EqualFold(name, "None") {
		return nil, nil
	}
	for _, policy := range supportedSecurityPolicies {
		if strings.EqualFold(policy.name, name) {
			return policy, nil
		}
	}
	if reason, ok := unsupportedSecurityPolicies[strings.ToLower(name)]; ok {
		return nil, errors.Errorf("security-policy %s is not supported: %s", name, reason)
	}
	return nil, errors.Errorf("security-policy %s is not known", name)
}

// symmetricSignatureSize is the size of the HMAC of a symmetric message.
func (p *securityPolicy) symmetricSignatureSize() int {
	return p.newHash().Size()
}

// oaepOverhead is how much smaller a block of plain text is than the RSA key it is encrypted with.
func (p *securityPolicy) oaepOverhead() int {
	return 2*p.newOaepHash().Size() + 2
}

func (p *securityPolicy) asymmetricSign(key *rsa.PrivateKey, data []byte) ([]byte, error) {
	digest := sha256.Sum256(data)
	if p.asymmetricSignaturePss {
		return rsa.SignPSS(rand.Reader, key, crypto.SHA256, digest[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	}
	return rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
}

func (p *securityPolicy) asymmetricVerify(key *rsa.PublicKey, data, signature []byte) error {
	digest := sha256.Sum256(data)
	if p.asymmetricSignaturePss {
		return rsa.VerifyPSS(key, crypto.SHA256, digest[:], signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	}
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature)
}

func (p *securityPolicy) asymmetricEncrypt(key *rsa.PublicKey, block []byte) ([]byte, error) {
	return rsa.EncryptOAEP(p.newOaepHash(), rand.Reader, key, block, nil)
}

func (p *securityPolicy) asymmetricDecrypt(key *rsa.PrivateKey, block []byte) ([]byte, error) {
	return rsa.DecryptOAEP(p.newOaepHash(), nil, key, block, nil)
}

// symmetricKeys are the keys one side of a secure channel signs and encrypts its messages with.
type symmetricKeys struct {
	signingKey           []byte
	encryptionKey        []byte
	initializationVector []byte
}

// deriveSymmetricKeys derives the keys of one side from the nonces of OpenSecureChannel (OPC UA
// Part 6, 6.7.5): the client's keys with the server nonce as the secret and the client nonce as
// the seed, the server's the other way round.
func (p *securityPolicy) deriveSymmetricKeys(secret, seed []byte) symmetricKeys {
	material := pHash(p.newHash, secret, seed, p.signatureKeyLength+p.encryptionKeyLength+p.encryptionBlockSize)
	return symmetricKeys{
		signingKey:           material[:p.signatureKeyLength],
		encryptionKey:        material[p.signatureKeyLength : p.signatureKeyLength+p.encryptionKeyLength],
		initializationVector: material[p.signatureKeyLength+p.encryptionKeyLength:],
	}
}

// pHash is the P_hash function of RFC 5246, 5, which OPC UA derives its keys with:
// A(0) = seed, A(i) = HMAC(secret, A(i-1)), output = HMAC(secret, A(1) + seed) + HMAC(secret, A(2) + seed) + ...
func pHash(newHash func() hash.Hash, secret, seed []byte, length int) []byte {
	out := make([]byte, 0, length)
	a := seed
	for len(out) < length {
		mac := hmac.New(newHash, secret)
		mac.Write(a)
		a = mac.Sum(nil)
		mac = hmac.New(newHash, secret)
		mac.Write(a)
		mac.Write(seed)
		out = mac.Sum(out)
	}
	return out[:length]
}
