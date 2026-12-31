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
	"encoding/binary"
	"sync"
	"sync/atomic"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

//go:generate go tool plc4xGenerator -type=MessageCodec
type MessageCodec struct {
	_default.DefaultCodec

	stateChange sync.Mutex
	// sendLock keeps the chunks of a message together and their sequence numbers in order.
	sendLock sync.Mutex `ignore:"true"`
	// security is the secure conversation of the channel, which the secure channel sets before it
	// sends Hello; until then, frames pass as they are.
	security atomic.Pointer[channelSecurity] `ignore:"true"`

	passLogToModel bool `ignore:"true"`
	log            zerolog.Logger
}

var (
	_ spi.TransportInstanceExposer = (*MessageCodec)(nil)
)

func NewMessageCodec(transportInstance transports.TransportInstance, _options ...options.WithOption) *MessageCodec {
	passLoggerToModel, _ := options.ExtractPassLoggerToModel(_options...)
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	codec := &MessageCodec{
		passLogToModel: passLoggerToModel,
		log:            customLogger,
	}
	codec.DefaultCodec = _default.NewDefaultCodec(codec, transportInstance, _options...)
	return codec
}

// setSecurity takes up the secure conversation of the channel for what is sent and received from now on.
func (m *MessageCodec) setSecurity(security *channelSecurity) {
	m.security.Store(security)
}

func (m *MessageCodec) GetCodec() spi.MessageCodec {
	return m
}

func (m *MessageCodec) isFatalTransportError(err error) bool {
	if err == nil || transports.ErrorIs(err, context.DeadlineExceeded) || transports.ErrorIs(err, context.Canceled) {
		return false
	}
	if transport := m.GetTransportInstance(); transport != nil {
		return transport.ClassifyError(err) == transports.TransportErrorFatal
	}
	return false
}

func (m *MessageCodec) wrapFatalTransportError(err error, msg string) error {
	if err == nil {
		return nil
	}
	return transports.NewTransportError(transports.TransportErrorFatal, errors.Wrap(err, msg))
}

func (m *MessageCodec) Send(ctx context.Context, interactionInfo string, message spi.Message) error {
	// Cast the message to the correct type of struct
	opcuaApu, ok := message.(readWriteModel.OpcuaAPU)
	if !ok {
		if message, ok := message.(readWriteModel.MessagePDU); ok {
			opcuaApu = readWriteModel.NewOpcuaAPU(message)
		} else {
			return errors.Errorf("Invalid message type %T", message)
		}
	}
	// The type only: the body can carry the password of a UserName token, which goes as it is
	// when the user token policy has security policy None (allow-insecure-credentials).
	m.log.Trace().Str("interactionInfo", interactionInfo).Type("messageType", opcuaApu.GetMessage()).Msg("Sending message")

	// Serialize the request
	wbbb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	if err := opcuaApu.SerializeWithWriteBuffer(ctx, wbbb); err != nil {
		return errors.Wrap(err, "error serializing request")
	}

	m.sendLock.Lock()
	defer m.sendLock.Unlock()
	chunks := [][]byte{wbbb.GetBytes()}
	if security := m.security.Load(); security != nil {
		var err error
		if chunks, err = security.encode(wbbb.GetBytes()); err != nil {
			return errors.Wrap(err, "error securing request")
		}
	}
	// Send it to the PLC
	for _, chunk := range chunks {
		if err := m.GetTransportInstance().Write(ctx, chunk); err != nil {
			// The sequence numbers of the chunks are given out: the channel cannot go on after a
			// message that went out in part, or not at all.
			if security := m.security.Load(); security != nil {
				security.breakOff()
			}
			return errors.Wrap(err, "error sending request")
		}
	}
	m.log.Trace().Msg("bytes written to transport instance")
	return nil
}

func (m *MessageCodec) Receive(ctx context.Context) (spi.Message, error) {
	m.log.Trace().Msg("Receive")
	ti := m.GetTransportInstance()
	if !ti.IsConnected() {
		return nil, errors.New("Transport instance not connected")
	}

	if err := ti.FillBuffer(ctx, func(pos uint, currentByte byte, reader transports.ExtendedReader) bool {
		m.log.Trace().Uint("pos", pos).Uint8("currentByte", currentByte).Msg("filling")
		numBytesAvailable, err := ti.GetNumBytesAvailableInBuffer()
		if err != nil {
			m.log.Debug().Err(err).Msg("error getting available bytes")
			return false
		}
		m.log.Trace().Uint32("numBytesAvailable", numBytesAvailable).Msg("check available bytes < 8")
		return numBytesAvailable < 8
	}); err != nil {
		if m.isFatalTransportError(err) {
			return nil, m.wrapFatalTransportError(err, "error filling buffer")
		}
		m.log.Debug().Err(err).Msg("error filling buffer")
	}

	data, err := ti.PeekReadableBytes(ctx, 8)
	if err != nil {
		if m.isFatalTransportError(err) {
			return nil, m.wrapFatalTransportError(err, "error peeking")
		}
		m.log.Debug().Err(err).Msg("error peeking")
		return nil, nil
	}
	numberOfBytesToRead := binary.LittleEndian.Uint32(data[4:8])
	if numberOfBytesToRead < 8 {
		return nil, transports.NewTransportError(transports.TransportErrorFatal, errors.Errorf("received message length %d is shorter than its header", numberOfBytesToRead))
	}
	// The driver advertises DEFAULT_RECEIVE_BUFFER_SIZE in its Hello message; a frame claiming
	// to be larger is a protocol violation and must not be allocated or read (a malicious peer
	// could otherwise force a ~4GiB allocation from a single 8-byte header).
	if numberOfBytesToRead > DEFAULT_RECEIVE_BUFFER_SIZE {
		return nil, transports.NewTransportError(transports.TransportErrorFatal, errors.Errorf("received message length %d exceeds the advertised receive buffer size %d", numberOfBytesToRead, DEFAULT_RECEIVE_BUFFER_SIZE))
	}
	readBytes, err := ti.Read(ctx, numberOfBytesToRead)
	if err != nil {
		return nil, errors.Wrapf(err, "could not read %d bytes", numberOfBytesToRead)
	}
	frame := readBytes
	if security := m.security.Load(); security != nil {
		if frame, err = security.decode(readBytes); err != nil {
			// The channel cannot go on: the error ends the connection.
			return nil, transports.NewTransportError(transports.TransportErrorFatal, err)
		}
	}
	if frame == nil {
		m.log.Trace().Msg("chunk collected, waiting for the rest of the message")
		return nil, nil
	}
	ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
	rbbb := utils.NewReadBufferByteBased(frame, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
	opcuaAPU, err := readWriteModel.OpcuaAPUParseWithBuffer(ctxForModel, rbbb, true, true)
	if err != nil {
		return nil, errors.New("Could not parse pdu")
	}
	// The type only: the body carries channel and session nonces, authentication tokens, and
	// decrypted service payloads.
	m.log.Debug().Type("messageType", opcuaAPU.GetMessage()).Msg("got message")
	if messageError, ok := opcuaAPU.GetMessage().(readWriteModel.OpcuaMessageError); ok {
		// The server ends the connection with an Error message: what waits for an answer fails now,
		// with the server's reason, and does not wait for its timeout.
		var reason string
		if messageError.GetReason() != nil && messageError.GetReason().GetStringValue() != nil {
			reason = *messageError.GetReason().GetStringValue()
		}
		return nil, transports.NewTransportError(transports.TransportErrorFatal,
			errors.Errorf("the server closed the channel with %s: %s", messageError.GetError(), reason))
	}
	return opcuaAPU, nil
}
