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
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The keys derived from the nonces of OpenSecureChannel are those plc4j derives (SymmetricKeys)
// from the same nonces: the client nonce 00..1f, the server nonce 80..9f.
func TestSecurityPolicy_deriveSymmetricKeys(t *testing.T) {
	clientNonce := make([]byte, 32)
	serverNonce := make([]byte, 32)
	for i := range clientNonce {
		clientNonce[i] = byte(i)
		serverNonce[i] = byte(0x80 + i)
	}
	tests := map[string][6]string{
		"Basic256Sha256": {
			"2af527aa718110faf5eb0d676e2a0985495125fd62e6ad63b129793f8f6f4316",
			"1b4b5e8d4e842728e1f9a047e998615c9bd646d620ab90a6cf46eea29d6c9842",
			"c3c4f8750b47e94eac19e52a5439dd1e",
			"a32cfbeae0a5afe142dadbecb94195a2685c99541cf5b71e9efd592a4b3648ff",
			"e7689712d1babf38c6352b86e5c0881a52af7b418d551caa289df8cf84278e70",
			"8081af129e631f1a8c56f073c2d50ce8",
		},
		"Aes128_Sha256_RsaOaep": {
			"2af527aa718110faf5eb0d676e2a0985495125fd62e6ad63b129793f8f6f4316",
			"1b4b5e8d4e842728e1f9a047e998615c",
			"9bd646d620ab90a6cf46eea29d6c9842",
			"a32cfbeae0a5afe142dadbecb94195a2685c99541cf5b71e9efd592a4b3648ff",
			"e7689712d1babf38c6352b86e5c0881a",
			"52af7b418d551caa289df8cf84278e70",
		},
		"Aes256_Sha256_RsaPss": {
			"2af527aa718110faf5eb0d676e2a0985495125fd62e6ad63b129793f8f6f4316",
			"1b4b5e8d4e842728e1f9a047e998615c9bd646d620ab90a6cf46eea29d6c9842",
			"c3c4f8750b47e94eac19e52a5439dd1e",
			"a32cfbeae0a5afe142dadbecb94195a2685c99541cf5b71e9efd592a4b3648ff",
			"e7689712d1babf38c6352b86e5c0881a52af7b418d551caa289df8cf84278e70",
			"8081af129e631f1a8c56f073c2d50ce8",
		},
	}
	for name, expected := range tests {
		t.Run(name, func(t *testing.T) {
			policy, err := securityPolicyByName(name)
			require.NoError(t, err)
			client := policy.deriveSymmetricKeys(serverNonce, clientNonce)
			server := policy.deriveSymmetricKeys(clientNonce, serverNonce)
			assert.Equal(t, expected[0], hex.EncodeToString(client.signingKey))
			assert.Equal(t, expected[1], hex.EncodeToString(client.encryptionKey))
			assert.Equal(t, expected[2], hex.EncodeToString(client.initializationVector))
			assert.Equal(t, expected[3], hex.EncodeToString(server.signingKey))
			assert.Equal(t, expected[4], hex.EncodeToString(server.encryptionKey))
			assert.Equal(t, expected[5], hex.EncodeToString(server.initializationVector))
		})
	}
}

// The policies are found by name in any case; those that sign with SHA-1 or encrypt with RSA
// PKCS #1 v1.5 are refused, as is a name OPC UA does not know.
func TestSecurityPolicy_byName(t *testing.T) {
	policy, err := securityPolicyByName("none")
	require.NoError(t, err)
	assert.Nil(t, policy)
	policy, err = securityPolicyByName("BASIC256SHA256")
	require.NoError(t, err)
	assert.Equal(t, securityPolicyUriPrefix+"Basic256Sha256", policy.uri)
	for _, refused := range []string{"Basic128Rsa15", "Basic256", "Basic512"} {
		_, err := securityPolicyByName(refused)
		assert.Error(t, err, refused)
	}
}
