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

package cbus

import (
	"bufio"
	"context"
	"hash/crc32"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

//go:generate go tool plc4xGenerator -type=MessageCodec
type MessageCodec struct {
	_default.DefaultCodec

	requestContext readWriteModel.RequestContext
	cbusOptions    readWriteModel.CBusOptions

	monitoredMMIs   chan readWriteModel.CALReply
	monitoredSALs   chan readWriteModel.MonitoredSAL
	lastPackageHash atomic.Uint32
	hashEncountered atomic.Uint64

	currentlyReportedServerErrors atomic.Uint64

	stateChange sync.Mutex
	// monitorChannelsOpen is true from Connect until monitoredMMIs and monitoredSALs are closed; guarded by
	// stateChange, so the channels are closed exactly once per Connect.
	monitorChannelsOpen bool `ignore:"true"`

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
		requestContext: readWriteModel.NewRequestContext(false),
		cbusOptions:    readWriteModel.NewCBusOptions(false, false, false, false, false, false, false, false, false),
		passLogToModel: passLoggerToModel,
		log:            customLogger,
	}
	codec.DefaultCodec = _default.NewDefaultCodec(codec, transportInstance, append(_options, _default.WithCustomMessageHandler(extractMMIAndSAL(codec.log)))...)
	return codec
}

func (m *MessageCodec) GetCodec() spi.MessageCodec {
	return m
}

func (m *MessageCodec) SetTransportErrorHandler(handler transports.TransportErrorHandler) {
	if m.DefaultCodec == nil {
		return
	}
	if value := reflect.ValueOf(m.DefaultCodec); value.Kind() == reflect.Pointer && value.IsNil() {
		return
	}
	m.DefaultCodec.SetTransportErrorHandler(handler)
}

func (m *MessageCodec) Connect(ctx context.Context) error {
	m.stateChange.Lock()
	defer m.stateChange.Unlock()
	if m.IsRunning() {
		return errors.New("already running")
	}
	// Channels of an earlier run that stopped on a fatal transport error, or whose Connect failed, are still
	// open: end their readers.
	m.closeMonitorChannels()
	m.log.Trace().Msg("building channels")
	m.monitoredMMIs = make(chan readWriteModel.CALReply, 100)
	m.monitoredSALs = make(chan readWriteModel.MonitoredSAL, 100)
	m.monitorChannelsOpen = true
	return m.DefaultCodec.Connect(ctx)
}

func (m *MessageCodec) Disconnect() error {
	if !m.IsRunning() {
		// The codec stopped already: a fatal transport error stopped it on its own, another Disconnect is under
		// way, or it never ran. Never block on stateChange here: a fatal transport error's handler runs on the
		// default codec's wait group and calls back here (connection.Invalidate -> Close) while another
		// Disconnect may hold stateChange and wait in DefaultCodec.Disconnect for that wait group. If the lock
		// is free, close the monitor channels here, as nobody else may: the connection's SAL and MMI handlers
		// range over them and Connection.Close waits for those handlers. If it is taken, a Disconnect holding
		// it closes them; a Connect holding it leaves its new channels to the next Disconnect.
		if m.stateChange.TryLock() {
			m.closeMonitorChannels()
			m.stateChange.Unlock()
		}
		return errors.New("already disconnected")
	}
	m.stateChange.Lock()
	defer m.stateChange.Unlock()
	if !m.IsRunning() {
		// A fatal transport error stopped the codec between the check above and the lock.
		m.closeMonitorChannels()
		return errors.New("already disconnected")
	}
	err := m.DefaultCodec.Disconnect()
	m.closeMonitorChannels()
	return err
}

// closeMonitorChannels closes monitoredMMIs and monitoredSALs if they are open. The caller holds stateChange
// and the codec has stopped (running is false). The receive worker sends to the channels from the custom
// message handler and has stopped sending by now: either it stopped itself on a fatal transport error, or
// DefaultCodec.Disconnect waited for it to end.
func (m *MessageCodec) closeMonitorChannels() {
	if !m.monitorChannelsOpen {
		return
	}
	m.log.Trace().Msg("closing channels")
	close(m.monitoredMMIs)
	close(m.monitoredSALs)
	m.monitorChannelsOpen = false
}

func (m *MessageCodec) Send(ctx context.Context, interactionInfo string, message spi.Message) error {
	m.log.Trace().Str("interactionInfo", interactionInfo).Interface("message", message).Msg("Sending message")
	// Cast the message to the correct type of struct
	cbusMessage, ok := message.(readWriteModel.CBusMessage)
	if !ok {
		return errors.Errorf("Invalid message type %T", message)
	}

	// Set the right request context
	m.requestContext = CreateRequestContext(cbusMessage)
	m.log.Debug().Interface("requestContext", m.requestContext).Msg("Created request context")

	// Serialize the request
	theBytes, err := cbusMessage.Serialize()
	if err != nil {
		return errors.Wrap(err, "error serializing request")
	}

	// Send it to the PLC
	err = m.GetTransportInstance().Write(ctx, theBytes)
	if err != nil {
		return errors.Wrap(err, "error sending request")
	}
	return nil
}

func (m *MessageCodec) Receive(ctx context.Context) (spi.Message, error) {
	m.log.Trace().Msg("Receive")
	ti := m.GetTransportInstance()
	if !ti.IsConnected() {
		return nil, errors.New("Transport instance not connected")
	}
	confirmation := false
	bufferFull := false
	// Fill the buffer
	{
		fillCtx, fillCtxCancel := utils.WithNamedTimeout(ctx, "buffer fill timeout", 100*time.Millisecond)
		if err := ti.FillBuffer(fillCtx, func(pos uint, currentByte byte, reader transports.ExtendedReader) (keepGoing bool) {
			switch currentByte {
			case
				readWriteModel.ResponseTermination_CR,
				readWriteModel.ResponseTermination_LF:
				return false
			case byte(readWriteModel.ConfirmationType_CONFIRMATION_SUCCESSFUL):
				confirmation = true
				// In case we have directly more data in the buffer after a confirmation
				_, err := reader.Peek(int(pos + 1))
				if err != nil {
					return false
				}
				return true
			case
				byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_TO_MANY_RE_TRANSMISSIONS),
				byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_CORRUPTION),
				byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_SYNC_LOSS),
				byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_TOO_LONG),
				byte(readWriteModel.ConfirmationType_CHECKSUM_FAILURE):
				confirmation = true
				return false
			default:
				return true
			}
		}); err != nil {
			if m.isConnectionLost(ti, err) {
				fillCtxCancel()
				m.log.Debug().Err(err).Msg("Connection lost while filling buffer")
				return nil, transports.NewTransportError(transports.TransportErrorFatal, errors.Wrap(err, "error filling buffer"))
			}
			bufferFull = transports.ErrorIs(err, bufio.ErrBufferFull)
			m.log.Debug().Err(err).Msg("Error filling buffer")
		} else {
			m.log.Trace().Msg("Buffer filled")
		}
		fillCtxCancel()
	}

	// Check how many readable bytes we have
	var readableBytes uint32
	{
		numBytesAvailableInBuffer, err := ti.GetNumBytesAvailableInBuffer()
		if err != nil {
			m.log.Warn().Err(err).Msg("Got error reading")
			return nil, nil
		}
		if numBytesAvailableInBuffer == 0 {
			m.log.Trace().Msg("Nothing to read")
			return nil, nil
		}
		readableBytes = numBytesAvailableInBuffer
	}
	m.log.Trace().Uint32("readableBytes", readableBytes).Msg("readableBytes bytes available in buffer")

	// Check for an isolated error
	if bytes, err := ti.PeekReadableBytes(ctx, 1); err == nil && (bytes[0] == byte(readWriteModel.ConfirmationType_CHECKSUM_FAILURE)) {
		_, _ = ti.Read(ctx, 1)
		// Report one Error at a time
		ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
		return readWriteModel.CBusMessageParse[readWriteModel.CBusMessage](ctxForModel, bytes, true, m.requestContext, m.cbusOptions)
	}

	peekedBytes, err := ti.PeekReadableBytes(ctx, readableBytes)
	pciResponse, requestToPci := false, false
	indexOfCR := -1
	indexOfLF := -1
	indexOfConfirmation := -1
lookingForTheEnd:
	for i, peekedByte := range peekedBytes {
		switch peekedByte {
		case
			byte(readWriteModel.ConfirmationType_CONFIRMATION_SUCCESSFUL),
			byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_TO_MANY_RE_TRANSMISSIONS),
			byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_CORRUPTION),
			byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_SYNC_LOSS),
			byte(readWriteModel.ConfirmationType_NOT_TRANSMITTED_TOO_LONG),
			byte(readWriteModel.ConfirmationType_CHECKSUM_FAILURE):
			if indexOfConfirmation < 0 {
				indexOfConfirmation = i
			}
		case '\r':
			if indexOfCR >= 0 {
				// We found the next <cr> so we know we have a package
				requestToPci = true
				break lookingForTheEnd
			}
			indexOfCR = i
		case '\n':
			indexOfLF = i
			// If we found a <nl> we know definitely that we hit the end of a message
			break lookingForTheEnd
		}
	}
	m.log.Trace().
		Int("indexOfCR", indexOfCR).
		Int("indexOfLF", indexOfLF).
		Int("indexOfConfirmation", indexOfConfirmation).
		Msg("working with indexes")
	if indexOfCR < 0 && indexOfLF >= 0 {
		// This means that the package is garbage as a lf is always prefixed with a cr
		m.log.Debug().Err(err).Msg("Error reading")
		garbage, err := ti.Read(ctx, readableBytes)
		m.log.Warn().Bytes("garbage", garbage).Msg("Garbage bytes")
		return nil, err
	}
	if indexOfCR+1 == indexOfLF {
		m.log.Trace().Msg("pci response for sure")
		// This means a <cr> is directly followed by a <lf> which means that we know for sure this is a response
		pciResponse = true
	} else if indexOfCR >= 0 && int(readableBytes) >= indexOfCR+2 && peekedBytes[+indexOfCR+1] != '\n' {
		m.log.Trace().Msg("pci request for sure")
		// We got a request to pci for sure because the cr is followed by something else than \n
		requestToPci = true
	}
	if bufferFull && !pciResponse && !requestToPci && !confirmation {
		// The transport's read buffer is full without any line end or confirmation: read it away
		// as garbage so subsequent frames can enter the buffer.
		m.lastPackageHash.Store(0)
		m.hashEncountered.Store(0)
		garbage, err := ti.Read(ctx, readableBytes)
		m.log.Warn().Int("len", len(garbage)).Msg("Dropping full buffer of garbage bytes without frame end")
		return nil, err
	}
	const numberOfCyclesToWait = 15
	const estimatedElapsedTime = numberOfCyclesToWait * 10 * time.Millisecond
	if !pciResponse && !requestToPci && indexOfLF < 0 {
		// To be sure we might receive that package later we hash the bytes and check if we might receive one
		hash := crc32.NewIEEE()
		_, _ = hash.Write(peekedBytes)
		newPackageHash := hash.Sum32()
		lastPackageHash := m.lastPackageHash.Load()
		if newPackageHash == lastPackageHash {
			m.hashEncountered.Add(1)
		}
		hasEncountered := m.hashEncountered.Load()
		m.log.Trace().
			Uint32("newPackageHash", newPackageHash).
			Uint32("lastPackageHash", lastPackageHash).
			Uint64("hashEncountered", hasEncountered).
			Msg("new hash newPackageHash, last hash lastPackageHash, seen hashEncountered times")
		m.lastPackageHash.Store(newPackageHash)
		if hasEncountered < numberOfCyclesToWait {
			m.log.Trace().Msg("Waiting for more data")
			return nil, nil
		} else {
			m.log.Trace().
				Dur("estimatedElapsedTime", estimatedElapsedTime).
				Int("numberOfCyclesToWait", numberOfCyclesToWait).
				Msg("stopping after estimatedElapsedTime ms (numberOfCyclesToWait cycles)")
			// after numberOfCyclesToWait*10 ms we give up finding a lf
			m.lastPackageHash.Store(0)
			m.hashEncountered.Store(0)
			if indexOfCR >= 0 {
				m.log.Trace().Msg("setting requestToPci")
				requestToPci = true
			} else if !confirmation {
				// No CR, LF or confirmation arrived over the wait cycles: read the buffered
				// bytes away as garbage so subsequent frames can enter the buffer.
				garbage, err := ti.Read(ctx, readableBytes)
				m.log.Warn().Int("len", len(garbage)).Msg("Dropping buffered garbage bytes without frame end")
				return nil, err
			}
		}
	}
	if !pciResponse && !requestToPci && !confirmation {
		// Apparently we have not found any message yet
		m.log.Trace().Msg("no message found yet")
		return nil, nil
	}

	// Build length
	packetLength := indexOfCR + 1
	if pciResponse {
		packetLength = indexOfLF + 1
	}
	if !pciResponse && !requestToPci {
		packetLength = indexOfConfirmation + 1
	}

	// Sanity check
	if pciResponse && requestToPci {
		return nil, errors.New("Invalid state... Can not be response and request at the same time")
	}

	// We need to ensure that there is no ! inside the current frame
	{
		peekedBytes, err := ti.PeekReadableBytes(ctx, readableBytes)
		if err != nil {
			return nil, err
		}
		frameBytes := peekedBytes
		if packetLength > 0 && packetLength <= len(peekedBytes) {
			frameBytes = peekedBytes[:packetLength]
		}
		// We check in the current frame for reported errors
		foundErrors := uint64(0)
		for _, peekedByte := range frameBytes {
			if peekedByte == '!' {
				foundErrors++
			}
			if peekedByte == '\r' {
				// We only look for errors within the current frame
				break
			}
		}
		// Now we report the errors one by one so for every request we get a proper rejection
		currentlyReportedServerErrors := m.currentlyReportedServerErrors.Load()
		if foundErrors > currentlyReportedServerErrors {
			m.log.Debug().
				Uint64("foundErrors", foundErrors).
				Uint64("currentlyReportedServerErrors", currentlyReportedServerErrors).
				Msg("We found foundErrors errors in the current message. We have currentlyReportedServerErrors reported already")
			m.currentlyReportedServerErrors.Add(1)
			ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
			return readWriteModel.CBusMessageParse[readWriteModel.CBusMessage](ctxForModel, []byte{'!'}, true, m.requestContext, m.cbusOptions)
		}
		if foundErrors > 0 {
			m.log.Debug().
				Uint64("foundErrors", foundErrors).
				Uint64("currentlyReportedServerErrors", currentlyReportedServerErrors).
				Msg("We should have reported all errors by now (foundErrors in total which we reported currentlyReportedServerErrors), so we resetting the count")
			m.currentlyReportedServerErrors.Store(0)
		}
		m.log.Trace().
			Uint64("currentlyReportedServerErrors", currentlyReportedServerErrors).
			Msg("currentlyReportedServerErrors should be 0")
	}

	var rawInput []byte
	{
		m.log.Trace().Int("packetLength", packetLength).Msg("Read packet length")
		read, err := ti.Read(ctx, uint32(packetLength))
		if err != nil {
			return nil, errors.Wrap(err, "Invalid state... If we have peeked that before we should be able to read that now")
		}
		rawInput = read
	}
	var sanitizedInput []byte
	// We remove every error marker we find
	{
		for _, b := range rawInput {
			if b != '!' {
				sanitizedInput = append(sanitizedInput, b)
			}
		}
	}
	m.log.Debug().Bytes("sanitizedInput", sanitizedInput).Msg("Parsing")
	ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
	cBusMessage, err := readWriteModel.CBusMessageParse[readWriteModel.CBusMessage](ctxForModel, sanitizedInput, pciResponse, m.requestContext, m.cbusOptions)
	if err != nil {
		m.log.Debug().Err(err).Msg("First Parse Failed")
		{ // Try SAL
			m.log.Trace().Msg("try SAL")
			requestContext := readWriteModel.NewRequestContext(false)
			cBusMessage, secondErr := readWriteModel.CBusMessageParse[readWriteModel.CBusMessage](ctxForModel, sanitizedInput, pciResponse, requestContext, m.cbusOptions)
			if secondErr == nil {
				m.log.Trace().Msg("Parsed message as SAL")
				return cBusMessage, nil
			} else {
				m.log.Debug().Err(secondErr).Msg("SAL parse failed too")
			}
		}
		{ // Try MMI
			m.log.Trace().Msg("try MMI")
			requestContext := readWriteModel.NewRequestContext(false)
			cbusOptions := readWriteModel.NewCBusOptions(false, false, false, false, false, false, false, false, false)
			cBusMessage, secondErr := readWriteModel.CBusMessageParse[readWriteModel.CBusMessage](ctxForModel, sanitizedInput, true, requestContext, cbusOptions)
			if secondErr == nil {
				m.log.Trace().Msg("Parsed message as MMI")
				return cBusMessage, nil
			} else {
				m.log.Debug().Err(secondErr).Msg("CAL parse failed too")
			}
		}

		m.log.Warn().Err(err).Msg("error parsing")
		return nil, nil
	}

	return cBusMessage, nil
}

// isConnectionLost reports whether err, which filling the buffer returned, means the connection is gone: the
// interface closed it (EOF) or it broke. Receive used to log and drop every fill error, so a connection the
// interface closed went on as a running codec and a connected connection: nothing invalidated it, and a
// connection cache kept handing it out instead of connecting again. A TCP transport stays "connected" after
// the peer closed the socket, it only answers every read with EOF.
//
// The fill runs under a short timeout and usually ends with it, so timeouts and context errors are no loss, nor
// is a full read buffer (a stream without a line end, which Receive reads away as garbage); what the transport
// classifies as fatal is, as the default codec would classify it if Receive returned it. The Modbus codec does
// not count EOF as fatal; here it is: once the interface closed the socket, every further read ends with EOF too.
func (m *MessageCodec) isConnectionLost(ti transports.TransportInstance, err error) bool {
	if transports.ErrorIs(err, context.DeadlineExceeded) || transports.ErrorIs(err, context.Canceled) ||
		transports.ErrorIs(err, bufio.ErrBufferFull) {
		return false
	}
	return ti.ClassifyError(err) == transports.TransportErrorFatal
}

func extractMMIAndSAL(log zerolog.Logger) _default.CustomMessageHandler {
	return func(ctx context.Context, codec _default.DefaultCodecRequirements, message spi.Message) bool {
		switch message := message.(type) {
		case readWriteModel.CBusMessageToClient:
			switch reply := message.GetReply().(type) {
			case readWriteModel.ReplyOrConfirmationReply:
				switch reply := reply.GetReply().(type) {
				case readWriteModel.ReplyEncodedReply:
					switch encodedReply := reply.GetEncodedReply().(type) {
					case readWriteModel.MonitoredSALReply:
						log.Trace().Msg("Feed to monitored SALs")
						select {
						case codec.(*MessageCodec).monitoredSALs <- encodedReply.GetMonitoredSAL():
							return true
						case <-ctx.Done():
							return false
						}
					case readWriteModel.EncodedReplyCALReply:
						calData := encodedReply.GetCalReply().GetCalData()
						switch calData.(type) {
						case readWriteModel.CALDataStatus, readWriteModel.CALDataStatusExtended:
							log.Trace().Msg("Feed to monitored MMIs")
							select {
							case codec.(*MessageCodec).monitoredMMIs <- encodedReply.GetCalReply():
								return true
							case <-ctx.Done():
								return false
							}
						default:
							log.Trace().
								Type("actualType", calData).
								Msg("Not a CALDataStatus or CALDataStatusExtended")
						}
					default:
						log.Trace().
							Type("actualType", encodedReply).
							Msg("Not a MonitoredSALReply or EncodedReplyCALReply")
					}
				default:
					log.Trace().
						Type("actualType", reply).
						Msg("Not a ReplyEncodedReply")
				}
			default:
				log.Trace().
					Type("actualType", reply).
					Msg("Not a ReplyOrConfirmationReply")
			}
		default:
			log.Trace().
				Type("actualType", message).
				Msg("Not a CBusMessageToClient")
		}
		// We never handle mmi or sal here as we might want to read them in a read-request too
		return false
	}
}
