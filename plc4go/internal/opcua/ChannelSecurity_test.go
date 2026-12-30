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
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"math/big"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
)

// The certificates of both sides, generated once: an RSA key takes a while.
var testCertificates = sync.OnceValues(func() ([2]*CertificateKeyPair, error) {
	var pairs [2]*CertificateKeyPair
	for i := range pairs {
		pair, err := generateCertificate()
		if err != nil {
			return pairs, err
		}
		pairs[i] = pair
	}
	return pairs, nil
})

const (
	testChannelId = 7
	testTokenId   = 9
)

var (
	modeNone           = readWriteModel.MessageSecurityMode_messageSecurityModeNone
	modeSign           = readWriteModel.MessageSecurityMode_messageSecurityModeSign
	modeSignAndEncrypt = readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
)

// newTestChannels is a client and a server side of a channel with the policy (nil for None) and
// mode, not yet opened.
func newTestChannels(t *testing.T, policy *securityPolicy, mode readWriteModel.MessageSecurityMode) (client, server *channelSecurity) {
	t.Helper()
	pairs, err := testCertificates()
	require.NoError(t, err)
	clientPair, serverPair := pairs[0], pairs[1]
	client, err = newChannelSecurity(zerolog.Nop(), policy, mode, clientPair.getKeyPair(), clientPair.getEncodedChain(), serverPair.getCertificate())
	require.NoError(t, err)
	server, err = newChannelSecurity(zerolog.Nop(), policy, mode, serverPair.getKeyPair(), serverPair.getEncodedChain(), clientPair.getCertificate())
	require.NoError(t, err)
	server.server = true
	return client, server
}

// openTestChannels is a client and a server side of a channel that OpenSecureChannel opened: the
// request and the response went through both, and both took up the token.
func openTestChannels(t *testing.T, policy *securityPolicy, mode readWriteModel.MessageSecurityMode) (client, server *channelSecurity) {
	t.Helper()
	client, server = newTestChannels(t, policy, mode)
	pass(t, client, server, opnFrame(client, 0, 1, []byte("open request")))
	pass(t, server, client, opnFrame(server, testChannelId, 1, []byte("open response")))
	clientNonce, serverNonce := testNonces(policy, 0)
	require.NoError(t, client.installToken(testChannelId, testTokenId, clientNonce, serverNonce))
	require.NoError(t, server.installToken(testChannelId, testTokenId, clientNonce, serverNonce))
	return client, server
}

// testNonces are nonces for the policy, different for each round.
func testNonces(policy *securityPolicy, round byte) (clientNonce, serverNonce []byte) {
	if policy == nil {
		return nil, nil
	}
	clientNonce, serverNonce = make([]byte, policy.nonceLength), make([]byte, policy.nonceLength)
	for i := range clientNonce {
		clientNonce[i], serverNonce[i] = byte(i)+round, byte(0x80+i)+round
	}
	return clientNonce, serverNonce
}

// pass sends a frame from one side to the other and gives what the other side made of it.
func pass(t *testing.T, from, to *channelSecurity, frame []byte) []byte {
	t.Helper()
	chunks, err := from.encode(frame)
	require.NoError(t, err)
	var received []byte
	for i, chunk := range chunks {
		received, err = to.decode(chunk)
		require.NoError(t, err)
		if i < len(chunks)-1 {
			require.Nil(t, received, "a message is given only once its last chunk is in")
		}
	}
	require.NotNil(t, received)
	return received
}

// opnFrame is an OpenSecureChannel frame as the model writes it, with the security header of the side.
func opnFrame(c *channelSecurity, channelId, requestId uint32, body []byte) []byte {
	uri, certificate, thumbprint := []byte(securityPolicyNoneUri), []byte(nil), []byte(nil)
	if c.policy != nil {
		uri, certificate = []byte(c.policy.uri), c.localCertificate
		sum := sha1.Sum(c.remoteCertificate.Raw)
		thumbprint = sum[:]
	}
	frame := []byte("OPNF")
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	frame = binary.LittleEndian.AppendUint32(frame, channelId)
	for _, field := range [][]byte{uri, certificate, thumbprint} {
		if field == nil {
			frame = binary.LittleEndian.AppendUint32(frame, 0xFFFFFFFF)
			continue
		}
		frame = binary.LittleEndian.AppendUint32(frame, uint32(len(field)))
		frame = append(frame, field...)
	}
	frame = binary.LittleEndian.AppendUint32(frame, 0) // sequence number, which encode sets
	frame = binary.LittleEndian.AppendUint32(frame, requestId)
	frame = append(frame, body...)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(frame)))
	return frame
}

// msgFrame is a frame of a service message as the model writes it, in one chunk.
func msgFrame(messageType string, requestId uint32, body []byte) []byte {
	frame := []byte(messageType + "F")
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	frame = binary.LittleEndian.AppendUint32(frame, 0) // secure channel id, which encode sets
	frame = binary.LittleEndian.AppendUint32(frame, 0) // token id, which encode sets
	frame = binary.LittleEndian.AppendUint32(frame, 0) // sequence number, which encode sets
	frame = binary.LittleEndian.AppendUint32(frame, requestId)
	frame = append(frame, body...)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(frame)))
	return frame
}

// msgBody is the request id and the body of a service message frame.
func msgBody(t *testing.T, frame []byte) (uint32, []byte) {
	t.Helper()
	require.GreaterOrEqual(t, len(frame), 24)
	assert.Equal(t, uint32(len(frame)), binary.LittleEndian.Uint32(frame[4:]), "the frame carries its own size")
	return binary.LittleEndian.Uint32(frame[20:]), frame[24:]
}

func testBody(size int) []byte {
	body := make([]byte, size)
	for i := range body {
		body[i] = byte(i * 7)
	}
	return body
}

type securedCase struct {
	name   string
	policy *securityPolicy
	mode   readWriteModel.MessageSecurityMode
}

func securedCases() []securedCase {
	var cases []securedCase
	for _, policy := range supportedSecurityPolicies {
		cases = append(cases,
			securedCase{policy.name + "/SignAndEncrypt", policy, modeSignAndEncrypt},
			securedCase{policy.name + "/Sign", policy, modeSign})
	}
	return cases
}

// Messages go both ways, small ones in one chunk and large ones in several, and come out as they
// went in; encrypted they do not show on the wire, signed they do.
func TestChannelSecurity_roundTrip(t *testing.T) {
	for _, test := range append(securedCases(), securedCase{"None", nil, modeNone}) {
		t.Run(test.name, func(t *testing.T) {
			client, server := openTestChannels(t, test.policy, test.mode)
			requestId := uint32(2)
			for _, size := range []int{0, 1, 15, 16, 17, 1000, int(DEFAULT_SEND_BUFFER_SIZE) - 100, 3*int(DEFAULT_SEND_BUFFER_SIZE) + 5} {
				for _, direction := range [][2]*channelSecurity{{client, server}, {server, client}} {
					body := testBody(size)
					requestId++
					chunks, err := direction[0].encode(msgFrame("MSG", requestId, body))
					require.NoError(t, err)
					maxBody := direction[0].maxBodySize()
					assert.Len(t, chunks, max(1, (size+maxBody-1)/maxBody), "chunks for %d bytes", size)
					var received []byte
					for i, chunk := range chunks {
						assert.LessOrEqual(t, len(chunk), int(DEFAULT_SEND_BUFFER_SIZE))
						assert.Equal(t, uint32(len(chunk)), binary.LittleEndian.Uint32(chunk[4:]))
						assert.Equal(t, uint32(testChannelId), binary.LittleEndian.Uint32(chunk[8:]))
						assert.Equal(t, uint32(testTokenId), binary.LittleEndian.Uint32(chunk[12:]))
						if i == len(chunks)-1 {
							assert.Equal(t, byte('F'), chunk[3])
						} else {
							assert.Equal(t, byte('C'), chunk[3])
						}
						if size >= 64 && i == 0 {
							assert.Equal(t, test.mode != modeSignAndEncrypt, bytes.Contains(chunk, body[:32]), "the body shows on the wire")
						}
						received, err = direction[1].decode(chunk)
						require.NoError(t, err)
					}
					gotRequestId, gotBody := msgBody(t, received)
					assert.Equal(t, requestId, gotRequestId)
					assert.Equal(t, body, gotBody)
				}
			}
			// CloseSecureChannel is secured the same way.
			_, body := msgBody(t, pass(t, client, server, msgFrame("CLO", 99, []byte("close"))))
			assert.Equal(t, []byte("close"), body)
		})
	}
}

// OpenSecureChannel goes in one chunk, signed with the sender's key and encrypted to the receiver's
// certificate in both modes: the receiver gets it as it went in, with the sequence number set.
func TestChannelSecurity_openSecureChannel(t *testing.T) {
	for _, test := range securedCases() {
		t.Run(test.name, func(t *testing.T) {
			client, server := newTestChannels(t, test.policy, test.mode)
			body := testBody(300)
			frame := opnFrame(client, 0, 1, body)
			chunks, err := client.encode(frame)
			require.NoError(t, err)
			require.Len(t, chunks, 1)
			assert.False(t, bytes.Contains(chunks[0], body[:32]))
			received, err := server.decode(chunks[0])
			require.NoError(t, err)
			expected := append([]byte(nil), frame...)
			binary.LittleEndian.PutUint32(expected[len(expected)-len(body)-8:], 1)
			assert.Equal(t, expected, received)
		})
	}
}

// The keys of a side are those the other side derives for it, and differ from its own.
func TestChannelSecurity_installToken_keys(t *testing.T) {
	client, server := openTestChannels(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	assert.Equal(t, client.current.sending, server.current.receiving)
	assert.Equal(t, server.current.sending, client.current.receiving)
	assert.NotEqual(t, client.current.sending, client.current.receiving)
}

// After a renewal each side sends with the new token, with new keys. What the server still sent
// with the old token, before it got a message with the new one, is taken; once the server sent
// with the new token, the old one is no longer.
func TestChannelSecurity_renewal(t *testing.T) {
	policy := supportedSecurityPolicies[0]
	client, server := openTestChannels(t, policy, modeSignAndEncrypt)
	oldServerKeys := client.current.receiving

	pass(t, client, server, opnFrame(client, testChannelId, 6, []byte("renew request")))
	response, err := server.encode(opnFrame(server, testChannelId, 6, []byte("renew response")))
	require.NoError(t, err)
	sentWithTheOldToken, err := server.encode(msgFrame("MSG", 5, []byte("sent with the old token")))
	require.NoError(t, err)

	_, err = client.decode(response[0])
	require.NoError(t, err)
	clientNonce, serverNonce := testNonces(policy, 1)
	require.NoError(t, client.installToken(testChannelId, testTokenId+1, clientNonce, serverNonce))
	assert.NotEqual(t, oldServerKeys, client.current.receiving, "new keys")
	_, body := msgBody(t, must(t)(client.decode(sentWithTheOldToken[0])))
	assert.Equal(t, []byte("sent with the old token"), body)

	require.NoError(t, server.installToken(testChannelId, testTokenId+1, clientNonce, serverNonce))
	oldToken := server.previous
	chunks, err := client.encode(msgFrame("MSG", 7, []byte("new")))
	require.NoError(t, err)
	assert.Equal(t, uint32(testTokenId+1), binary.LittleEndian.Uint32(chunks[0][12:]))
	_, err = server.decode(chunks[0])
	require.NoError(t, err)
	pass(t, server, client, msgFrame("MSG", 7, []byte("new")))

	// The server sends with the old token once more: no longer taken.
	server.current = oldToken
	late, err := server.encode(msgFrame("MSG", 8, []byte("late")))
	require.NoError(t, err)
	_, err = client.decode(late[0])
	assert.ErrorIs(t, err, errSecurityCheckFailed)
}

// A renewal that gives the token again, or names another channel, is not taken up; nor are nonces
// of the wrong length or a server nonce that is the client nonce.
func TestChannelSecurity_installToken_refuses(t *testing.T) {
	policy := supportedSecurityPolicies[0]
	client, _ := openTestChannels(t, policy, modeSignAndEncrypt)
	clientNonce, serverNonce := testNonces(policy, 1)
	assert.Error(t, client.installToken(testChannelId, testTokenId, clientNonce, serverNonce), "the same token")
	assert.Error(t, client.installToken(testChannelId+1, testTokenId+1, clientNonce, serverNonce), "another channel")
	assert.Error(t, client.installToken(testChannelId, testTokenId+1, clientNonce, serverNonce[:16]), "a short server nonce")
	assert.Error(t, client.installToken(testChannelId, testTokenId+1, clientNonce, nil), "no server nonce")
	assert.Error(t, client.installToken(testChannelId, testTokenId+1, clientNonce, clientNonce), "the client nonce")
	assert.Equal(t, uint32(testTokenId), client.current.id, "nothing was taken up")
}

func must(t *testing.T) func([]byte, error) []byte {
	return func(frame []byte, err error) []byte {
		t.Helper()
		require.NoError(t, err)
		require.NotNil(t, frame)
		return frame
	}
}

// seal signs and encrypts a chunk the way the side sends one, whatever it holds: a test can send
// what the encoder would never make.
func seal(t *testing.T, c *channelSecurity, plain []byte) []byte {
	t.Helper()
	chunk := append([]byte(nil), plain...)
	size := len(chunk) + c.policy.symmetricSignatureSize()
	binary.LittleEndian.PutUint32(chunk[4:], uint32(size))
	mac := hmac.New(c.policy.newHash, c.current.sending.signingKey)
	mac.Write(chunk)
	chunk = mac.Sum(chunk)
	require.Zero(t, (len(chunk)-16)%c.policy.encryptionBlockSize, "whole blocks")
	block, err := aes.NewCipher(c.current.sending.encryptionKey)
	require.NoError(t, err)
	cipher.NewCBCEncrypter(block, c.current.sending.initializationVector).CryptBlocks(chunk[16:], chunk[16:])
	return chunk
}

// plainChunk is the plain text of a symmetric chunk before its signature: headers, body and the
// padding bytes given.
func plainChunk(c *channelSecurity, sequence uint32, chunkType byte, body, padding []byte) []byte {
	chunk := []byte{'M', 'S', 'G', chunkType}
	chunk = binary.LittleEndian.AppendUint32(chunk, 0)
	chunk = binary.LittleEndian.AppendUint32(chunk, c.channelId)
	chunk = binary.LittleEndian.AppendUint32(chunk, c.current.id)
	chunk = binary.LittleEndian.AppendUint32(chunk, sequence)
	chunk = binary.LittleEndian.AppendUint32(chunk, 42)
	chunk = append(chunk, body...)
	return append(chunk, padding...)
}

// A chunk that fails a check ends in the one error, which says nothing of the check: a tampered
// byte, a bad padding behind a valid signature, a replayed or skipped sequence number, an unknown
// token or channel, a chunk larger than the receive buffer, an unknown chunk type.
func TestChannelSecurity_decode_refuses(t *testing.T) {
	policy := supportedSecurityPolicies[0]
	type setup struct{ client, server *channelSecurity }
	open := func(t *testing.T) setup {
		client, server := openTestChannels(t, policy, modeSignAndEncrypt)
		return setup{client, server}
	}
	valid := func(t *testing.T, s setup) []byte {
		chunks, err := s.server.encode(msgFrame("MSG", 3, testBody(100)))
		require.NoError(t, err)
		return chunks[0]
	}
	for name, chunk := range map[string]func(t *testing.T, s setup) []byte{
		"a flipped bit in the cipher text": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			chunk[40] ^= 1
			return chunk
		},
		"a flipped bit in the signature": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			chunk[len(chunk)-1] ^= 1
			return chunk
		},
		"a flipped bit in the header": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			chunk[3] = 'C'
			return chunk
		},
		"a cut chunk": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			chunk = chunk[:len(chunk)-16]
			binary.LittleEndian.PutUint32(chunk[4:], uint32(len(chunk)))
			return chunk
		},
		"not a whole number of blocks": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			return chunk[:len(chunk)-1]
		},
		"only the headers": func(t *testing.T, s setup) []byte {
			return valid(t, s)[:24]
		},
		"a padding byte that is not the padding size": func(t *testing.T, s setup) []byte {
			// 8 body bytes, padding 15 and its size: 24-16+8+16 = 32, signature 32: whole blocks.
			return seal(t, s.server, plainChunk(s.server, 2, 'F', testBody(8), append(bytes.Repeat([]byte{15}, 14), 14, 15)))
		},
		"a padding size beyond the chunk": func(t *testing.T, s setup) []byte {
			return seal(t, s.server, plainChunk(s.server, 2, 'F', testBody(8), bytes.Repeat([]byte{0xF0}, 16)))
		},
		"an unknown chunk type": func(t *testing.T, s setup) []byte {
			return seal(t, s.server, plainChunk(s.server, 2, 'X', testBody(8), bytes.Repeat([]byte{15}, 16)))
		},
		"a sequence number that does not follow": func(t *testing.T, s setup) []byte {
			return seal(t, s.server, plainChunk(s.server, 5, 'F', testBody(8), bytes.Repeat([]byte{15}, 16)))
		},
		"an unknown token": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			binary.LittleEndian.PutUint32(chunk[12:], testTokenId+5)
			return chunk
		},
		"another channel": func(t *testing.T, s setup) []byte {
			chunk := valid(t, s)
			binary.LittleEndian.PutUint32(chunk[8:], testChannelId+1)
			return chunk
		},
		"larger than the receive buffer": func(t *testing.T, s setup) []byte {
			s.client.limits.receiveBufferSize = 64
			return valid(t, s)
		},
		"shorter than a message header": func(t *testing.T, s setup) []byte {
			return []byte("MSGF")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			frame, err := s.client.decode(chunk(t, s))
			assert.Nil(t, frame)
			assert.Same(t, errSecurityCheckFailed, err)
		})
	}

	t.Run("a replayed chunk", func(t *testing.T) {
		s := open(t)
		chunk := valid(t, s)
		_, err := s.client.decode(chunk)
		require.NoError(t, err)
		_, err = s.client.decode(chunk)
		assert.Same(t, errSecurityCheckFailed, err)
	})

	t.Run("a valid padding, for the contrast", func(t *testing.T) {
		s := open(t)
		frame, err := s.client.decode(seal(t, s.server, plainChunk(s.server, 2, 'F', testBody(8), bytes.Repeat([]byte{15}, 16))))
		require.NoError(t, err)
		_, body := msgBody(t, frame)
		assert.Equal(t, testBody(8), body)
	})
}

// OpenSecureChannel from another certificate, to another certificate, with another policy, or
// with a security header whose lengths do not fit, is refused with the one error.
func TestChannelSecurity_decodeAsymmetric_refuses(t *testing.T) {
	policy := supportedSecurityPolicies[0]
	pairs, err := testCertificates()
	require.NoError(t, err)
	for name, prepare := range map[string]func(client *channelSecurity) []byte{
		"the receiver thumbprint of another certificate": func(client *channelSecurity) []byte {
			frame := opnFrame(client, 0, 1, []byte("x"))
			thumbprintStart := len(frame) - 8 - 1 - 20
			frame[thumbprintStart] ^= 1
			return frame
		},
		"another security policy": func(client *channelSecurity) []byte {
			frame := opnFrame(client, 0, 1, []byte("x"))
			copy(frame[16+len(securityPolicyUriPrefix):], "Basic256Sha257")
			return frame
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, server := newTestChannels(t, policy, modeSignAndEncrypt)
			chunks, err := client.encode(prepare(client))
			require.NoError(t, err)
			_, err = server.decode(chunks[0])
			assert.Same(t, errSecurityCheckFailed, err)
		})
	}

	t.Run("signed by another key", func(t *testing.T) {
		client, server := newTestChannels(t, policy, modeSignAndEncrypt)
		client.localKey = pairs[1].getKeyPair()
		chunks, err := client.encode(opnFrame(client, 0, 1, []byte("x")))
		require.NoError(t, err)
		_, err = server.decode(chunks[0])
		assert.Same(t, errSecurityCheckFailed, err)
	})

	t.Run("the certificate of another sender", func(t *testing.T) {
		// Signed with the key of the certificate the channel was opened to, but naming another.
		client, server := newTestChannels(t, policy, modeSignAndEncrypt)
		client.localCertificate = pairs[1].getEncodedChain()
		chunks, err := client.encode(opnFrame(client, 0, 1, []byte("x")))
		require.NoError(t, err)
		_, err = server.decode(chunks[0])
		assert.Same(t, errSecurityCheckFailed, err)
	})

	t.Run("a flipped bit in the cipher text", func(t *testing.T) {
		client, server := newTestChannels(t, policy, modeSignAndEncrypt)
		chunks, err := client.encode(opnFrame(client, 0, 1, []byte("x")))
		require.NoError(t, err)
		chunks[0][len(chunks[0])-1] ^= 1
		_, err = server.decode(chunks[0])
		assert.Same(t, errSecurityCheckFailed, err)
	})

	for name, header := range map[string][]byte{
		"a field longer than the chunk": binary.LittleEndian.AppendUint32(nil, 1000),
		"a negative field length":       binary.LittleEndian.AppendUint32(nil, 0xFFFFFFFE),
		"a header cut short":            {1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			_, server := newTestChannels(t, policy, modeSignAndEncrypt)
			chunk := []byte("OPNF")
			chunk = binary.LittleEndian.AppendUint32(chunk, 0)
			chunk = binary.LittleEndian.AppendUint32(chunk, 0)
			chunk = append(chunk, header...)
			binary.LittleEndian.PutUint32(chunk[4:], uint32(len(chunk)))
			_, err := server.decode(chunk)
			assert.Same(t, errSecurityCheckFailed, err)
		})
	}
}

// A message received in chunks stays within the limits of this side: no more chunks than the
// maximum chunk count, no more bytes than the maximum message size, summed over the messages
// being received, and no more messages being received than maxPendingMessages.
func TestChannelSecurity_decode_limits(t *testing.T) {
	policy := supportedSecurityPolicies[0]
	chunked := func(t *testing.T, client, server *channelSecurity, requestId uint32, size int) [][]byte {
		chunks, err := server.encode(msgFrame("MSG", requestId, testBody(size)))
		require.NoError(t, err)
		return chunks
	}

	t.Run("more chunks than the maximum chunk count", func(t *testing.T) {
		client, server := openTestChannels(t, policy, modeSign)
		server.limits.sendBufferSize = 1024
		client.limits.maxReceiveChunkCount = 3
		chunks := chunked(t, client, server, 3, 4*900)
		require.Len(t, chunks, 4)
		for _, chunk := range chunks[:3] {
			frame, err := client.decode(chunk)
			require.NoError(t, err)
			require.Nil(t, frame)
		}
		_, err := client.decode(chunks[3])
		assert.Same(t, errSecurityCheckFailed, err)
	})

	t.Run("more bytes than the maximum message size", func(t *testing.T) {
		client, server := openTestChannels(t, policy, modeSign)
		server.limits.sendBufferSize = 1024
		client.limits.maxReceiveMessageSize = 2000
		chunks := chunked(t, client, server, 3, 3*900)
		var err error
		for _, chunk := range chunks {
			if _, err = client.decode(chunk); err != nil {
				break
			}
		}
		assert.Same(t, errSecurityCheckFailed, err)
	})

	t.Run("the maximum message size over messages in parallel", func(t *testing.T) {
		// The first chunks of three messages, each with the next sequence number: within the
		// limit for each message, not for all three.
		receive := func(maxReceiveMessageSize uint32) error {
			client, server := openTestChannels(t, policy, modeSign)
			server.limits.sendBufferSize = 1024
			client.limits.maxReceiveMessageSize = maxReceiveMessageSize
			next := server.sendSequence
			for requestId := uint32(3); requestId < 6; requestId++ {
				server.sendSequence = next
				next++
				frame, err := client.decode(chunked(t, client, server, requestId, 2*900)[0])
				if err != nil {
					return err
				}
				require.Nil(t, frame)
			}
			return nil
		}
		assert.NoError(t, receive(DEFAULT_MAX_MESSAGE_SIZE))
		assert.Same(t, errSecurityCheckFailed, receive(2500))
	})

	t.Run("more messages being received than maxPendingMessages", func(t *testing.T) {
		client, server := openTestChannels(t, policy, modeSign)
		server.limits.sendBufferSize = 1024
		next := server.sendSequence
		for requestId := uint32(1); requestId <= maxPendingMessages+1; requestId++ {
			server.sendSequence = next
			next++
			_, err := client.decode(chunked(t, client, server, requestId, 2*900)[0])
			if requestId <= maxPendingMessages {
				require.NoError(t, err, "message %d", requestId)
			} else {
				assert.Same(t, errSecurityCheckFailed, err)
			}
		}
		assert.Len(t, client.assemblies, maxPendingMessages)
	})

	t.Run("an abort drops what came of the message", func(t *testing.T) {
		client, server := openTestChannels(t, policy, modeSign)
		server.limits.sendBufferSize = 1024
		chunks := chunked(t, client, server, 3, 2*900)
		_, err := client.decode(chunks[0])
		require.NoError(t, err)
		require.Len(t, client.assemblies, 1)
		// The abort chunk follows the first chunk. Its chunk type is signed with the rest, so it
		// is set before signing.
		server.sendSequence--
		abort, err := server.encode(msgFrame("MSG", 3, []byte("error and reason")))
		require.NoError(t, err)
		plain := abort[0][:len(abort[0])-policy.symmetricSignatureSize()]
		plain[3] = 'A'
		mac := hmac.New(policy.newHash, server.current.sending.signingKey)
		mac.Write(plain)
		frame, err := client.decode(mac.Sum(plain))
		require.NoError(t, err)
		assert.Equal(t, byte('A'), frame[3])
		assert.Empty(t, client.assemblies)
		assert.Zero(t, client.assembledBytes)
	})
}

// A message is not sent in more chunks than the other side takes, nor larger than it takes.
func TestChannelSecurity_encode_limits(t *testing.T) {
	client, _ := openTestChannels(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	client.limits.sendBufferSize = 1024
	client.limits.maxSendChunkCount = 2
	_, err := client.encode(msgFrame("MSG", 3, testBody(3*1000)))
	assert.ErrorContains(t, err, "chunks")
	client.limits.maxSendChunkCount = 0
	client.limits.maxSendMessageSize = 2000
	_, err = client.encode(msgFrame("MSG", 3, testBody(2001)))
	assert.ErrorContains(t, err, "maximum message size")
	client.limits.sendBufferSize = 40
	_, err = client.encode(msgFrame("MSG", 3, testBody(10)))
	assert.ErrorContains(t, err, "no room")

	unopened, _ := newTestChannels(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	_, err = unopened.encode(msgFrame("MSG", 3, testBody(10)))
	assert.ErrorContains(t, err, "not open")
}

// Sequence numbers count up per chunk and wrap around below 1024 past UInt32 max - 1024, which the
// other side takes.
func TestChannelSecurity_sequenceNumbers(t *testing.T) {
	client, server := openTestChannels(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	client.sendSequence = lastSequenceNumberBeforeWrap - 1
	for _, expected := range []uint32{lastSequenceNumberBeforeWrap, 1, 2} {
		chunks, err := client.encode(msgFrame("MSG", 3, testBody(10)))
		require.NoError(t, err)
		if expected == lastSequenceNumberBeforeWrap {
			server.receiveSequence = expected - 1
		}
		_, err = server.decode(chunks[0])
		require.NoError(t, err)
		assert.Equal(t, expected, server.receiveSequence)
	}
}

// Whatever bytes come in, decode ends in a frame or an error, never in a panic.
func TestChannelSecurity_decode_mutations(t *testing.T) {
	for _, test := range append(securedCases(), securedCase{"None", nil, modeNone}) {
		t.Run(test.name, func(t *testing.T) {
			client, server := openTestChannels(t, test.policy, test.mode)
			opn, err := server.encode(opnFrame(server, testChannelId, 1, testBody(50)))
			require.NoError(t, err)
			msg, err := server.encode(msgFrame("MSG", 3, testBody(50)))
			require.NoError(t, err)
			random := rand.New(rand.NewPCG(1, 2))
			for i := range 2000 {
				chunk := append([]byte(nil), [][]byte{opn[0], msg[0]}[i%2]...)
				switch random.IntN(3) {
				case 0:
					chunk[random.IntN(len(chunk))] = byte(random.Uint32())
				case 1:
					chunk = chunk[:random.IntN(len(chunk))]
				default:
					binary.LittleEndian.PutUint32(chunk[4+4*random.IntN(min(4, (len(chunk)-4)/4)):], random.Uint32())
				}
				assert.NotPanics(t, func() { _, _ = client.decode(chunk) })
			}
		})
	}
}

// An RSA key smaller than 2048 bits, the smallest the supported policies take, is refused on
// either side.
func TestChannelSecurity_refusesASmallKey(t *testing.T) {
	pairs, err := testCertificates()
	require.NoError(t, err)
	small, err := rsa.GenerateKey(crand.Reader, 1024)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(crand.Reader, template, template, &small.PublicKey, small)
	require.NoError(t, err)
	smallCertificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	policy := supportedSecurityPolicies[0]

	_, err = newChannelSecurity(zerolog.Nop(), policy, modeSignAndEncrypt, small, der, pairs[1].getCertificate())
	assert.ErrorContains(t, err, "1024 bits is too small")
	_, err = newChannelSecurity(zerolog.Nop(), policy, modeSignAndEncrypt, pairs[0].getKeyPair(), pairs[0].getEncodedChain(), smallCertificate)
	assert.ErrorContains(t, err, "1024 bits is too small")
}

// After a message went out in part the channel is broken off: nothing more is sent or taken.
func TestChannelSecurity_breakOff(t *testing.T) {
	client, server := openTestChannels(t, supportedSecurityPolicies[0], modeSignAndEncrypt)
	fromServer, err := server.encode(msgFrame("MSG", 3, testBody(10)))
	require.NoError(t, err)
	client.breakOff()
	_, err = client.encode(msgFrame("MSG", 4, testBody(10)))
	assert.ErrorContains(t, err, "not open")
	_, err = client.decode(fromServer[0])
	assert.Same(t, errSecurityCheckFailed, err)
}

// The chunks of one message have the message type of that message: a CloseSecureChannel chunk
// and a final service message chunk with the same request id are not put together into one message.
func TestChannelSecurity_decode_refusesChunksOfAnotherMessageType(t *testing.T) {
	client, server := openTestChannels(t, supportedSecurityPolicies[0], modeSign)
	server.limits.sendBufferSize = 1024
	next := server.sendSequence
	closeChunks, err := server.encode(msgFrame("CLO", 3, testBody(2*900)))
	require.NoError(t, err)
	require.Len(t, closeChunks, 2)
	frame, err := client.decode(closeChunks[0])
	require.NoError(t, err)
	require.Nil(t, frame)
	// The service message takes the sequence number after the first chunk.
	server.sendSequence = next + 1
	msgChunks, err := server.encode(msgFrame("MSG", 3, testBody(10)))
	require.NoError(t, err)
	require.Len(t, msgChunks, 1)

	frame, err = client.decode(msgChunks[0])

	assert.Same(t, errSecurityCheckFailed, err)
	assert.Nil(t, frame)

	t.Run("MSG followed by CLO final", func(t *testing.T) {
		client, server := openTestChannels(t, supportedSecurityPolicies[0], modeSign)
		server.limits.sendBufferSize = 1024
		next := server.sendSequence
		msgChunks, err := server.encode(msgFrame("MSG", 4, testBody(2*900)))
		require.NoError(t, err)
		require.Len(t, msgChunks, 2)
		frame, err := client.decode(msgChunks[0])
		require.NoError(t, err)
		require.Nil(t, frame)

		server.sendSequence = next + 1
		closeChunks, err := server.encode(msgFrame("CLO", 4, testBody(10)))
		require.NoError(t, err)
		require.Len(t, closeChunks, 1)
		frame, err = client.decode(closeChunks[0])
		assert.Same(t, errSecurityCheckFailed, err)
		assert.Nil(t, frame)
	})

	t.Run("MSG followed by CLO abort", func(t *testing.T) {
		policy := supportedSecurityPolicies[0]
		client, server := openTestChannels(t, policy, modeSign)
		server.limits.sendBufferSize = 1024
		next := server.sendSequence
		msgChunks, err := server.encode(msgFrame("MSG", 5, testBody(2*900)))
		require.NoError(t, err)
		require.Len(t, msgChunks, 2)
		frame, err := client.decode(msgChunks[0])
		require.NoError(t, err)
		require.Nil(t, frame)

		server.sendSequence = next + 1
		closeChunks, err := server.encode(msgFrame("CLO", 5, []byte("abort")))
		require.NoError(t, err)
		plain := closeChunks[0][:len(closeChunks[0])-policy.symmetricSignatureSize()]
		plain[3] = 'A'
		mac := hmac.New(policy.newHash, server.current.sending.signingKey)
		mac.Write(plain)
		frame, err = client.decode(mac.Sum(plain))
		assert.Same(t, errSecurityCheckFailed, err)
		assert.Nil(t, frame)
	})
}

// An RSA key larger than 4096 bits, the largest the supported policies take (OPC UA Part 7), is
// refused on either side of a secured channel.
func TestChannelSecurity_refusesALargeKey(t *testing.T) {
	pairs, err := testCertificates()
	require.NoError(t, err)
	modulus, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 8192))
	require.NoError(t, err)
	modulus.SetBit(modulus, 8191, 1)
	modulus.SetBit(modulus, 0, 1)
	largePublic := &rsa.PublicKey{N: modulus, E: 65537}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(crand.Reader, template, template, largePublic, pairs[0].getKeyPair())
	require.NoError(t, err)
	largeCertificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	policy := supportedSecurityPolicies[0]

	_, err = newChannelSecurity(zerolog.Nop(), policy, modeSignAndEncrypt, pairs[0].getKeyPair(), pairs[0].getEncodedChain(), largeCertificate)
	assert.ErrorContains(t, err, "8192 bits is too large")
	_, err = newChannelSecurity(zerolog.Nop(), policy, modeSignAndEncrypt, &rsa.PrivateKey{PublicKey: *largePublic}, der, pairs[1].getCertificate())
	assert.ErrorContains(t, err, "8192 bits is too large")
}
