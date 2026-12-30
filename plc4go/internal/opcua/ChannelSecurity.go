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
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"math"
	"sync"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
)

// The layout of a secure conversation message chunk (OPC UA Part 6, 6.7.2): the message header
// with the secure channel id, the security header, the sequence header, the body, and for a
// protected channel padding and a signature.
const (
	messageHeaderSize           = 12 // message type (3), chunk type (1), message size (4), secure channel id (4)
	symmetricSecurityHeaderSize = 4  // token id
	sequenceHeaderSize          = 8  // sequence number (4), request id (4)
	// lastSequenceNumberBeforeWrap is where a sequence number may wrap around to one below 1024.
	lastSequenceNumberBeforeWrap = math.MaxUint32 - 1024
	// maxPendingMessages bounds the messages whose chunks are being collected at once.
	maxPendingMessages = 64
	// minimumRsaKeyBits and maximumRsaKeyBits bound the RSA key sizes the supported security
	// policies take (OPC UA Part 7).
	minimumRsaKeyBits = 2048
	maximumRsaKeyBits = 4096
)

// errSecurityCheckFailed is what a received chunk that fails a check of the secure channel ends
// in. It says neither which check failed nor why, the same for each: the details go to the debug log.
var errSecurityCheckFailed = errors.New("a message of the server failed the checks of the secure channel")

// channelToken is a security token of the channel and the keys derived for it.
type channelToken struct {
	id uint32
	// sending signs and encrypts what this side sends, receiving checks what the other side sends;
	// both unset for security policy None.
	sending, receiving symmetricKeys
}

// channelLimits are what Hello and Acknowledge settled for a channel.
type channelLimits struct {
	// sendBufferSize bounds a chunk sent, receiveBufferSize one received.
	sendBufferSize, receiveBufferSize uint32
	// maxSendMessageSize and maxSendChunkCount bound a message sent, maxReceiveMessageSize and
	// maxReceiveChunkCount one received; 0 sets no limit.
	maxSendMessageSize, maxSendChunkCount       uint32
	maxReceiveMessageSize, maxReceiveChunkCount uint32
}

// chunkAssembly collects the bodies of the chunks of one message.
type chunkAssembly struct {
	messageType [3]byte
	body        []byte
	chunks      uint32
}

// channelSecurity is the secure conversation of OPC UA Part 6, 6.7 on one connection: it splits a
// message into chunks within the negotiated limits, numbers them, signs and encrypts them as the
// security policy and message security mode say, and does the reverse, checks included, for what
// it receives. It works on the bytes of whole frames, below the model: what goes in on one side
// and comes out on the other is the message as the model writes and reads it, in one chunk.
//
// The driver is the client side; a test peer can take the server side.
type channelSecurity struct {
	policy *securityPolicy // nil for security policy None
	mode   readWriteModel.MessageSecurityMode
	server bool

	localKey *rsa.PrivateKey
	// localCertificate is the certificate (chain) sent in the security header of OpenSecureChannel;
	// localThumbprint is the SHA-1 thumbprint of its first certificate.
	localCertificate []byte
	localThumbprint  []byte
	// remoteCertificate is the certificate of the other side, known before the channel is opened.
	remoteCertificate *x509.Certificate

	lock sync.Mutex
	// channelId is the id of the secure channel once OpenSecureChannel answered it, 0 before.
	channelId uint32
	// current is the token this side sends with; previous the one before a renewal, which the
	// other side may still send with until it took up the current one.
	current, previous *channelToken
	sendSequence      uint32
	receiveSequence   uint32
	receivedAny       bool
	limits            channelLimits
	assemblies        map[uint32]*chunkAssembly
	assembledBytes    int

	log zerolog.Logger
}

// newChannelSecurity is the secure conversation of a channel with the given policy (nil for None)
// and mode; a policy other than None needs the local key and certificate and the certificate of
// the other side.
func newChannelSecurity(log zerolog.Logger, policy *securityPolicy, mode readWriteModel.MessageSecurityMode, localKey *rsa.PrivateKey, localCertificate []byte, remoteCertificate *x509.Certificate) (*channelSecurity, error) {
	c := &channelSecurity{
		policy:     policy,
		mode:       mode,
		assemblies: map[uint32]*chunkAssembly{},
		limits: channelLimits{
			sendBufferSize:        DEFAULT_SEND_BUFFER_SIZE,
			receiveBufferSize:     DEFAULT_RECEIVE_BUFFER_SIZE,
			maxReceiveMessageSize: DEFAULT_MAX_MESSAGE_SIZE,
			maxReceiveChunkCount:  DEFAULT_MAX_CHUNK_COUNT,
			maxSendMessageSize:    DEFAULT_MAX_MESSAGE_SIZE,
			maxSendChunkCount:     DEFAULT_MAX_CHUNK_COUNT,
		},
		log: log,
	}
	if policy == nil {
		c.mode = readWriteModel.MessageSecurityMode_messageSecurityModeNone
		return c, nil
	}
	if mode != readWriteModel.MessageSecurityMode_messageSecurityModeSign && mode != readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt {
		return nil, errors.Errorf("security policy %s needs the message security mode Sign or SignAndEncrypt, not %s", policy.name, mode)
	}
	if localKey == nil || len(localCertificate) == 0 {
		return nil, errors.Errorf("security policy %s needs a client certificate and its private key", policy.name)
	}
	if remoteCertificate == nil {
		return nil, errors.Errorf("security policy %s needs the certificate of the other side", policy.name)
	}
	remoteKey, ok := remoteCertificate.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.Errorf("the certificate of the other side has a %T key, not an RSA key", remoteCertificate.PublicKey)
	}
	localLeaf, err := parseCertificateChain(localCertificate)
	if err != nil || len(localLeaf) == 0 {
		return nil, errors.New("the client certificate cannot be read")
	}
	if leafKey, ok := localLeaf[0].PublicKey.(*rsa.PublicKey); !ok || !leafKey.Equal(&localKey.PublicKey) {
		return nil, errors.New("the client certificate is not the one of the private key")
	}
	// The supported policies take RSA keys of 2048 to 4096 bits (OPC UA Part 7); a key outside
	// that range is refused rather than used.
	for _, key := range []*rsa.PublicKey{remoteKey, &localKey.PublicKey} {
		if err := checkRsaKeySize(key); err != nil {
			return nil, errors.Wrapf(err, "security policy %s", policy.name)
		}
	}
	thumbprint := sha1.Sum(localLeaf[0].Raw)
	c.localKey = localKey
	c.localCertificate = localCertificate
	c.localThumbprint = thumbprint[:]
	c.remoteCertificate = remoteCertificate
	return c, nil
}

func (c *channelSecurity) remoteKey() *rsa.PublicKey {
	return c.remoteCertificate.PublicKey.(*rsa.PublicKey)
}

func (c *channelSecurity) signed() bool {
	return c.policy != nil
}

func (c *channelSecurity) encrypted() bool {
	return c.policy != nil && c.mode == readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
}

// negotiate takes up the limits of Hello and Acknowledge: a chunk sent is no larger than the
// other side receives, one received no larger than it sends or than announced; a message sent
// stays within the smaller of both maxima. What is received stays bounded by this side's own
// maxima, which the other side, as yet unauthenticated, does not change.
func (c *channelSecurity) negotiate(own, other readWriteModel.OpcuaProtocolLimits) {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.limits = channelLimits{
		sendBufferSize:        min(own.GetSendBufferSize(), other.GetReceiveBufferSize()),
		receiveBufferSize:     stricterLimit(own.GetReceiveBufferSize(), other.GetSendBufferSize()),
		maxSendMessageSize:    stricterLimit(own.GetMaxMessageSize(), other.GetMaxMessageSize()),
		maxSendChunkCount:     stricterLimit(own.GetMaxChunkCount(), other.GetMaxChunkCount()),
		maxReceiveMessageSize: own.GetMaxMessageSize(),
		maxReceiveChunkCount:  own.GetMaxChunkCount(),
	}
}

// stricterLimit is the stricter of two limits of which 0 sets none.
func stricterLimit(a, b uint32) uint32 {
	switch {
	case a == 0:
		return b
	case b == 0:
		return a
	default:
		return min(a, b)
	}
}

// breakOff ends the channel after a message that went out in part: nothing more is sent or taken
// on it.
func (c *channelSecurity) breakOff() {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.current, c.previous = nil, nil
}

// installToken takes up the token of an OpenSecureChannel response: from now on this side sends
// with it, and the other side may send with it or the one before. With a policy other than None
// the keys are derived from the nonces of the request and the response, which have to have the
// length of the policy.
func (c *channelSecurity) installToken(channelId, tokenId uint32, clientNonce, serverNonce []byte) error {
	token := &channelToken{id: tokenId}
	if c.policy != nil {
		if len(clientNonce) != c.policy.nonceLength || len(serverNonce) != c.policy.nonceLength {
			return errors.Errorf("security policy %s needs nonces of %d bytes, the server sent %d", c.policy.name, c.policy.nonceLength, len(serverNonce))
		}
		if bytes.Equal(clientNonce, serverNonce) {
			return errors.New("the server nonce is the client nonce")
		}
		client := c.policy.deriveSymmetricKeys(serverNonce, clientNonce)
		server := c.policy.deriveSymmetricKeys(clientNonce, serverNonce)
		if c.server {
			token.sending, token.receiving = server, client
		} else {
			token.sending, token.receiving = client, server
		}
	}
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.channelId != 0 && c.channelId != channelId {
		return errors.Errorf("the renewal names the secure channel %d, not %d", channelId, c.channelId)
	}
	if c.current != nil && c.current.id == tokenId {
		return errors.Errorf("the renewal of the secure channel gives the token %d again", tokenId)
	}
	c.channelId = channelId
	c.previous, c.current = c.current, token
	return nil
}

// encode makes the chunks to send of a frame the model wrote. Hello, Acknowledge and Error go as
// they are. OpenSecureChannel goes in one chunk, signed and encrypted asymmetrically unless the
// policy is None; other messages in as many chunks as the limits take, signed and encrypted with
// the keys of the current token as the mode says. Each chunk takes the next sequence number.
func (c *channelSecurity) encode(frame []byte) ([][]byte, error) {
	if len(frame) < 8 {
		return nil, errors.New("frame too short")
	}
	switch string(frame[:3]) {
	case "OPN":
		c.lock.Lock()
		defer c.lock.Unlock()
		chunk, err := c.encodeAsymmetric(frame)
		if err != nil {
			return nil, err
		}
		return [][]byte{chunk}, nil
	case "MSG", "CLO":
		c.lock.Lock()
		defer c.lock.Unlock()
		return c.encodeSymmetric(frame)
	default:
		return [][]byte{frame}, nil
	}
}

// asymmetricSecurityHeaderSize is the size of the asymmetric security header that starts at
// offset: the security policy URI, the sender certificate and the receiver certificate
// thumbprint, each a length (-1 for null) and its bytes.
func asymmetricSecurityHeaderSize(frame []byte, offset int) (int, error) {
	position := offset
	for range 3 {
		if len(frame) < position+4 {
			return 0, errors.New("security header cut short")
		}
		length := int32(binary.LittleEndian.Uint32(frame[position:]))
		position += 4
		if length < -1 || int(length) > len(frame)-position {
			return 0, errors.New("security header field length out of range")
		}
		if length > 0 {
			position += int(length)
		}
	}
	return position - offset, nil
}

// asymmetricSecurityHeaderFields are the three fields of the asymmetric security header, which
// asymmetricSecurityHeaderSize has checked.
func asymmetricSecurityHeaderFields(header []byte) (policyUri, senderCertificate, receiverThumbprint []byte) {
	var fields [3][]byte
	position := 0
	for i := range fields {
		length := int32(binary.LittleEndian.Uint32(header[position:]))
		position += 4
		if length > 0 {
			fields[i] = header[position : position+int(length)]
			position += int(length)
		}
	}
	return fields[0], fields[1], fields[2]
}

func (c *channelSecurity) nextSendSequence() uint32 {
	if c.sendSequence == 0 || c.sendSequence >= lastSequenceNumberBeforeWrap {
		c.sendSequence = 1
	} else {
		c.sendSequence++
	}
	return c.sendSequence
}

// paddingOverhead is the size of the padding size of a chunk encrypted in blocks of cipherBlockSize:
// one byte, two for a key of more than 2048 bits (ExtraPaddingSize).
func paddingOverhead(cipherBlockSize int) int {
	if cipherBlockSize > 256 {
		return 2
	}
	return 1
}

// appendPadding appends the padding of a chunk: paddingSize bytes and the padding size, each the
// low byte of the size, and with two bytes of size its high byte last.
func appendPadding(chunk []byte, paddingSize, overhead int) []byte {
	for range paddingSize + overhead {
		chunk = append(chunk, byte(paddingSize))
	}
	if overhead == 2 {
		chunk[len(chunk)-1] = byte(paddingSize >> 8)
	}
	return chunk
}

func (c *channelSecurity) encodeAsymmetric(frame []byte) ([]byte, error) {
	if len(frame) < messageHeaderSize {
		return nil, errors.New("frame too short")
	}
	securityHeaderSize, err := asymmetricSecurityHeaderSize(frame, messageHeaderSize)
	if err != nil {
		return nil, err
	}
	headerEnd := messageHeaderSize + securityHeaderSize
	if len(frame) < headerEnd+sequenceHeaderSize {
		return nil, errors.New("frame too short")
	}
	content := frame[headerEnd:] // sequence header and body
	sequence := c.nextSendSequence()
	chunk := make([]byte, 0, len(frame)+8*1024)
	chunk = append(chunk, frame[:headerEnd]...)
	chunk[3] = 'F'
	chunk = append(chunk, content...)
	binary.LittleEndian.PutUint32(chunk[headerEnd:], sequence)
	if c.policy == nil {
		if uint32(len(chunk)) > c.limits.sendBufferSize {
			return nil, errors.Errorf("the OpenSecureChannel request of %d bytes exceeds the send buffer of %d bytes", len(chunk), c.limits.sendBufferSize)
		}
		binary.LittleEndian.PutUint32(chunk[4:], uint32(len(chunk)))
		return chunk, nil
	}
	cipherBlockSize := c.remoteKey().Size()
	plainBlockSize := cipherBlockSize - c.policy.oaepOverhead()
	signatureSize := c.localKey.Size()
	overhead := paddingOverhead(cipherBlockSize)
	plainSize := len(content) + overhead + signatureSize
	paddingSize := (plainBlockSize - plainSize%plainBlockSize) % plainBlockSize
	blocks := (plainSize + paddingSize) / plainBlockSize
	chunkSize := headerEnd + blocks*cipherBlockSize
	if chunkSize > int(c.limits.sendBufferSize) {
		return nil, errors.Errorf("the OpenSecureChannel request of %d bytes exceeds the send buffer of %d bytes", chunkSize, c.limits.sendBufferSize)
	}
	binary.LittleEndian.PutUint32(chunk[4:], uint32(chunkSize))
	chunk = appendPadding(chunk, paddingSize, overhead)
	signature, err := c.policy.asymmetricSign(c.localKey, chunk)
	if err != nil {
		return nil, errors.Wrap(err, "error signing")
	}
	chunk = append(chunk, signature...)
	encrypted := make([]byte, 0, chunkSize)
	encrypted = append(encrypted, chunk[:headerEnd]...)
	for plain := chunk[headerEnd:]; len(plain) > 0; plain = plain[plainBlockSize:] {
		block, err := c.policy.asymmetricEncrypt(c.remoteKey(), plain[:plainBlockSize])
		if err != nil {
			return nil, errors.Wrap(err, "error encrypting")
		}
		encrypted = append(encrypted, block...)
	}
	return encrypted, nil
}

// maxBodySize is how much of a body one symmetric chunk carries.
func (c *channelSecurity) maxBodySize() int {
	space := int(c.limits.sendBufferSize) - messageHeaderSize - symmetricSecurityHeaderSize
	switch {
	case c.encrypted():
		blockSize := c.policy.encryptionBlockSize
		return space/blockSize*blockSize - sequenceHeaderSize - paddingOverhead(blockSize) - c.policy.symmetricSignatureSize()
	case c.signed():
		return space - sequenceHeaderSize - c.policy.symmetricSignatureSize()
	default:
		return space - sequenceHeaderSize
	}
}

func (c *channelSecurity) encodeSymmetric(frame []byte) ([][]byte, error) {
	headerEnd := messageHeaderSize + symmetricSecurityHeaderSize
	if len(frame) < headerEnd+sequenceHeaderSize {
		return nil, errors.New("frame too short")
	}
	token := c.current
	if token == nil {
		return nil, errors.New("the secure channel is not open")
	}
	maxBodySize := c.maxBodySize()
	if maxBodySize <= 0 {
		return nil, errors.Errorf("the send buffer of %d bytes the server takes leaves no room for a message body", c.limits.sendBufferSize)
	}
	body := frame[headerEnd+sequenceHeaderSize:]
	if limit := c.limits.maxSendMessageSize; limit > 0 && len(body) > int(limit) {
		return nil, errors.Errorf("the request of %d bytes exceeds the maximum message size of %d bytes", len(body), limit)
	}
	chunkCount := max(1, (len(body)+maxBodySize-1)/maxBodySize)
	if limit := c.limits.maxSendChunkCount; limit > 0 && chunkCount > int(limit) {
		return nil, errors.Errorf("the request needs %d chunks, more than the maximum of %d", chunkCount, limit)
	}
	requestId := frame[headerEnd+4 : headerEnd+8]
	var block cipher.Block
	if c.encrypted() {
		var err error
		if block, err = aes.NewCipher(token.sending.encryptionKey); err != nil {
			return nil, errors.Wrap(err, "error creating the cipher")
		}
	}
	chunks := make([][]byte, 0, chunkCount)
	for i := range chunkCount {
		piece := body[min(i*maxBodySize, len(body)):min((i+1)*maxBodySize, len(body))]
		chunk := make([]byte, 0, int(c.limits.sendBufferSize))
		chunk = append(chunk, frame[:3]...)
		if i == chunkCount-1 {
			chunk = append(chunk, 'F')
		} else {
			chunk = append(chunk, 'C')
		}
		chunk = binary.LittleEndian.AppendUint32(chunk, 0) // message size, set below
		chunk = binary.LittleEndian.AppendUint32(chunk, c.channelId)
		chunk = binary.LittleEndian.AppendUint32(chunk, token.id)
		chunk = binary.LittleEndian.AppendUint32(chunk, c.nextSendSequence())
		chunk = append(chunk, requestId...)
		chunk = append(chunk, piece...)
		paddingSize := 0
		if c.encrypted() {
			blockSize := c.policy.encryptionBlockSize
			plainSize := len(chunk) - headerEnd + paddingOverhead(blockSize) + c.policy.symmetricSignatureSize()
			paddingSize = (blockSize - plainSize%blockSize) % blockSize
		}
		chunkSize := len(chunk) + paddingSize
		if c.encrypted() {
			chunkSize += paddingOverhead(c.policy.encryptionBlockSize)
		}
		if c.signed() {
			chunkSize += c.policy.symmetricSignatureSize()
		}
		binary.LittleEndian.PutUint32(chunk[4:], uint32(chunkSize))
		if c.encrypted() {
			chunk = appendPadding(chunk, paddingSize, paddingOverhead(c.policy.encryptionBlockSize))
		}
		if c.signed() {
			mac := hmac.New(c.policy.newHash, token.sending.signingKey)
			mac.Write(chunk)
			chunk = mac.Sum(chunk)
		}
		if c.encrypted() {
			cipher.NewCBCEncrypter(block, token.sending.initializationVector).CryptBlocks(chunk[headerEnd:], chunk[headerEnd:])
		}
		chunks = append(chunks, chunk)
	}
	return chunks, nil
}

// decode checks a chunk received and gives the frame of the message once its last chunk is in,
// nil before. Hello, Acknowledge and Error come as they are. A chunk that fails a check ends in
// errSecurityCheckFailed: the channel cannot go on after it.
func (c *channelSecurity) decode(chunk []byte) ([]byte, error) {
	if len(chunk) < 8 {
		return nil, errSecurityCheckFailed
	}
	switch string(chunk[:3]) {
	case "OPN", "MSG", "CLO":
	default:
		return chunk, nil
	}
	c.lock.Lock()
	defer c.lock.Unlock()
	if uint32(len(chunk)) > c.limits.receiveBufferSize {
		c.log.Debug().Int("size", len(chunk)).Uint32("receiveBufferSize", c.limits.receiveBufferSize).Msg("a received chunk exceeds the receive buffer")
		return nil, errSecurityCheckFailed
	}
	var frame []byte
	var err error
	if string(chunk[:3]) == "OPN" {
		frame, err = c.decodeAsymmetric(chunk)
	} else {
		frame, err = c.decodeSymmetric(chunk)
	}
	if err != nil {
		c.log.Debug().Err(err).Str("messageType", string(chunk[:3])).Msg("a received chunk failed the checks of the secure channel")
		return nil, errSecurityCheckFailed
	}
	return frame, nil
}

// checkSequence checks that the sequence number follows the last one received.
func (c *channelSecurity) checkSequence(sequence uint32) error {
	if c.receivedAny && sequence != c.receiveSequence+1 && (c.receiveSequence < lastSequenceNumberBeforeWrap || sequence >= 1024) {
		return errors.Errorf("sequence number %d does not follow %d", sequence, c.receiveSequence)
	}
	c.receivedAny = true
	c.receiveSequence = sequence
	return nil
}

// checkPadding checks the padding before the signature of a decrypted chunk, which ends at
// paddingEnd and is preceded by the sequence header and body from contentStart, and gives where
// the body ends.
func checkPadding(plain []byte, contentStart, paddingEnd, overhead int) (int, error) {
	if paddingEnd-overhead < contentStart+sequenceHeaderSize {
		return 0, errors.New("chunk too short for its padding")
	}
	paddingSize := int(plain[paddingEnd-overhead])
	if overhead == 2 {
		paddingSize |= int(plain[paddingEnd-1]) << 8
	}
	bodyEnd := paddingEnd - overhead - paddingSize
	if bodyEnd < contentStart+sequenceHeaderSize {
		return 0, errors.New("padding size out of range")
	}
	for _, b := range plain[bodyEnd : paddingEnd-overhead] {
		if b != byte(paddingSize) {
			return 0, errors.New("malformed padding")
		}
	}
	return bodyEnd, nil
}

func (c *channelSecurity) decodeAsymmetric(chunk []byte) ([]byte, error) {
	if len(chunk) < messageHeaderSize {
		return nil, errors.New("chunk too short")
	}
	if chunk[3] != 'F' {
		return nil, errors.Errorf("OpenSecureChannel in a chunk of type %q", chunk[3])
	}
	securityHeaderSize, err := asymmetricSecurityHeaderSize(chunk, messageHeaderSize)
	if err != nil {
		return nil, err
	}
	headerEnd := messageHeaderSize + securityHeaderSize
	policyUri, senderCertificate, receiverThumbprint := asymmetricSecurityHeaderFields(chunk[messageHeaderSize:headerEnd])
	expectedPolicy := securityPolicyNoneUri
	if c.policy != nil {
		expectedPolicy = c.policy.uri
	}
	if string(policyUri) != expectedPolicy {
		return nil, errors.Errorf("the security policy %q is not the one of the channel", policyUri)
	}
	plain := chunk
	bodyEnd := len(chunk)
	if c.policy != nil {
		if same, err := sameLeaf(senderCertificate, c.remoteCertificate.Raw); err != nil || !same {
			return nil, errors.New("the sender certificate is not the one the channel was opened to")
		}
		if !hmac.Equal(receiverThumbprint, c.localThumbprint) {
			return nil, errors.New("the receiver thumbprint is not the one of the client certificate")
		}
		cipherBlockSize := c.localKey.Size()
		encrypted := chunk[headerEnd:]
		if len(encrypted) == 0 || len(encrypted)%cipherBlockSize != 0 {
			return nil, errors.New("the encrypted part is not a multiple of the key size")
		}
		plain = make([]byte, headerEnd, len(chunk))
		copy(plain, chunk[:headerEnd])
		for ; len(encrypted) > 0; encrypted = encrypted[cipherBlockSize:] {
			block, err := c.policy.asymmetricDecrypt(c.localKey, encrypted[:cipherBlockSize])
			if err != nil {
				return nil, errors.New("decryption failed")
			}
			plain = append(plain, block...)
		}
		signatureSize := c.remoteKey().Size()
		signatureStart := len(plain) - signatureSize
		if signatureStart < headerEnd+sequenceHeaderSize {
			return nil, errors.New("chunk too short for its signature")
		}
		if err := c.policy.asymmetricVerify(c.remoteKey(), plain[:signatureStart], plain[signatureStart:]); err != nil {
			return nil, errors.New("invalid signature")
		}
		bodyEnd, err = checkPadding(plain, headerEnd, signatureStart, paddingOverhead(cipherBlockSize))
		if err != nil {
			return nil, err
		}
	}
	if bodyEnd < headerEnd+sequenceHeaderSize {
		return nil, errors.New("chunk too short")
	}
	if err := c.checkSequence(binary.LittleEndian.Uint32(plain[headerEnd:])); err != nil {
		return nil, err
	}
	frame := append([]byte(nil), plain[:bodyEnd]...)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(frame)))
	return frame, nil
}

func (c *channelSecurity) decodeSymmetric(chunk []byte) ([]byte, error) {
	headerEnd := messageHeaderSize + symmetricSecurityHeaderSize
	if len(chunk) < headerEnd+sequenceHeaderSize {
		return nil, errors.New("chunk too short")
	}
	if channelId := binary.LittleEndian.Uint32(chunk[8:]); c.current == nil || channelId != c.channelId {
		return nil, errors.Errorf("secure channel %d is not the open one", channelId)
	}
	tokenId := binary.LittleEndian.Uint32(chunk[12:])
	var token *channelToken
	switch {
	case tokenId == c.current.id:
		token = c.current
	case c.previous != nil && tokenId == c.previous.id:
		token = c.previous
	default:
		return nil, errors.Errorf("unknown security token %d", tokenId)
	}
	plain := chunk
	bodyEnd := len(chunk)
	if c.encrypted() {
		blockSize := c.policy.encryptionBlockSize
		if (len(chunk)-headerEnd)%blockSize != 0 {
			return nil, errors.New("the encrypted part is not a multiple of the block size")
		}
		block, err := aes.NewCipher(token.receiving.encryptionKey)
		if err != nil {
			return nil, err
		}
		plain = append([]byte(nil), chunk...)
		cipher.NewCBCDecrypter(block, token.receiving.initializationVector).CryptBlocks(plain[headerEnd:], plain[headerEnd:])
	}
	if c.signed() {
		signatureStart := len(plain) - c.policy.symmetricSignatureSize()
		if signatureStart < headerEnd+sequenceHeaderSize {
			return nil, errors.New("chunk too short for its signature")
		}
		mac := hmac.New(c.policy.newHash, token.receiving.signingKey)
		mac.Write(plain[:signatureStart])
		if !hmac.Equal(mac.Sum(nil), plain[signatureStart:]) {
			return nil, errors.New("invalid signature")
		}
		bodyEnd = signatureStart
		if c.encrypted() {
			var err error
			if bodyEnd, err = checkPadding(plain, headerEnd, signatureStart, paddingOverhead(c.policy.encryptionBlockSize)); err != nil {
				return nil, err
			}
		}
	}
	if err := c.checkSequence(binary.LittleEndian.Uint32(plain[headerEnd:])); err != nil {
		return nil, err
	}
	if token == c.current {
		// The other side took up the current token: the one before it is done.
		c.previous = nil
	}
	requestId := binary.LittleEndian.Uint32(plain[headerEnd+4:])
	messageType := [3]byte(plain[:3])
	piece := plain[headerEnd+sequenceHeaderSize : bodyEnd]
	switch plain[3] {
	case 'A':
		if assembly := c.assemblies[requestId]; assembly != nil && assembly.messageType != messageType {
			return nil, errors.Errorf("abort chunk message type %q does not match pending message type %q for request %d", messageType[:], assembly.messageType[:], requestId)
		}
		// The other side abandoned the message: what came of it is dropped, and the abort,
		// with its error and reason, goes up as it is.
		c.dropAssembly(requestId)
		return c.frame(plain[:headerEnd+sequenceHeaderSize], 'A', piece), nil
	case 'C', 'F':
	default:
		return nil, errors.Errorf("unknown chunk type %q", plain[3])
	}
	assembly := c.assemblies[requestId]
	if assembly == nil {
		if len(c.assemblies) >= maxPendingMessages {
			return nil, errors.Errorf("more than %d messages are being received at once", maxPendingMessages)
		}
		assembly = &chunkAssembly{messageType: messageType}
		c.assemblies[requestId] = assembly
	} else if assembly.messageType != messageType {
		return nil, errors.Errorf("chunk message type %q does not match pending message type %q for request %d", messageType[:], assembly.messageType[:], requestId)
	}
	assembly.chunks++
	if limit := c.limits.maxReceiveChunkCount; limit > 0 && assembly.chunks > limit {
		return nil, errors.Errorf("the message has more than %d chunks", limit)
	}
	if limit := c.limits.maxReceiveMessageSize; limit > 0 && c.assembledBytes+len(piece) > int(limit) {
		return nil, errors.Errorf("the messages exceed the maximum message size of %d bytes", limit)
	}
	assembly.body = append(assembly.body, piece...)
	c.assembledBytes += len(piece)
	if plain[3] == 'C' {
		return nil, nil
	}
	c.dropAssembly(requestId)
	return c.frame(plain[:headerEnd+sequenceHeaderSize], 'F', assembly.body), nil
}

func (c *channelSecurity) dropAssembly(requestId uint32) {
	if assembly, ok := c.assemblies[requestId]; ok {
		c.assembledBytes -= len(assembly.body)
		delete(c.assemblies, requestId)
	}
}

// frame is the frame of a message with the given headers, chunk type and body, as the model reads it.
func (c *channelSecurity) frame(headers []byte, chunkType byte, body []byte) []byte {
	frame := make([]byte, 0, len(headers)+len(body))
	frame = append(frame, headers...)
	frame[3] = chunkType
	frame = append(frame, body...)
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(frame)))
	return frame
}
