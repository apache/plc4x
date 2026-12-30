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
	"runtime/debug"
	"sync"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type Writer struct {
	alphaGenerator *AlphaGenerator
	messageCodec   *MessageCodec
	tm             transactions.RequestTransactionManager

	wg sync.WaitGroup // use to track spawned go routines

	log zerolog.Logger
}

func NewWriter(tpduGenerator *AlphaGenerator, messageCodec *MessageCodec, tm transactions.RequestTransactionManager, _options ...options.WithOption) *Writer {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	return &Writer{
		alphaGenerator: tpduGenerator,
		messageCodec:   messageCodec,
		tm:             tm,

		log: customLogger,
	}
}

func (m *Writer) Write(ctx context.Context, writeRequest apiModel.PlcWriteRequest) <-chan apiModel.PlcWriteRequestResult {
	m.log.Trace().Msg("Writing")
	result := make(chan apiModel.PlcWriteRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		numTags := len(writeRequest.GetTagNames())
		if numTags > 20 { // letters g-z
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(
				writeRequest,
				nil,
				errors.New("Only 20 tags can be handled at once"),
			))
			return
		}

		messages := make(map[string]readWriteModel.CBusMessage)
		for _, tagName := range writeRequest.GetTagNames() {
			tag := writeRequest.GetTag(tagName)
			plcValue := writeRequest.GetValue(tagName)
			message, _, supportsWrite, _, err := TagToCBusMessage(tag, plcValue, m.alphaGenerator, m.messageCodec)
			if !supportsWrite {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(
					writeRequest,
					nil,
					errors.Wrapf(err, "Error encoding cbus message for tag %s. Tag is not meant to be written.", tagName),
				))
				return
			}
			if err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(
					writeRequest,
					nil,
					errors.Wrapf(err, "Error encoding cbus message for tag %s", tagName),
				))
				return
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
		type pendingWrite struct {
			tagName     string
			transaction transactions.RequestTransaction
		}
		var pending []pendingWrite
		for tagName, messageToSend := range messages {
			if err := ctx.Err(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, err))
				return
			}
			tagNameCopy := tagName
			messageCopy := messageToSend
			// Start a new request-transaction (Is ended in the response-handler)
			transaction := m.tm.StartTransaction("write")
			transaction.Submit("writeOperation", func(transactionContext context.Context, transaction transactions.RequestTransaction) {
				reqCtx, cancel := context.WithCancel(ctx)
				stopAfter := context.AfterFunc(transactionContext, cancel)
				finish := func() {
					stopAfter()
					cancel()
				}
				// Send the  over the wire
				m.log.Trace().Msg("Send ")
				if err := m.messageCodec.SendRequest(reqCtx, "write", messageCopy, func(receivedMessage spi.Message) bool {
					cbusMessage, ok := receivedMessage.(readWriteModel.CBusMessage)
					if !ok {
						return false
					}
					messageToClient, ok := cbusMessage.(readWriteModel.CBusMessageToClient)
					if !ok {
						return false
					}
					// Check if this errored
					if _, ok = messageToClient.GetReply().(readWriteModel.ServerErrorReply); ok {
						// This means we must handle this below
						return true
					}

					confirmation, ok := messageToClient.GetReply().(readWriteModel.ReplyOrConfirmationConfirmation)
					if !ok {
						return false
					}
					alphaRetriever, ok := messageCopy.(readWriteModel.CBusMessageToServer).GetRequest().(interface{ GetAlpha() readWriteModel.Alpha })
					if !ok {
						return false
					}
					return confirmation.GetConfirmation().GetAlpha().GetCharacter() == alphaRetriever.GetAlpha().GetCharacter()
				}, func(receivedMessage spi.Message) error {
					finish()
					messageToClient := receivedMessage.(readWriteModel.CBusMessageToClient)
					if _, ok := messageToClient.GetReply().(readWriteModel.ServerErrorReply); ok {
						m.log.Trace().Msg("We got a server failure")
						addResponseCode(tagNameCopy, apiModel.PlcResponseCode_INVALID_DATA)
						return transaction.EndRequest()
					}
					confirmation, ok := messageToClient.GetReply().(readWriteModel.ReplyOrConfirmationConfirmation)
					if !ok {
						m.log.Warn().Type("reply", messageToClient.GetReply()).Msg("Unexpected write reply type")
						addResponseCode(tagNameCopy, apiModel.PlcResponseCode_INTERNAL_ERROR)
						return transaction.EndRequest()
					}
					if !confirmation.GetConfirmation().GetIsSuccess() {
						var responseCode apiModel.PlcResponseCode
						switch confirmation.GetConfirmation().GetConfirmationType() {
						case readWriteModel.ConfirmationType_NOT_TRANSMITTED_TO_MANY_RE_TRANSMISSIONS:
							responseCode = apiModel.PlcResponseCode_REMOTE_ERROR
						case readWriteModel.ConfirmationType_NOT_TRANSMITTED_CORRUPTION:
							responseCode = apiModel.PlcResponseCode_INVALID_DATA
						case readWriteModel.ConfirmationType_NOT_TRANSMITTED_SYNC_LOSS:
							responseCode = apiModel.PlcResponseCode_REMOTE_BUSY
						case readWriteModel.ConfirmationType_NOT_TRANSMITTED_TOO_LONG:
							responseCode = apiModel.PlcResponseCode_INVALID_DATA
						default:
							addResponseCode(tagNameCopy, apiModel.PlcResponseCode_INTERNAL_ERROR)
							return transaction.FailRequest(errors.Errorf("Every code should be mapped here: %v", confirmation.GetConfirmation().GetConfirmationType()))
						}
						m.log.Trace().
							Str("tagName", tagNameCopy).
							Stringer("responseCode", responseCode).
							Msg("Was no success")
						addResponseCode(tagNameCopy, responseCode)
						return transaction.EndRequest()
					}
					// Convert the response into an
					addResponseCode(tagNameCopy, apiModel.PlcResponseCode_OK)
					return transaction.EndRequest()
				}, func(err error) error {
					finish()
					m.log.Debug().Str("tagName", tagNameCopy).Msg("Error waiting for tag")
					addResponseCode(tagNameCopy, apiModel.PlcResponseCode_REQUEST_TIMEOUT)
					// TODO: ok or not ok?
					return transaction.EndRequest()
				}); err != nil {
					finish()
					m.log.Debug().Str("tagName", tagNameCopy).Err(err).Msg("Error sending message for tag")
					addResponseCode(tagNameCopy, apiModel.PlcResponseCode_INTERNAL_ERROR)
					if err := transaction.FailRequest(err); err != nil {
						m.log.Debug().Err(err).Msg("Error failing request")
					}
				}
			})
			pending = append(pending, pendingWrite{tagName: tagNameCopy, transaction: transaction})
		}
		for _, p := range pending {
			if err := p.transaction.AwaitCompletion(ctx); err != nil {
				m.log.Debug().Err(err).Str("tagName", p.tagName).Msg("Error while awaiting write completion")
				responseMu.Lock()
				if _, exists := responseCodes[p.tagName]; !exists {
					responseCodes[p.tagName] = apiModel.PlcResponseCode_INTERNAL_ERROR
				}
				responseMu.Unlock()
			}
		}
		readResponse := spiModel.NewDefaultPlcWriteResponse(writeRequest, responseCodes)
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, readResponse, nil))
	})
	return result
}
