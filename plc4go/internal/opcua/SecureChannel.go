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
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"math"
	"math/rand"
	"net"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

const (
	VERSION                       = uint32(0)
	DEFAULT_MAX_CHUNK_COUNT       = 64
	DEFAULT_MAX_MESSAGE_SIZE      = uint32(2097152)
	DEFAULT_RECEIVE_BUFFER_SIZE   = uint32(65535)
	DEFAULT_SEND_BUFFER_SIZE      = uint32(65535)
	REQUEST_TIMEOUT_LONG          = 10000
	PASSWORD_ENCRYPTION_ALGORITHM = "http://www.w3.org/2001/04/xmlenc#rsa-oaep"
	EPOCH_OFFSET                  = 116444736000000000 //Offset between OPC UA epoch time and linux epoch time.
	NONCE_LENGTH                  = 32                 //Client nonce length in bytes (Basic256Sha256 mandates 32-byte nonces).
)

var (
	NULL_STRING          = readWriteModel.NewPascalString(nil)
	NULL_BYTE_STRING     = readWriteModel.NewPascalByteString(-1, nil)
	NULL_EXPANDED_NODEID = readWriteModel.NewExpandedNodeId(false,
		false,
		readWriteModel.NewNodeIdTwoByte(0),
		nil,
		nil,
	)
	BINARY_ENCODING_MASK  = readWriteModel.NewExtensionObjectEncodingMask(false, false, true)
	NULL_EXTENSION_OBJECT = readWriteModel.NewNullExtensionObjectWithMask(NULL_EXPANDED_NODEID,
		readWriteModel.NewExtensionObjectEncodingMask(false, false, false),
	) // Body

	INET_ADDRESS_PATTERN = regexp.MustCompile(`(.(?P<transportCode>tcp))?://(?P<transportHost>[\w.-]+)(:(?P<transportPort>\d*))?`)

	URI_PATTERN                 = regexp.MustCompile(`^(?P<protocolCode>opc)` + INET_ADDRESS_PATTERN.String() + `(?P<transportEndpoint>[\w/=]*)[?]?`)
	APPLICATION_URI             = readWriteModel.NewPascalString(new("urn:apache:plc4x:client"))
	PRODUCT_URI                 = readWriteModel.NewPascalString(new("urn:apache:plc4x:client"))
	APPLICATION_TEXT            = readWriteModel.NewPascalString(new("OPCUA client for the Apache PLC4X:PLC4J project"))
	DEFAULT_CONNECTION_LIFETIME = uint32(36000000)
)

//go:generate go tool plc4xGenerator -type=SecureChannel
type SecureChannel struct {
	sessionName            string
	clientNonce            []byte
	requestHandleGenerator atomic.Uint32
	policyId               readWriteModel.PascalString
	tokenType              readWriteModel.UserTokenType `stringer:"true"`
	// userTokenSecurityPolicy is the security policy URI of the selected user token policy, which
	// says how its secret is encrypted.
	userTokenSecurityPolicy string
	discovery               bool
	certFile                string
	keyStoreFile            string
	ckp                     CertificateKeyPair `secret:"true"` // the client's private key - see Configuration.Ckp
	endpoint                readWriteModel.PascalString
	username                string
	password                string `secret:"true"`
	securityPolicy          string
	publicCertificate       readWriteModel.PascalByteString
	thumbprint              readWriteModel.PascalByteString
	isEncrypted             bool
	senderCertificate       []byte
	// serverCertificateChain is the certificate of the CreateSession response, with any issuers
	// sent along.
	serverCertificateChain    []*x509.Certificate
	senderNonce               []byte
	certificateThumbprint     readWriteModel.PascalByteString
	checkedEndpoints          bool
	encryptionHandler         *EncryptionHandler
	configuration             Configuration `stringer:"true"`
	channelId                 atomic.Uint32
	tokenId                   atomic.Uint32
	authenticationToken       readWriteModel.NodeIdTypeDefinition
	codec                     *MessageCodec
	channelTransactionManager *SecureChannelTransactionManager
	lifetime                  atomic.Uint32 // ms; the keepalive reads it while a renewal sets it
	keepAliveStateChange      sync.Mutex
	keepAliveIndicator        atomic.Bool
	keepAliveWg               sync.WaitGroup
	keepAliveStop             chan struct{} `ignore:"true"` // closed to end the keepalive goroutine
	sendBufferSize            int
	maxMessageSize            int
	endpoints                 []string
	senderSequenceNumber      atomic.Int32

	wg sync.WaitGroup // use to track spawned go routines

	log zerolog.Logger
}

func NewSecureChannel(log zerolog.Logger, ctx DriverContext, configuration Configuration) *SecureChannel {
	s := &SecureChannel{
		configuration:       configuration,
		endpoint:            readWriteModel.NewPascalString(&configuration.Endpoint),
		username:            configuration.Username,
		password:            configuration.Password,
		securityPolicy:      "http://opcfoundation.org/UA/SecurityPolicy#" + configuration.SecurityPolicy,
		sessionName:         "UaSession:" + *APPLICATION_TEXT.GetStringValue() + ":" + utils.RandomString(20),
		authenticationToken: readWriteModel.NewNodeIdTwoByte(0),
		// The client nonce is key-derivation material and therefore must come from a CSPRNG.
		clientNonce:               utils.RandomBytes(NONCE_LENGTH),
		keyStoreFile:              configuration.KeyStoreFile,
		channelTransactionManager: NewSecureChannelTransactionManager(log),
		log:                       log,
	}
	s.requestHandleGenerator.Store(1)
	s.channelId.Store(1)
	s.tokenId.Store(1)
	s.lifetime.Store(DEFAULT_CONNECTION_LIFETIME)
	ckp := configuration.Ckp
	if configuration.SecurityPolicy == "Basic256Sha256" {
		// From server-certificate-file: without it no channel is opened (errNoChannelCertificate).
		s.senderCertificate = configuration.SenderCertificate
		s.encryptionHandler = NewEncryptionHandler(s.log, ckp, s.senderCertificate, configuration.SecurityPolicy)
		certificate := ckp.getCertificate()
		s.publicCertificate = readWriteModel.NewPascalByteString(int32(len(certificate.Raw)), certificate.Raw)
		s.isEncrypted = true

		s.thumbprint = configuration.Thumbprint
		if s.senderCertificate != nil {
			// From server-certificate-file: the channel is opened to it, so name it.
			digest := sha1.Sum(s.senderCertificate)
			s.thumbprint = readWriteModel.NewPascalByteString(int32(len(digest)), digest[:])
		}
	} else {
		s.encryptionHandler = NewEncryptionHandler(s.log, ckp, s.senderCertificate, configuration.SecurityPolicy)
		s.publicCertificate = NULL_BYTE_STRING
		s.thumbprint = NULL_BYTE_STRING
		s.isEncrypted = false
	}
	// As in plc4j, discovery only runs for a channel with a security policy other than None: for
	// None it adds nothing.
	s.discovery = configuration.Discovery && s.isEncrypted

	// Generate a list of endpoints we can use.
	{
		var err error
		address, err := url.Parse("none://" + configuration.Host)
		if err == nil {
			if names, lookupErr := net.LookupHost(address.Host); lookupErr == nil {
				s.endpoints = append(s.endpoints, names[rand.Intn(len(names))])
				s.endpoints = append(s.endpoints, address.Host)
				//s.endpoints = append(s.endpoints, address.Host)//TODO: not sure if golang can do
			} else {
				err = lookupErr
			}
		}
		if err != nil {
			s.log.Warn().Err(err).Msg("Unable to resolve host name. Using original host from connection string which may cause issues connecting to server")
			s.endpoints = append(s.endpoints, address.Host)
		}
	}

	s.channelId.Store(1)
	return s
}

// goWithRecover runs f on the channel's WaitGroup and converts a panic in the connection
// handshake chain into a failed connection instead of killing the whole embedding process.
func (s *SecureChannel) goWithRecover(connection *Connection, errChan chan error, f func()) {
	s.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				s.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
				connection.fireConnectionError(errors.Errorf("panic during connection setup: %v", err), errChan)
			}
		}()
		f()
	})
}

// binaryPayload is the content of the payload of a message the codec parsed (it parses the payload
// as binary). The content is in the payload of the message, not in the message itself.
func binaryPayload(payload readWriteModel.Payload) ([]byte, error) {
	content, ok := payload.(readWriteModel.BinaryPayload)
	if !ok {
		return nil, errors.Errorf("unexpected payload %T", payload)
	}
	return content.GetPayload(), nil
}

func (s *SecureChannel) submit(ctx context.Context, codec *MessageCodec, errorDispatcher func(err error), consumer func(opcuaResponse []byte), buffer utils.WriteBufferByteBased) {
	transactionId := s.channelTransactionManager.getTransactionIdentifier()

	//TODO: We need to split large messages up into chunks if it is larger than the sendBufferSize
	//      This value is negotiated when opening a channel

	messageRequest := readWriteModel.NewOpcuaMessageRequest(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewSecurityHeader(
			s.channelId.Load(),
			s.tokenId.Load(),
		),
		readWriteModel.NewBinaryPayload(
			readWriteModel.NewSequenceHeader(transactionId, transactionId),
			buffer.GetBytes(),
		),
	)

	var apu readWriteModel.OpcuaAPU
	if s.isEncrypted {
		message, err := s.encryptionHandler.encodeMessage(ctx, messageRequest, buffer.GetBytes())
		if err != nil {
			errorDispatcher(err)
			return
		}
		apu, err = readWriteModel.OpcuaAPUParse(ctx, message, false, true)
		if err != nil {
			errorDispatcher(err)
			return
		}
	} else {
		apu = readWriteModel.NewOpcuaAPU(messageRequest)
	}

	requestConsumer := func(transactionId int32) {
		var messageBuffer []byte
		if err := codec.SendRequest(ctx, "submis", apu, func(message spi.Message) bool {
			opcuaAPU, ok := message.(readWriteModel.OpcuaAPU)
			if !ok {
				s.log.Debug().Type("type", message).Msg("Not relevant")
				return false
			}
			if decodedOpcuaAPU, err := s.encryptionHandler.decodeMessage(ctx, opcuaAPU); err != nil {
				s.log.Debug().Err(err).Msg("error decoding")
				return false
			} else {
				opcuaAPU = decodedOpcuaAPU.(readWriteModel.OpcuaAPU)
			}
			messagePDU := opcuaAPU.GetMessage()
			s.log.Trace().Interface("messagePDU", messagePDU).Msg("looking at messagePDU")
			opcuaResponse, ok := messagePDU.(readWriteModel.OpcuaMessageResponse)
			if !ok {
				s.log.Debug().Type("type", message).Msg("Not relevant")
				return false
			}
			if requestId := opcuaResponse.GetMessage().GetSequenceHeader().GetRequestId(); requestId != transactionId {
				s.log.Debug().Int32("requestId", requestId).Int32("transactionId", transactionId).Msg("Not relevant")
				return false
			} else {
				payload, err := binaryPayload(opcuaResponse.GetMessage())
				if err != nil {
					s.log.Debug().Err(err).Msg("Not relevant")
					return false
				}
				messageBuffer = payload
				if !(s.senderSequenceNumber.Add(1) == (opcuaResponse.GetMessage().GetSequenceHeader().GetSequenceNumber())) {
					s.log.Error().
						Int32("senderSequenceNumber", s.senderSequenceNumber.Load()).
						Int32("responseSequenceNumber", opcuaResponse.GetMessage().GetSequenceHeader().GetSequenceNumber()).
						Msg("Sequence number isn't as expected, we might have missed a packet. - senderSequenceNumber != responseSequenceNumber")
					errorDispatcher(errors.New("unexpected sequence number"))
				}
			}
			return true
		}, func(message spi.Message) error {
			opcuaAPU := message.(readWriteModel.OpcuaAPU)
			opcuaAPU, _ = s.encryptionHandler.decodeMessage(ctx, opcuaAPU)
			messagePDU := opcuaAPU.GetMessage()
			s.log.Trace().Interface("messagePDU", messagePDU).Msg("looking at messagePDU")
			opcuaResponse := messagePDU.(readWriteModel.OpcuaMessageResponse)
			if opcuaResponse.GetChunk() == (readWriteModel.ChunkType_FINAL) {
				s.tokenId.Store(opcuaResponse.GetSecurityHeader().GetSecureTokenId())
				s.channelId.Store(opcuaResponse.GetSecurityHeader().GetSecureChannelId())

				consumer(messageBuffer)
			} else {
				s.log.Warn().Interface("chunk", opcuaResponse.GetChunk()).Msg("Message discarded")
			}
			return nil
		}, func(err error) error {
			errorDispatcher(err)
			return nil
		}); err != nil {
			errorDispatcher(err)
		}
	}

	s.log.Debug().Int32("transactionId", transactionId).Msg("Submitting Transaction to TransactionManager")
	if err := s.channelTransactionManager.submit(requestConsumer, transactionId); err != nil {
		s.log.Debug().Err(err).Msg("error submitting")
	}
}

func (s *SecureChannel) onConnect(ctx context.Context, connection *Connection) error {
	s.log.Trace().Msg("on connect")
	// Only the TCP transport supports login.
	s.log.Debug().Msg("Opcua Driver running in ACTIVE mode.")
	s.codec = connection.messageCodec // TODO: why would we need to set that?

	hello := readWriteModel.NewOpcuaHelloRequest(
		readWriteModel.ChunkType_FINAL,
		VERSION,
		readWriteModel.NewOpcuaProtocolLimits(
			DEFAULT_RECEIVE_BUFFER_SIZE,
			DEFAULT_SEND_BUFFER_SIZE,
			DEFAULT_MAX_MESSAGE_SIZE,
			DEFAULT_MAX_CHUNK_COUNT,
		),
		s.endpoint,
	)

	okChan := make(chan struct{}, 1)
	errChan := make(chan error, 1)
	requestConsumer := func(transactionId int32) {
		s.log.Trace().Int32("transactionId", transactionId).Msg("request consumer called")
		if err := s.codec.SendRequest(ctx, "hello", hello, func(message spi.Message) bool {
			opcuaAPU, ok := message.(readWriteModel.OpcuaAPU)
			if !ok {
				s.log.Debug().Type("type", message).Msg("Not relevant")
				return false
			}
			messagePDU := opcuaAPU.GetMessage()
			_, ok = messagePDU.(readWriteModel.OpcuaAcknowledgeResponse)
			if !ok {
				s.log.Debug().Type("type", messagePDU).Msg("Not relevant")
				return false
			}
			return true
		}, func(message spi.Message) error {
			opcuaAPU := message.(readWriteModel.OpcuaAPU)
			messagePDU := opcuaAPU.GetMessage()
			opcuaAcknowledgeResponse := messagePDU.(readWriteModel.OpcuaAcknowledgeResponse)
			s.goWithRecover(connection, errChan, func() {
				s.onConnectOpenSecureChannel(ctx, connection, okChan, errChan, opcuaAcknowledgeResponse)
			})
			return nil
		}, func(err error) error {
			s.log.Debug().Err(err).Msg("error submitting")
			connection.fireConnectionError(err, errChan)
			return nil
		}); err != nil {
			s.log.Debug().Err(err).Msg("error sending")
		}
	}
	if err := s.channelTransactionManager.submit(requestConsumer, s.channelTransactionManager.getTransactionIdentifier()); err != nil {
		s.log.Debug().Err(err).Msg("error submitting")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-okChan:
		return nil
	case err := <-errChan:
		return err
	}
}

func (s *SecureChannel) onConnectOpenSecureChannel(ctx context.Context, connection *Connection, okChan chan struct{}, errChan chan error, response readWriteModel.OpcuaAcknowledgeResponse) {
	if s.isEncrypted && s.senderCertificate == nil {
		connection.fireConnectionError(s.errNoChannelCertificate(), errChan)
		return
	}
	transactionId := s.channelTransactionManager.getTransactionIdentifier()

	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		0, //RequestHandle
		0,
		NULL_STRING,
		REQUEST_TIMEOUT_LONG,
		NULL_EXTENSION_OBJECT)

	var openSecureChannelRequest readWriteModel.OpenSecureChannelRequest
	if s.isEncrypted {
		openSecureChannelRequest = readWriteModel.NewOpenSecureChannelRequest(
			requestHeader,
			VERSION,
			readWriteModel.SecurityTokenRequestType_securityTokenRequestTypeIssue,
			readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt,
			readWriteModel.NewPascalByteString(int32(len(s.clientNonce)), s.clientNonce),
			s.lifetime.Load())
	} else {
		openSecureChannelRequest = readWriteModel.NewOpenSecureChannelRequest(
			requestHeader,
			VERSION,
			readWriteModel.SecurityTokenRequestType_securityTokenRequestTypeIssue,
			readWriteModel.MessageSecurityMode_messageSecurityModeNone,
			NULL_BYTE_STRING,
			s.lifetime.Load())
	}

	identifier := openSecureChannelRequest.GetExtensionId()
	expandedNodeId := readWriteModel.NewExpandedNodeId(
		false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
		nil,
		nil,
	)

	extObject := readWriteModel.NewRootExtensionObject(
		expandedNodeId,
		openSecureChannelRequest,
	)

	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
		s.log.Debug().Err(err).Msg("error serializing")
		connection.fireConnectionError(err, errChan)
		return
	}

	openRequest := readWriteModel.NewOpcuaOpenRequest(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewOpenChannelMessageRequest(
			0,
			readWriteModel.NewPascalString(&s.securityPolicy),
			s.publicCertificate,
			s.thumbprint),
		readWriteModel.NewBinaryPayload(
			readWriteModel.NewSequenceHeader(transactionId, transactionId),
			buffer.GetBytes(),
		),
	)

	var apu readWriteModel.OpcuaAPU

	if s.isEncrypted {
		message, err := s.encryptionHandler.encodeMessage(ctx, openRequest, buffer.GetBytes())
		if err != nil {
			s.log.Debug().Err(err).Msg("error encoding")
			connection.fireConnectionError(err, errChan)
			return
		}
		apu, err = readWriteModel.OpcuaAPUParse(ctx, message, false, true)
		if err != nil {
			s.log.Debug().Err(err).Msg("error parsing")
			connection.fireConnectionError(err, errChan)
			return
		}
	} else {
		apu = readWriteModel.NewOpcuaAPU(openRequest)
	}

	requestConsumer := func(transactionId int32) {
		if err := s.codec.SendRequest(ctx, "open_secure_channel", apu, func(message spi.Message) bool {
			opcuaAPU, ok := message.(readWriteModel.OpcuaAPU)
			if !ok {
				s.log.Debug().Type("type", message).Msg("Not relevant")
				return false
			}
			messagePDU := opcuaAPU.GetMessage()
			openResponse, ok := messagePDU.(readWriteModel.OpcuaOpenResponse)
			if !ok {
				s.log.Debug().Type("type", messagePDU).Msg("Not relevant")
				return false
			}
			return openResponse.GetMessage().GetSequenceHeader().GetRequestId() == transactionId
		}, func(message spi.Message) error {
			opcuaAPU := message.(readWriteModel.OpcuaAPU)
			messagePDU := opcuaAPU.GetMessage()
			opcuaOpenResponse := messagePDU.(readWriteModel.OpcuaOpenResponse)
			if err := s.checkOpenResponseCertificate(opcuaOpenResponse); err != nil {
				connection.fireConnectionError(err, errChan)
				return nil
			}
			payload, err := binaryPayload(opcuaOpenResponse.GetMessage())
			if err != nil {
				connection.fireConnectionError(err, errChan)
				return nil
			}
			readBuffer := utils.NewReadBufferByteBased(payload, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
			extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, readBuffer, false)
			if err != nil {
				return errors.Wrap(err, "error parsing")
			}
			//Store the initial sequence number from the server. there's no requirement for the server and client to use the same starting number.
			s.senderSequenceNumber.Store(opcuaOpenResponse.GetMessage().GetSequenceHeader().GetSequenceNumber())

			if fault, ok := extensionObject.GetBody().(readWriteModel.ServiceFault); ok {
				statusCode := fault.GetResponseHeader().(readWriteModel.ResponseHeader).GetServiceResult().GetStatusCode()
				statusCodeByValue, _ := readWriteModel.OpcuaStatusCodeByValue(statusCode)
				s.log.Error().
					Uint32("statusCode", statusCode).
					Stringer("statusCodeByValue", statusCodeByValue).
					Msg("Failed to connect to opc ua server for the following reason")
				connection.fireConnectionError(errors.New("service fault received"), errChan)
				return nil
			}
			s.log.Debug().Msg("Got Secure Response Connection Response")
			openSecureChannelResponse := extensionObject.GetBody().(readWriteModel.OpenSecureChannelResponse)
			s.tokenId.Store(openSecureChannelResponse.GetSecurityToken().(readWriteModel.ChannelSecurityToken).GetTokenId())
			s.channelId.Store(openSecureChannelResponse.GetSecurityToken().(readWriteModel.ChannelSecurityToken).GetChannelId())
			// The channel is renewed before the lifetime the server gave it ends, as in plc4j.
			s.adoptLifetime(openSecureChannelResponse.GetSecurityToken().(readWriteModel.ChannelSecurityToken).GetRevisedLifetime())
			s.goWithRecover(connection, errChan, func() {
				if s.discovery {
					// As in plc4j: the endpoints are discovered on the channel just opened, and the
					// session is created on it afterwards - no second Hello on this connection.
					s.onConnectGetEndpointsRequest(ctx, connection, okChan, errChan)
				} else {
					s.onConnectCreateSessionRequest(ctx, connection, okChan, errChan)
				}
			})
			return nil
		}, func(err error) error {
			s.log.Debug().Err(err).Msg("error submitting")
			connection.fireConnectionError(err, errChan)
			return nil
		}); err != nil {
			s.log.Debug().Err(err).Msg("a error")
			connection.fireConnectionError(err, errChan)
		}
	}
	s.log.Debug().Int32("transactionId", transactionId).Msg("Submitting OpenSecureChannel with id")
	if err := s.channelTransactionManager.submit(requestConsumer, transactionId); err != nil {
		s.log.Debug().Err(err).Msg("error submitting")
		connection.fireConnectionError(err, errChan)
	}
}

func (s *SecureChannel) onConnectCreateSessionRequest(ctx context.Context, connection *Connection, okChan chan struct{}, errChan chan error) {
	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		0,
		0,
		NULL_STRING,
		REQUEST_TIMEOUT_LONG,
		NULL_EXTENSION_OBJECT)

	applicationName := readWriteModel.NewLocalizedText(
		true,
		true,
		readWriteModel.NewPascalString(new("en")),
		APPLICATION_TEXT)

	var discoveryUrls []readWriteModel.PascalString

	clientDescription := readWriteModel.NewApplicationDescription(APPLICATION_URI,
		PRODUCT_URI,
		applicationName,
		readWriteModel.ApplicationType_applicationTypeClient,
		NULL_STRING,
		NULL_STRING,
		discoveryUrls)

	createSessionRequest := readWriteModel.NewCreateSessionRequest(
		requestHeader,
		clientDescription,
		NULL_STRING,
		s.endpoint,
		readWriteModel.NewPascalString(&s.sessionName),
		readWriteModel.NewPascalByteString(int32(len(s.clientNonce)), s.clientNonce),
		NULL_BYTE_STRING,
		120000,
		0,
	)

	identifier := createSessionRequest.GetExtensionId()
	expandedNodeId := readWriteModel.NewExpandedNodeId(
		false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
		nil,
		nil)

	extObject := readWriteModel.NewRootExtensionObject(
		expandedNodeId,
		createSessionRequest,
	)

	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
		s.log.Debug().Err(err).Msg("error serializing")
		connection.fireConnectionError(err, errChan)
		return
	}

	consumer := func(opcuaResponse []byte) {
		extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, utils.NewReadBufferByteBased(opcuaResponse, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			s.log.Error().Err(err).Msg("error parsing")
			connection.fireConnectionError(err, errChan)
			return
		}
		s.log.Trace().Interface("extensionObject", extensionObject).Msg("looking at message")
		if fault, ok := extensionObject.GetBody().(readWriteModel.ServiceFault); ok {
			statusCode := fault.GetResponseHeader().(readWriteModel.ResponseHeader).GetServiceResult().GetStatusCode()
			statusCodeByValue, _ := readWriteModel.OpcuaStatusCodeByValue(statusCode)
			s.log.Error().
				Uint32("statusCode", statusCode).
				Interface("statusCodeByValue", statusCodeByValue).
				Msg("Failed to connect to opc ua server for the following reason")
			connection.fireConnectionError(errors.New("service fault received"), errChan)
			return
		}
		s.log.Debug().Msg("Got Create Session Response Connection Response")

		unknownExtensionObject := extensionObject.GetBody()
		if responseMessage, ok := unknownExtensionObject.(readWriteModel.CreateSessionResponse); ok {
			s.authenticationToken = responseMessage.GetAuthenticationToken().GetNodeId()

			s.goWithRecover(connection, errChan, func() {
				s.onConnectActivateSessionRequest(ctx, connection, okChan, errChan, responseMessage, responseMessage)
			})
		} else {
			connection.fireConnectionError(errors.Errorf("unexpected answer to CreateSession: %T", unknownExtensionObject), errChan)
		}
	}

	errorDispatcher := func(err error) {
		s.log.Error().Err(err).Msg("Error while waiting for subscription response")
		connection.fireConnectionError(err, errChan)
	}

	s.submit(ctx, connection.messageCodec, errorDispatcher, consumer, buffer)
}

func (s *SecureChannel) onConnectActivateSessionRequest(ctx context.Context, connection *Connection, okChan chan struct{}, errChan chan error, opcuaMessageResponse readWriteModel.CreateSessionResponse, sessionResponse readWriteModel.CreateSessionResponse) {
	if err := s.adoptSessionCertificate(sessionResponse); err != nil {
		s.log.Debug().Err(err).Msg("server certificate refused")
		connection.fireConnectionError(err, errChan)
		return
	}
	s.senderNonce = sessionResponse.GetServerNonce().GetStringValue()
	endpoints := make([]string, 3)
	if address, err := url.Parse(s.configuration.Host); err == nil {
		// Only use the reverse-DNS result on success and with at least one name,
		// otherwise rand.Intn(0) would panic on the empty slice.
		if names, err := net.LookupAddr(address.Host); err == nil && len(names) > 0 {
			endpoints[0] = "opc.tcp://" + names[rand.Intn(len(names))] + ":" + s.configuration.Port + s.configuration.TransportEndpoint
		}
		endpoints[1] = "opc.tcp://" + address.Hostname() + ":" + s.configuration.Port + s.configuration.TransportEndpoint
		//endpoints[2] = "opc.tcp://" + address.getCanonicalHostName() + ":" + s.configuration.getPort() + s.configuration.transportEndpoint// TODO: not sure how to get that in golang
	} else {
		s.log.Debug().Err(err).Msg("error parsing host")
	}

	s.selectEndpoint(sessionResponse.GetServerEndpoints())

	if s.policyId == nil {
		s.log.Error().Msg("Unable to find endpoint - " + endpoints[1])
		// Not err: that is the (usually nil) result of parsing the host, and a nil error here
		// would be reported to the caller as a successful connect.
		connection.fireConnectionError(errors.New("the server offers no endpoint with a matching user token policy"), errChan)
		return
	}

	userIdentityToken, err := s.getIdentityToken(s.tokenType, s.policyId.GetStringValue(), s.userTokenSecurityPolicy)
	if err != nil {
		s.log.Debug().Err(err).Msg("no identity token")
		connection.fireConnectionError(err, errChan)
		return
	}

	requestHandle := s.getRequestHandle()

	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		requestHandle,
		0,
		NULL_STRING,
		REQUEST_TIMEOUT_LONG,
		NULL_EXTENSION_OBJECT)

	clientSignature := readWriteModel.NewSignatureData(NULL_STRING, NULL_BYTE_STRING)

	activateSessionRequest := readWriteModel.NewActivateSessionRequest(
		requestHeader,
		clientSignature,
		nil,
		nil,
		userIdentityToken,
		clientSignature,
	)

	identifier := activateSessionRequest.GetExtensionId()
	expandedNodeId := readWriteModel.NewExpandedNodeId(false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
		nil,
		nil)

	extObject := readWriteModel.NewRootExtensionObject(
		expandedNodeId,
		activateSessionRequest,
	)

	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
		s.log.Debug().Err(err).Msg("error serializing")
		connection.fireConnectionError(err, errChan)
		return
	}

	consumer := func(opcuaResponse []byte) {
		message, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, utils.NewReadBufferByteBased(opcuaResponse, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			s.log.Error().Err(err).Msg("error parsing")
			return
		}
		s.log.Trace().Interface("message", message).Msg("looking at message")
		if fault, ok := message.GetBody().(readWriteModel.ServiceFault); ok {
			statusCode := fault.GetResponseHeader().(readWriteModel.ResponseHeader).GetServiceResult().GetStatusCode()
			statusCodeByValue, _ := readWriteModel.OpcuaStatusCodeByValue(statusCode)
			s.log.Error().
				Uint32("statusCode", statusCode).
				Interface("statusCodeByValue", statusCodeByValue).
				Msg("Failed to connect to opc ua server for the following reason")
			connection.fireConnectionError(errors.New("service fault received"), errChan)
			return
		}
		s.log.Debug().Msg("Got Activate Session Response Connection Response")

		extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, utils.NewReadBufferByteBased(opcuaResponse, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			s.log.Error().Err(err).Msg("error parsing")
			return
		}
		unknownExtensionObject := extensionObject.GetBody()
		if responseMessage, ok := unknownExtensionObject.(readWriteModel.ActivateSessionResponse); ok {
			returnedRequestHandle := responseMessage.GetResponseHeader().(readWriteModel.ResponseHeader).GetRequestHandle()
			if !(requestHandle == returnedRequestHandle) {
				s.log.Error().
					Uint32("requestHandle", requestHandle).
					Uint32("returnedRequestHandle", returnedRequestHandle).
					Msg("Request handle isn't as expected, we might have missed a packet. requestHandle != returnedRequestHandle")
			}

			// Send an event that connection setup is complete.
			s.keepAlive()
			connection.fireConnected(okChan)
		} else {
			connection.fireConnectionError(errors.Errorf("unexpected answer to ActivateSession: %T", unknownExtensionObject), errChan)
		}
	}

	errorDispatcher := func(err error) {
		s.log.Error().Err(err).Msg("Error while waiting for subscription response")
		connection.fireConnectionError(err, errChan)
	}

	s.submit(ctx, connection.messageCodec, errorDispatcher, consumer, buffer)
}

// onDisconnect closes the session and then the secure channel on the server, as plc4j does. The
// CloseSession is answered (or fails, or ctx ends first); the CloseSecureChannel is not: the server
// closes the channel without an answer (OPC UA Part 6), so it is only sent. The channel goes on to
// be closed when the session could not be.
func (s *SecureChannel) onDisconnect(ctx context.Context, connection *Connection) {
	s.log.Info().Msg("disconnecting")
	s.stopKeepAlive()

	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		s.getRequestHandle(),
		0,
		NULL_STRING,
		5000,
		NULL_EXTENSION_OBJECT)

	closeSessionRequest := readWriteModel.NewCloseSessionRequest(
		requestHeader,
		true)

	expandedNodeId := readWriteModel.NewExpandedNodeId(false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(closeSessionRequest.GetExtensionId())),
		nil,
		nil)

	extObject := readWriteModel.NewRootExtensionObject(
		expandedNodeId,
		closeSessionRequest,
	)

	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
		s.log.Debug().Err(err).Msg("error serializing")
		s.sendCloseSecureChannel(ctx, connection)
		return
	}

	sessionClosed := make(chan struct{})
	var closeOnce sync.Once
	finish := func() { closeOnce.Do(func() { close(sessionClosed) }) }

	consumer := func(opcuaResponse []byte) {
		defer finish()
		message, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, utils.NewReadBufferByteBased(opcuaResponse, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
		if err != nil {
			s.log.Debug().Err(err).Msg("error parsing the CloseSession response")
			return
		}
		switch body := message.GetBody().(type) {
		case readWriteModel.CloseSessionResponse:
			s.log.Debug().Msg("Got Close Session Response Connection Response")
		case readWriteModel.ServiceFault:
			var statusCode uint32
			if header, ok := body.GetResponseHeader().(readWriteModel.ResponseHeader); ok && header.GetServiceResult() != nil {
				statusCode = header.GetServiceResult().GetStatusCode()
			}
			s.log.Debug().Uint32("statusCode", statusCode).Msg("the server answered CloseSession with a service fault")
		default:
			s.log.Debug().Type("body", body).Msg("unexpected answer to CloseSession")
		}
	}

	errorDispatcher := func(err error) {
		s.log.Debug().Err(err).Msg("Error while waiting for close session response")
		finish()
	}

	s.submit(ctx, connection.messageCodec, errorDispatcher, consumer, buffer)
	select {
	case <-sessionClosed:
	case <-ctx.Done():
		s.log.Debug().Err(ctx.Err()).Msg("no answer to CloseSession")
	}
	s.sendCloseSecureChannel(ctx, connection)
}

// sendCloseSecureChannel sends the CloseSecureChannel request. No answer is waited for: the server
// closes the channel without one.
func (s *SecureChannel) sendCloseSecureChannel(ctx context.Context, connection *Connection) {
	transactionId := s.channelTransactionManager.getTransactionIdentifier()

	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		0, //RequestHandle
		0,
		NULL_STRING,
		REQUEST_TIMEOUT_LONG,
		NULL_EXTENSION_OBJECT)

	closeSecureChannelRequest := readWriteModel.NewCloseSecureChannelRequest(requestHeader)

	identifier := closeSecureChannelRequest.GetExtensionId()
	expandedNodeId := readWriteModel.NewExpandedNodeId(
		false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
		nil,
		nil,
	)

	closeRequest := readWriteModel.NewOpcuaCloseRequest(
		readWriteModel.ChunkType_FINAL,
		readWriteModel.NewSecurityHeader(s.channelId.Load(), s.tokenId.Load()),
		readWriteModel.NewExtensiblePayload(
			readWriteModel.NewSequenceHeader(transactionId, transactionId),
			readWriteModel.NewRootExtensionObject(
				expandedNodeId,
				closeSecureChannelRequest,
			),
		),
	)

	apu := readWriteModel.NewOpcuaAPU(closeRequest)

	requestConsumer := func(transactionId int32) {
		if err := connection.messageCodec.Send(ctx, "disconnect_secure_channel", apu); err != nil {
			s.log.Debug().Err(err).Msg("error sending CloseSecureChannel")
		}
	}
	s.log.Debug().Int32("transactionId", transactionId).Msg("Submitting CloseSecureChannel with id")
	if err := s.channelTransactionManager.submit(requestConsumer, transactionId); err != nil {
		s.log.Debug().Err(err).Msg("error submitting")
	}
}

// onConnectGetEndpointsRequest discovers the endpoints of the server on the secure channel opened
// by onConnectOpenSecureChannel, before the session is created on that same channel - the order
// plc4j has. The channel is opened to the certificate of server-certificate-file, so the answer
// is protected; it is checked as plc4j checks it (checkDiscoveredEndpoints), and the connect fails
// if it does not hold.
func (s *SecureChannel) onConnectGetEndpointsRequest(ctx context.Context, connection *Connection, okChan chan struct{}, errChan chan error) {
	s.log.Debug().Msg("Opcua Driver running in ACTIVE mode, discovering endpoints")
	requestHeader := readWriteModel.NewRequestHeader(
		s.getAuthenticationToken(),
		s.getCurrentDateTime(),
		0, //RequestHandle
		0,
		NULL_STRING,
		REQUEST_TIMEOUT_LONG,
		NULL_EXTENSION_OBJECT)

	endpointsRequest := readWriteModel.NewGetEndpointsRequest(
		requestHeader,
		s.endpoint,
		nil,
		nil)

	identifier := endpointsRequest.GetExtensionId()
	expandedNodeId := readWriteModel.NewExpandedNodeId(
		false, //Namespace Uri Specified
		false, //Server Index Specified
		readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
		nil,
		nil,
	)

	extObject := readWriteModel.NewRootExtensionObject(
		expandedNodeId,
		endpointsRequest,
	)

	buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
		s.log.Debug().Err(err).Msg("error serializing")
		connection.fireConnectionError(err, errChan)
		return
	}

	consumer := func(opcuaResponse []byte) {
		// Not on the receive worker of the codec this runs on: failing the connect disconnects the
		// codec, which waits for that worker.
		s.goWithRecover(connection, errChan, func() {
			s.onConnectGetEndpointsResponse(ctx, connection, okChan, errChan, opcuaResponse)
		})
	}

	errorDispatcher := func(err error) {
		s.log.Debug().Err(err).Msg("error discovering endpoints")
		connection.fireConnectionError(err, errChan)
	}

	s.submit(ctx, connection.messageCodec, errorDispatcher, consumer, buffer)
}

// onConnectGetEndpointsResponse checks the answer to GetEndpoints and creates the session on the
// same channel if it holds; otherwise the connect fails.
func (s *SecureChannel) onConnectGetEndpointsResponse(ctx context.Context, connection *Connection, okChan chan struct{}, errChan chan error, opcuaResponse []byte) {
	extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, utils.NewReadBufferByteBased(opcuaResponse, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian)), false)
	if err != nil {
		s.log.Debug().Err(err).Msg("error parsing")
		connection.fireConnectionError(errors.Wrap(err, "error parsing the GetEndpoints response"), errChan)
		return
	}
	var response readWriteModel.GetEndpointsResponse
	switch body := extensionObject.GetBody().(type) {
	case readWriteModel.GetEndpointsResponse:
		response = body
	case readWriteModel.ServiceFault:
		var statusCode uint32
		if header, ok := body.GetResponseHeader().(readWriteModel.ResponseHeader); ok && header.GetServiceResult() != nil {
			statusCode = header.GetServiceResult().GetStatusCode()
		}
		statusCodeByValue, _ := readWriteModel.OpcuaStatusCodeByValue(statusCode)
		connection.fireConnectionError(errors.Errorf("the server answered GetEndpoints with %s (0x%x)", statusCodeByValue, statusCode), errChan)
		return
	default:
		connection.fireConnectionError(errors.Errorf("unexpected answer %T to GetEndpoints", body), errChan)
		return
	}
	if err := s.checkDiscoveredEndpoints(response.GetEndpoints()); err != nil {
		connection.fireConnectionError(err, errChan)
		return
	}
	s.log.Info().Str("endpoint", *s.endpoint.GetStringValue()).Msg("Finished discovery of communication endpoint")
	s.onConnectCreateSessionRequest(ctx, connection, okChan, errChan)
}

func (s *SecureChannel) keepAlive() {
	ctx := context.TODO()
	s.keepAliveStateChange.Lock()
	defer s.keepAliveStateChange.Unlock()
	if s.keepAliveIndicator.Load() {
		s.log.Warn().Msg("keepalive already running")
		return
	}
	s.keepAliveIndicator.Store(true)
	stop := make(chan struct{})
	s.keepAliveStop = stop
	s.keepAliveWg.Go(func() {
		defer s.keepAliveIndicator.Store(false)
		defer s.log.Info().Msg("ending keepalive")
		for (s.codec == nil || s.codec.IsRunning()) && s.keepAliveIndicator.Load() {
			sleepTime := time.Duration(math.Ceil(float64(s.lifetime.Load())*0.75)) * time.Millisecond
			s.log.Trace().Dur("sleepTime", sleepTime).Msg("Sleeping")
			// The wait ends early when the channel is closed: the lifetime is hours, and the
			// connection waits for this goroutine when it closes.
			timer := time.NewTimer(sleepTime)
			select {
			case <-stop:
				timer.Stop()
				return
			case <-timer.C:
			}

			transactionId := s.channelTransactionManager.getTransactionIdentifier()

			requestHeader := readWriteModel.NewRequestHeader(
				s.getAuthenticationToken(),
				s.getCurrentDateTime(),
				0, //RequestHandle
				0,
				NULL_STRING,
				REQUEST_TIMEOUT_LONG,
				NULL_EXTENSION_OBJECT,
			)

			var openSecureChannelRequest readWriteModel.OpenSecureChannelRequest
			if s.isEncrypted {
				openSecureChannelRequest = readWriteModel.NewOpenSecureChannelRequest(
					requestHeader,
					VERSION,
					readWriteModel.SecurityTokenRequestType_securityTokenRequestTypeRenew,
					readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt,
					readWriteModel.NewPascalByteString(int32(len(s.clientNonce)), s.clientNonce),
					s.lifetime.Load())
			} else {
				openSecureChannelRequest = readWriteModel.NewOpenSecureChannelRequest(
					requestHeader,
					VERSION,
					readWriteModel.SecurityTokenRequestType_securityTokenRequestTypeRenew,
					readWriteModel.MessageSecurityMode_messageSecurityModeNone,
					NULL_BYTE_STRING,
					s.lifetime.Load())
			}
			identifier := openSecureChannelRequest.GetExtensionId()
			expandedNodeId := readWriteModel.NewExpandedNodeId(false, //Namespace Uri Specified
				false, //Server Index Specified
				readWriteModel.NewNodeIdFourByte(0, uint16(identifier)),
				nil,
				nil)

			extObject := readWriteModel.NewRootExtensionObject(
				expandedNodeId,
				openSecureChannelRequest,
			)

			buffer := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
			if err := extObject.SerializeWithWriteBuffer(ctx, buffer); err != nil {
				s.log.Error().Err(err).Msg("error serializing")
				return
			}

			openRequest := readWriteModel.NewOpcuaOpenRequest(
				readWriteModel.ChunkType_FINAL,
				// A renewal of the open channel, as in plc4j, not a new one.
				readWriteModel.NewOpenChannelMessageRequest(int32(s.channelId.Load()),
					readWriteModel.NewPascalString(&s.securityPolicy),
					s.publicCertificate,
					s.thumbprint,
				),
				readWriteModel.NewBinaryPayload(
					readWriteModel.NewSequenceHeader(transactionId, transactionId),
					buffer.GetBytes(),
				),
			)

			var apu readWriteModel.OpcuaAPU

			if s.isEncrypted {
				message, err := s.encryptionHandler.encodeMessage(ctx, openRequest, buffer.GetBytes())
				if err != nil {
					s.log.Error().Err(err).Msg("error encoding")
					return
				}
				apu, err = readWriteModel.OpcuaAPUParse(ctx, message, false, true)
				if err != nil {
					s.log.Error().Err(err).Msg("error parsing")
					return
				}
			} else {
				apu = readWriteModel.NewOpcuaAPU(openRequest)
			}

			requestConsumer := func(transactionId int32) {
				if err := s.codec.SendRequest(ctx, "keep_alive", apu, func(message spi.Message) bool {
					opcuaAPU, ok := message.(readWriteModel.OpcuaAPU)
					if !ok {
						s.log.Debug().Type("type", message).Msg("Not relevant")
						return false
					}
					messagePDU := opcuaAPU.GetMessage()
					openResponse, ok := messagePDU.(readWriteModel.OpcuaOpenResponse)
					if !ok {
						s.log.Debug().Type("type", messagePDU).Msg("Not relevant")
						return false
					}
					return openResponse.GetMessage() != nil && openResponse.GetMessage().GetSequenceHeader() != nil &&
						openResponse.GetMessage().GetSequenceHeader().GetRequestId() == transactionId
				}, func(message spi.Message) error {
					opcuaOpenResponse := message.(readWriteModel.OpcuaAPU).GetMessage().(readWriteModel.OpcuaOpenResponse)
					if err := s.checkOpenResponseCertificate(opcuaOpenResponse); err != nil {
						s.log.Error().Err(err).Msg("the renewed secure channel is not adopted")
						return err
					}
					payload, err := binaryPayload(opcuaOpenResponse.GetMessage())
					if err != nil {
						return err
					}
					readBuffer := utils.NewReadBufferByteBased(payload, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
					extensionObject, err := readWriteModel.ExtensionObjectParseWithBuffer[readWriteModel.ExtensionObject](ctx, readBuffer, false)
					if err != nil {
						return errors.Wrap(err, "error parsing")
					}

					// The server counts the answer in its sequence numbers, as the first one.
					s.senderSequenceNumber.Store(opcuaOpenResponse.GetMessage().GetSequenceHeader().GetSequenceNumber())

					if fault, ok := extensionObject.GetBody().(readWriteModel.ServiceFault); ok {
						statusCode := fault.GetResponseHeader().(readWriteModel.ResponseHeader).GetServiceResult().GetStatusCode()
						statusCodeByValue, _ := readWriteModel.OpcuaStatusCodeByValue(statusCode)
						s.log.Error().
							Uint32("statusCode", statusCode).
							Stringer("statusCodeByValue", statusCodeByValue).
							Msg("Failed to connect to opc ua server for the following reason")
					} else if openSecureChannelResponse, ok := extensionObject.GetBody().(readWriteModel.OpenSecureChannelResponse); ok {
						s.log.Debug().Msg("Got Secure Response Connection Response")
						if token, ok := openSecureChannelResponse.GetSecurityToken().(readWriteModel.ChannelSecurityToken); ok {
							s.tokenId.Store(token.GetTokenId())
							s.channelId.Store(token.GetChannelId())
							s.adoptLifetime(token.GetRevisedLifetime())
						}
					} else {
						s.log.Error().Type("body", extensionObject.GetBody()).Msg("unexpected answer to the renewal of the channel")
					}
					return nil
				}, func(err error) error {
					s.log.Debug().Err(err).Msg("error submitting")
					return nil
				}); err != nil {
					s.log.Debug().Err(err).Msg("a error")
				}
			}
			s.log.Debug().Int32("transactionId", transactionId).Msg("Submitting OpenSecureChannel with id")
			if err := s.channelTransactionManager.submit(requestConsumer, transactionId); err != nil {
				s.log.Debug().Err(err).Msg("error submitting")
			}
		}
	})
	return
}

// adoptLifetime takes the lifetime the server gave the channel; a lifetime of 0 keeps the one asked for.
func (s *SecureChannel) adoptLifetime(lifetime uint32) {
	if lifetime > 0 {
		s.lifetime.Store(lifetime)
	}
}

// stopKeepAlive ends the keepalive goroutine, if one runs, and waits for it.
func (s *SecureChannel) stopKeepAlive() {
	s.keepAliveStateChange.Lock()
	if s.keepAliveStop != nil {
		close(s.keepAliveStop)
		s.keepAliveStop = nil
	}
	s.keepAliveIndicator.Store(false)
	s.keepAliveStateChange.Unlock()
	s.keepAliveWg.Wait()
}

// getRequestHandle returns the next request handle
func (s *SecureChannel) getRequestHandle() uint32 {
	return s.requestHandleGenerator.Add(1) - 1
}

// getAuthenticationToken returns the authentication token for the current connection
func (s *SecureChannel) getAuthenticationToken() readWriteModel.NodeId {
	if s.authenticationToken == nil {
		panic("authenticationToken should be set at this point")
	}
	return readWriteModel.NewNodeId(s.authenticationToken)
}

// getChannelId gets the Channel identifier for the current channel
func (s *SecureChannel) getChannelId() uint32 {
	return s.channelId.Load()
}

// getTokenId gets the Token Identifier
func (s *SecureChannel) getTokenId() uint32 {
	return s.tokenId.Load()
}

// selectEndpoint Selects the endpoint to use based on the connection string provided.
//   - If Discovery is disabled it will use the host address return from the server
//   - Only an endpoint with the security policy and the message security mode of the channel
//     counts, as in plc4j: one with either alone would give a session with less protection
//     than the configuration asked for.
//   - @param endpoints - The endpoints the server returned (CreateSession or GetEndpoints)
//   - leaves policyId nil if no endpoint with a compatible policy is found.
func (s *SecureChannel) selectEndpoint(endpoints []readWriteModel.EndpointDescription) {
	// Nothing from an earlier session carries over into the choice.
	s.policyId = nil
	s.tokenType = 0xffffffff
	s.userTokenSecurityPolicy = ""
	// Get a list of the endpoints which match ours.
	var filteredEndpoints []readWriteModel.EndpointDescription
	for _, endpointDescription := range endpoints {
		if endpointDescription == nil || !s.hasChannelPolicyAndMode(endpointDescription) {
			continue
		}
		if s.isEndpoint(endpointDescription) {
			filteredEndpoints = append(filteredEndpoints, endpointDescription)
		}
	}

	//Determine if the requested security policy is included in the endpoint
	for _, endpoint := range filteredEndpoints {
		userIdentityTokens := make([]readWriteModel.UserTokenPolicy, len(endpoint.GetUserIdentityTokens()))
		for i, definition := range endpoint.GetUserIdentityTokens() {
			userIdentityTokens[i] = definition.(readWriteModel.UserTokenPolicy)
		}
		s.hasIdentity(endpoint, userIdentityTokens)
	}

	if s.policyId == nil {
		s.log.Error().Strs("endpoints", s.endpoints).Msg("Unable to find endpoint")
		return
	}

	if s.tokenType == 0xffffffff { // TODO: what did we use as undefined
		s.log.Error().Strs("endpoints", s.endpoints).Msg("Unable to find Security Policy for endpoint")
		return
	}
}

// hasChannelPolicyAndMode says whether the endpoint has the security policy and the message security
// mode the secure channel was opened with.
func (s *SecureChannel) hasChannelPolicyAndMode(endpoint readWriteModel.EndpointDescription) bool {
	policy := endpoint.GetSecurityPolicyUri()
	if policy == nil || policy.GetStringValue() == nil || *policy.GetStringValue() != s.securityPolicy {
		return false
	}
	mode := readWriteModel.MessageSecurityMode_messageSecurityModeNone
	if s.isEncrypted {
		mode = readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
	}
	return endpoint.GetSecurityMode() == mode
}

// isEndpoint checks each component of the return endpoint description against the connection string.
//   - If all are correct then return true.
//   - @param endpoint - EndpointDescription returned from server
//   - @return true if this endpoint matches our configuration
//   - @return error - If the returned endpoint string doesn't match the format expected
func (s *SecureChannel) isEndpoint(endpoint readWriteModel.EndpointDescription) bool {
	if endpoint.GetEndpointUrl() == nil || endpoint.GetEndpointUrl().GetStringValue() == nil {
		return false
	}
	// Split up the connection string into its individual segments.
	matches := utils.GetSubgroupMatches(URI_PATTERN, *endpoint.GetEndpointUrl().GetStringValue())
	if len(matches) == 0 {
		s.log.Error().Interface("endpoint", endpoint).Msg("Endpoint returned from the server doesn't match the format '{protocol-code}:({transport-code})?//{transport-host}(:{transport-port})(/{transport-endpoint})'")
		return false
	}
	s.log.Trace().
		Str("transportHost", matches["transportHost"]).
		Str("transportPort", matches["transportPort"]).
		Str("transportEndpoint", matches["transportEndpoint"]).
		Msg("Using Endpoint")

	if s.configuration.Discovery && !slices.Contains(s.endpoints, matches["transportHost"]) {
		return false
	}

	if s.configuration.Port != matches["transportPort"] {
		return false
	}

	if s.configuration.TransportEndpoint != matches["transportEndpoint"] {
		return false
	}

	if !s.configuration.Discovery {
		s.configuration.Host = matches["transportHost"]
	}

	return true
}

// hasIdentity confirms that a policy that matches the connection string is available from
//   - the returned endpoints. It sets the policyId, tokenType and userTokenSecurityPolicy for the policy to use.
//   - A policy that encrypts the token is kept over a later one of the same type that does not, as plc4j
//     prefers one (userTokenProtection).
//   - @param endpoint - the endpoint description the policies belong to.
//   - @param policies - A list of policies returned with the endpoint description.
func (s *SecureChannel) hasIdentity(endpoint readWriteModel.EndpointDescription, policies []readWriteModel.UserTokenPolicy) {
	for _, identityToken := range policies {
		anonymous := identityToken.GetTokenType() == readWriteModel.UserTokenType_userTokenTypeAnonymous && s.username == ""
		userName := identityToken.GetTokenType() == readWriteModel.UserTokenType_userTokenTypeUserName && s.username != ""
		if !anonymous && !userName {
			continue
		}
		tokenSecurityPolicy := s.userTokenSecurityPolicyOf(endpoint, identityToken)
		if s.policyId != nil && s.tokenType == identityToken.GetTokenType() &&
			userTokenProtection(tokenSecurityPolicy) < userTokenProtection(s.userTokenSecurityPolicy) {
			continue
		}
		s.policyId = identityToken.GetPolicyId()
		s.tokenType = identityToken.GetTokenType()
		s.userTokenSecurityPolicy = tokenSecurityPolicy
	}
}

// userTokenProtection ranks user token security policies: one this driver encrypts with, then one
// that encrypts in a way this driver does not support (taking it fails the connection rather than
// sending the password in a weaker form than plc4j would), then None.
func userTokenProtection(tokenSecurityPolicy string) int {
	encryption, known := userTokenEncryptions[tokenSecurityPolicy]
	switch {
	case known && encryption.algorithm == "" && encryption.unsupported == "":
		return 0
	case !known || encryption.unsupported != "":
		return 1
	default:
		return 2
	}
}

// userTokenSecurityPolicyOf is the security policy governing a user identity token: the one its
// policy names, or, when it names none (or one unknown here), the endpoint's, as in plc4j (OPC UA
// Part 4, UserTokenPolicy). An endpoint naming none falls back to the channel's.
func (s *SecureChannel) userTokenSecurityPolicyOf(endpoint readWriteModel.EndpointDescription, identityToken readWriteModel.UserTokenPolicy) string {
	if uri := identityToken.GetSecurityPolicyUri(); uri != nil && uri.GetStringValue() != nil && *uri.GetStringValue() != "" {
		if _, known := userTokenEncryptions[*uri.GetStringValue()]; known {
			return *uri.GetStringValue()
		}
		s.log.Warn().Str("securityPolicy", *uri.GetStringValue()).Msg("Unknown user token security policy, falling back to the endpoint policy")
	}
	if endpoint != nil {
		if uri := endpoint.GetSecurityPolicyUri(); uri != nil && uri.GetStringValue() != nil {
			if _, known := userTokenEncryptions[*uri.GetStringValue()]; known {
				return *uri.GetStringValue()
			}
		}
	}
	return s.securityPolicy
}

// getIdentityToken creates an IdentityToken to authenticate with a server.
//   - @param tokenType      the token type
//   - @param policyId 	 	 the policy id
//   - @param tokenSecurityPolicy the security policy URI of the user token policy
//   - @return returns an ExtensionObject with an IdentityToken, or an error when none may or can be built.
//
// A UserName token's password is encrypted as the security policy of the user token policy says
// (userTokenEncryptions), to the server certificate of the CreateSession response, as plc4j does.
// With security policy None it is sent as it is, which only allow-insecure-credentials allows. On a
// channel with security policy None the certificate arrived unauthenticated: unless it is trusted
// (checkCertificateForCredentials), the token is refused without allow-insecure-credentials, as the
// encryption would not keep the password from whoever presented that certificate. The checks sit
// before the password is touched, so a refused token leaves nothing behind to send.
func (s *SecureChannel) getIdentityToken(tokenType readWriteModel.UserTokenType, policyId *string, tokenSecurityPolicy string) (readWriteModel.ExtensionObject, error) {
	switch tokenType {
	case readWriteModel.UserTokenType_userTokenTypeAnonymous:
		//If we aren't using authentication tell the server we would like to log in anonymously
		anonymousIdentityToken := readWriteModel.NewAnonymousIdentityToken(readWriteModel.NewPascalString(policyId))
		extExpandedNodeId := readWriteModel.NewExpandedNodeId(
			false, //Namespace Uri Specified
			false, //Server Index Specified
			readWriteModel.NewNodeIdFourByte(0, uint16(anonymousIdentityToken.GetExtensionId())),
			nil,
			nil,
		)
		return readWriteModel.NewBinaryExtensionObjectWithMask(
			extExpandedNodeId,
			BINARY_ENCODING_MASK,
			anonymousIdentityToken,
		), nil
	case readWriteModel.UserTokenType_userTokenTypeUserName:
		encryption, known := userTokenEncryptions[tokenSecurityPolicy]
		if !known {
			return nil, errors.Errorf("the user token security policy %q is not supported", tokenSecurityPolicy)
		}
		if encryption.unsupported != "" {
			return nil, errors.Errorf("the user token security policy %s is not supported: %s", tokenSecurityPolicy, encryption.unsupported)
		}
		passwordBytes := []byte(s.password)
		var tokenPassword []byte
		encryptionAlgorithm := NULL_STRING
		if encryption.algorithm == "" {
			// Security policy None: the password goes as it is, without a length prefix or nonce.
			if !s.configuration.AllowInsecureCredentials {
				return nil, errPlaintextCredentials
			}
			s.log.Warn().
				Str("username", s.username).
				Msg("allow-insecure-credentials is set: sending the password unencrypted, as the user token policy has security policy None")
			tokenPassword = passwordBytes
		} else {
			if err := s.checkCertificateForCredentials(); err != nil {
				if !s.configuration.AllowInsecureCredentials {
					return nil, err
				}
				s.log.Warn().
					Str("username", s.username).
					Err(err).
					Msg("allow-insecure-credentials is set: sending the password encrypted to a server certificate that is not trusted")
			}
			// Encrypt the length of password and server nonce (int32, little endian), the password and
			// the server nonce to the server's public key, as plc4j does.
			encodeablePassword := binary.LittleEndian.AppendUint32(nil, uint32(len(passwordBytes)+len(s.senderNonce)))
			encodeablePassword = append(encodeablePassword, passwordBytes...)
			encodeablePassword = append(encodeablePassword, s.senderNonce...)
			encryptedPassword, err := s.encryptionHandler.encryptPassword(encodeablePassword, encryption)
			if err != nil {
				return nil, errors.Wrap(err, "error encrypting password")
			}
			tokenPassword = encryptedPassword
			encryptionAlgorithm = readWriteModel.NewPascalString(new(encryption.algorithm))
		}
		userNameIdentityToken := readWriteModel.NewUserNameIdentityToken(
			readWriteModel.NewPascalString(policyId),
			readWriteModel.NewPascalString(&s.username),
			readWriteModel.NewPascalByteString(int32(len(tokenPassword)), tokenPassword),
			encryptionAlgorithm,
		)
		extExpandedNodeId := readWriteModel.NewExpandedNodeId(
			false, //Namespace Uri Specified
			false, //Server Index Specified
			readWriteModel.NewNodeIdFourByte(0, uint16(userNameIdentityToken.GetExtensionId())),
			nil,
			nil)
		return readWriteModel.NewBinaryExtensionObjectWithMask(
			extExpandedNodeId,
			BINARY_ENCODING_MASK,
			userNameIdentityToken,
		), nil
	}
	return nil, errors.Errorf("user token type %s is not supported", tokenType)
}

func (s *SecureChannel) getCurrentDateTime() int64 {
	return (time.Now().UnixMilli() * 10000) + EPOCH_OFFSET
}
