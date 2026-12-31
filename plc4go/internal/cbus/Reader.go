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
	"context"
	"maps"
	"runtime/debug"
	"sync"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type Reader struct {
	alphaGenerator *AlphaGenerator
	messageCodec   *MessageCodec
	tm             transactions.RequestTransactionManager

	log zerolog.Logger
}

func NewReader(tpduGenerator *AlphaGenerator, messageCodec *MessageCodec, tm transactions.RequestTransactionManager, _options ...options.WithOption) *Reader {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	return &Reader{
		alphaGenerator: tpduGenerator,
		messageCodec:   messageCodec,
		tm:             tm,

		log: customLogger,
	}
}

func (m *Reader) Read(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
	m.log.Trace().Msg("Reading")
	result := make(chan apiModel.PlcReadRequestResult, 1)
	go m.readSync(ctx, readRequest, result)
	return result
}

func (m *Reader) readSync(ctx context.Context, readRequest apiModel.PlcReadRequest, result chan apiModel.PlcReadRequestResult) {
	defer func() {
		if err := recover(); err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
		}
	}()
	numTags := len(readRequest.GetTagNames())
	if numTags > 20 { // letters g-z
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.New("Only 20 tags can be handled at once")))
		return
	}
	messages := make(map[string]readWriteModel.CBusMessage)
	for _, tagName := range readRequest.GetTagNames() {
		tag := readRequest.GetTag(tagName)
		message, supportsRead, _, _, err := TagToCBusMessage(tag, nil, m.alphaGenerator, m.messageCodec)
		switch {
		case err != nil:
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
				readRequest,
				nil,
				errors.Wrapf(err, "Error encoding cbus message for tag %s", tagName),
			))
			return
		case !supportsRead: // Note this should not be reachable
			panic("this should not be possible as we always should then get the error above")
		}
		messages[tagName] = message
	}
	responseMu := sync.Mutex{}
	responseCodes := map[string]apiModel.PlcResponseCode{}
	addResponseCode := func(name string, responseCode apiModel.PlcResponseCode) {
		responseMu.Lock()
		defer responseMu.Unlock()
		responseCodes[name] = responseCode
	}
	valueMu := sync.Mutex{}
	plcValues := map[string]apiValues.PlcValue{}
	addPlcValue := func(name string, plcValue apiValues.PlcValue) {
		valueMu.Lock()
		defer valueMu.Unlock()
		plcValues[name] = plcValue
	}
	for tagName, messageToSend := range messages {
		if err := ctx.Err(); err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
				readRequest,
				nil,
				err,
			))
			return
		}
		if sent := m.createMessageTransactionAndWait(ctx, messageToSend, addResponseCode, tagName, addPlcValue); !sent {
			// No request went out, so no reply can come: the connection closed before the read's turn came,
			// or the read's context ended while it waited for it.
			responseMu.Lock()
			if _, ok := responseCodes[tagName]; !ok {
				responseCodes[tagName] = apiModel.PlcResponseCode_INTERNAL_ERROR
			}
			responseMu.Unlock()
		}
	}
	// A request's handler may still record its outcome after the read gave up on it (the connection's request
	// slot was shut while it was on its way): the response gets a copy, which nothing writes to any more.
	responseMu.Lock()
	responseCodesCopy := maps.Clone(responseCodes)
	responseMu.Unlock()
	valueMu.Lock()
	plcValuesCopy := maps.Clone(plcValues)
	valueMu.Unlock()
	readResponse := spiModel.NewDefaultPlcReadResponse(readRequest, responseCodesCopy, plcValuesCopy)
	utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
		readRequest,
		readResponse,
		nil,
	))
}

// createMessageTransactionAndWait sends messageToSend once the connection's request slot is free and waits for the
// transaction to end. It reports whether the request was handed to the codec: a read that gave up before its turn
// came (its context ended, or the connection closed and failed the queued transactions) never sends it, also when
// the transaction manager starts the operation later.
func (m *Reader) createMessageTransactionAndWait(ctx context.Context, messageToSend readWriteModel.CBusMessage, addResponseCode func(name string, responseCode apiModel.PlcResponseCode), tagName string, addPlcValue func(name string, plcValue apiValues.PlcValue)) (sent bool) {
	var (
		turnMutex sync.Mutex
		started   bool // the operation runs, or ran
		abandoned bool // the read gave up before the operation started
		done      = make(chan struct{})
	)
	// Start a new request-transaction (Is ended in the response-handler)
	transaction := m.tm.StartTransaction("read")
	transaction.Submit("readOperation", func(transactionContext context.Context, transaction transactions.RequestTransaction) {
		turnMutex.Lock()
		if abandoned {
			turnMutex.Unlock()
			// Nobody waits for this read any more: give the slot back without sending.
			if err := transaction.FailRequest(errors.New("the read gave up before its turn came")); err != nil {
				m.log.Debug().Err(err).Msg("Error failing an abandoned read")
			}
			return
		}
		started = true
		turnMutex.Unlock()
		defer close(done)
		ctx, cancel := context.WithCancel(ctx)
		stopAfter := context.AfterFunc(transactionContext, cancel)
		finish := func() {
			stopAfter()
			cancel()
		}
		m.log.Trace().Interface("transaction", transaction).Msg("Transaction getting handled")
		m.sendMessageOverTheWireWithCleanup(ctx, finish, transaction, messageToSend, addResponseCode, tagName, addPlcValue)
	})
	if err := transaction.AwaitCompletion(ctx); err != nil {
		m.log.Warn().Err(err).Msg("Error while awaiting completion")
	}
	turnMutex.Lock()
	sent = started
	if !started {
		abandoned = true
	}
	turnMutex.Unlock()
	if sent {
		// The operation returns once the request is sent (or failed to send), having recorded a failure.
		<-done
	}
	m.log.Trace().Msg("Finished waiting for transaction to end")
	return sent
}

func (m *Reader) sendMessageOverTheWire(ctx context.Context, transaction transactions.RequestTransaction, messageToSend readWriteModel.CBusMessage, addResponseCode func(name string, responseCode apiModel.PlcResponseCode), tagName string, addPlcValue func(name string, plcValue apiValues.PlcValue)) {
	m.sendMessageOverTheWireWithCleanup(ctx, func() {}, transaction, messageToSend, addResponseCode, tagName, addPlcValue)
}

func (m *Reader) sendMessageOverTheWireWithCleanup(ctx context.Context, finish func(), transaction transactions.RequestTransaction, messageToSend readWriteModel.CBusMessage, addResponseCode func(name string, responseCode apiModel.PlcResponseCode), tagName string, addPlcValue func(name string, plcValue apiValues.PlcValue)) {
	if !m.messageCodec.IsRunning() {
		finish()
		// The connection closed while the read waited for its turn: an expectation registered now would never
		// be answered nor expire, as the codec's workers are gone.
		addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
		if err := transaction.FailRequest(errors.New("the connection is closed")); err != nil {
			m.log.Debug().Err(err).Msg("Error failing a read on a closed connection")
		}
		return
	}
	// Send the over the wire
	m.log.Trace().Msg("send over the wire")
	if err := m.messageCodec.SendRequest(ctx, "send_generic_read_message", messageToSend, func(cbusMessage spi.Message) bool {
		m.log.Trace().Type("cbusMessageType", cbusMessage).Msg("Checking")
		messageToClient, ok := cbusMessage.(readWriteModel.CBusMessageToClient)
		if !ok {
			m.log.Trace().Msg("Not a message to client")
			return false
		}
		// Check if this errored
		if _, ok = messageToClient.GetReply().(readWriteModel.ServerErrorReply); ok {
			// This means we must handle this below
			m.log.Trace().Msg("It is a error, we will handle it")
			return true
		}

		confirmation, ok := messageToClient.GetReply().(readWriteModel.ReplyOrConfirmationConfirmation)
		if !ok {
			m.log.Trace().Msg("it is not a confirmation")
			return false
		}
		receivedAlpha := confirmation.GetConfirmation().GetAlpha()
		// TODO: assert that this is a CBusMessageToServer indeed (by changing param for example)
		alphaRetriever, ok := messageToSend.(readWriteModel.CBusMessageToServer).GetRequest().(interface{ GetAlpha() readWriteModel.Alpha })
		if !ok {
			m.log.Trace().Msg("no alpha there")
			return false
		}
		expectedAlpha := alphaRetriever.GetAlpha()
		m.log.Trace().
			Stringer("expectedAlpha", expectedAlpha).
			Stringer("receivedAlpha", receivedAlpha).
			Msgf("Comparing expected alpha to received alpha")
		return receivedAlpha.GetCharacter() == expectedAlpha.GetCharacter()
	}, func(receivedMessage spi.Message) error {
		finish()
		// Convert the response into an
		m.log.Trace().Type("receivedMessage", receivedMessage).Msg("convert message")
		messageToClient := receivedMessage.(readWriteModel.CBusMessageToClient)
		if _, ok := messageToClient.GetReply().(readWriteModel.ServerErrorReply); ok {
			m.log.Trace().Msg("We got a server failure")
			addResponseCode(tagName, apiModel.PlcResponseCode_INVALID_DATA)
			return transaction.EndRequest()
		}
		replyOrConfirmationConfirmation, ok := messageToClient.GetReply().(readWriteModel.ReplyOrConfirmationConfirmation)
		if !ok {
			m.log.Warn().Type("reply", messageToClient.GetReply()).Msg("Unexpected reply type")
			addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
			return transaction.EndRequest()
		}
		if !replyOrConfirmationConfirmation.GetConfirmation().GetIsSuccess() {
			var responseCode apiModel.PlcResponseCode
			switch replyOrConfirmationConfirmation.GetConfirmation().GetConfirmationType() {
			case readWriteModel.ConfirmationType_NOT_TRANSMITTED_TO_MANY_RE_TRANSMISSIONS:
				responseCode = apiModel.PlcResponseCode_REMOTE_ERROR
			case readWriteModel.ConfirmationType_NOT_TRANSMITTED_CORRUPTION:
				responseCode = apiModel.PlcResponseCode_INVALID_DATA
			case readWriteModel.ConfirmationType_NOT_TRANSMITTED_SYNC_LOSS:
				responseCode = apiModel.PlcResponseCode_REMOTE_BUSY
			case readWriteModel.ConfirmationType_NOT_TRANSMITTED_TOO_LONG:
				responseCode = apiModel.PlcResponseCode_INVALID_DATA
			default:
				return transaction.FailRequest(errors.Errorf("Every code should be mapped here: %v", replyOrConfirmationConfirmation.GetConfirmation().GetConfirmationType()))
			}
			m.log.Trace().
				Str("tagName", tagName).
				Stringer("responseCode", responseCode).
				Msg("Was no success")
			addResponseCode(tagName, responseCode)
			return transaction.EndRequest()
		}

		alpha := replyOrConfirmationConfirmation.GetConfirmation().GetAlpha()
		// TODO: it could be double confirmed but this is not implemented yet
		embeddedReply, ok := replyOrConfirmationConfirmation.GetEmbeddedReply().(readWriteModel.ReplyOrConfirmationReply)
		if !ok {
			m.log.Trace().
				Stringer("alpha", alpha).
				Msg("Is a confirm only, no data")
			addResponseCode(tagName, apiModel.PlcResponseCode_NOT_FOUND)
			return transaction.EndRequest()
		}

		m.log.Trace().Msg("Handling confirmed data")
		// TODO: check if we can use a plcValueSerializer
		replyEncodedReply, ok := embeddedReply.GetReply().(readWriteModel.ReplyEncodedReply)
		if !ok {
			m.log.Warn().Type("reply", embeddedReply.GetReply()).Msg("Unexpected embedded reply type")
			addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
			return transaction.EndRequest()
		}
		encodedReply := replyEncodedReply.GetEncodedReply()
		if err := MapEncodedReply(m.log, transaction, encodedReply, tagName, addResponseCode, addPlcValue); err != nil {
			log.Error().Err(err).Msg("error encoding reply")
			addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
			return transaction.EndRequest()
		}
		return transaction.EndRequest()
	}, func(err error) error {
		finish()
		m.log.Trace().Err(err).Msg("got and error")
		addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
		return transaction.FailRequest(err)
	}); err != nil {
		finish()
		m.log.Debug().Err(err).
			Str("tagName", tagName).
			Msg("Error sending message for tag %s")
		addResponseCode(tagName, apiModel.PlcResponseCode_INTERNAL_ERROR)
		if err := transaction.FailRequest(err); err != nil {
			m.log.Debug().Err(err).Msg("Error failing request")
		}
	}
}
