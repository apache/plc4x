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

package eip

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// wrapMultipleServices returns the single request unwrapped, or all of them
// wrapped in a MultipleServiceRequest with plc4j's offset layout when there is
// more than one.
func wrapMultipleServices(requests []readWriteModel.CipService) readWriteModel.CipService {
	if len(requests) == 1 {
		return requests[0]
	}
	offsets := make([]uint16, 0, len(requests))
	offset := uint16(2 + 2*len(requests))
	for _, request := range requests {
		offsets = append(offsets, offset)
		offset += uint16(request.GetLengthInBytes(context.Background()))
	}
	return readWriteModel.NewMultipleServiceRequest(readWriteModel.NewServices(offsets, requests))
}

// sendRequestAndWait sends one request through the codec and blocks until the
// accepted response, an error, or ctx cancellation. Every outcome resolves -
// no code path may leave the caller waiting forever. It sends the requests of
// the connect handshake, each of which waits at most requestTimeout
// (request-timeout-ms), as in plc4j, also within a longer deadline of ctx.
func sendRequestAndWait(
	ctx context.Context,
	log zerolog.Logger,
	codec spi.MessageCodec,
	requestTimeout time.Duration,
	name string,
	request spi.Message,
	accepts func(spi.Message) bool,
) (spi.Message, error) {
	if requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, requestTimeout)
		defer cancel()
	}
	messageChan := make(chan spi.Message, 1)
	errChan := make(chan error, 1)
	if err := codec.SendRequest(ctx, name, request, accepts, func(message spi.Message) error {
		messageChan <- message
		return nil
	}, func(err error) error {
		errChan <- err
		return nil
	}); err != nil {
		return nil, errors.Wrapf(err, "error sending %s request", name)
	}
	select {
	case <-ctx.Done():
		return nil, errors.Wrapf(ctx.Err(), "%s aborted", name)
	case err := <-errChan:
		return nil, errors.Wrapf(err, "error waiting for %s response", name)
	case message := <-messageChan:
		return message, nil
	}
}

// sendTransactedRequestAndWait is sendRequestAndWait routed through the
// request transaction manager, for the read/write paths. requestTimeout
// (request-timeout-ms) bounds the request from the moment the transaction
// manager dispatches it, as plc4j starts its timeout when it sends: the
// driver's transaction manager is shared by its connections, so time spent
// queued behind another connection's request does not count. See
// withRequestTimeout.
func sendTransactedRequestAndWait(
	ctx context.Context,
	log zerolog.Logger,
	codec spi.MessageCodec,
	tm transactions.RequestTransactionManager,
	requestTimeout time.Duration,
	name string,
	request spi.Message,
	accepts func(spi.Message) bool,
) (spi.Message, error) {
	// Each channel takes the first outcome only and never blocks: the codec may report an expired
	// request and then fail to send it, and the caller may have left already.
	messageChan := make(chan spi.Message, 1)
	errChan := make(chan error, 1)
	fail := func(err error) {
		select {
		case errChan <- err:
		default:
		}
	}
	transaction := tm.StartTransaction(name)
	transaction.Submit(name+"Operation", func(transactionContext context.Context, transaction transactions.RequestTransaction) {
		requestCtx, cancel := withRequestTimeout(ctx, requestTimeout)
		stopAfter := context.AfterFunc(transactionContext, cancel)
		finish := func() {
			stopAfter()
			cancel()
		}
		if err := codec.SendRequest(requestCtx, name, request, accepts, func(message spi.Message) error {
			select {
			case messageChan <- message:
			default:
			}
			finish()
			return transaction.EndRequest()
		}, func(err error) error {
			fail(err)
			finish()
			return transaction.EndRequest()
		}); err != nil {
			finish()
			fail(errors.Wrapf(err, "error sending %s request", name))
			if failErr := transaction.FailRequest(err); failErr != nil {
				log.Debug().Err(failErr).Msg("error failing request")
			}
		}
	})
	// A transaction failed without running (for example when the transaction manager closes while
	// it is queued) never invokes the runnable above; AwaitCompletion surfaces its error.
	go func() {
		if err := transaction.AwaitCompletion(ctx); err != nil {
			fail(err)
		}
	}()
	select {
	case <-ctx.Done():
		_ = transaction.FailRequest(ctx.Err())
		return nil, errors.Wrapf(ctx.Err(), "%s aborted", name)
	case err := <-errChan:
		return nil, errors.Wrapf(err, "error waiting for %s response", name)
	case message := <-messageChan:
		return message, nil
	}
}

// withRequestTimeout bounds a single request by request-timeout-ms, as plc4j bounds each request it
// sends. The codec turns the deadline of the context it is handed into the lifetime of its expectation
// (spi/default.defaultCodec.expect); without one it waited for its receive timeout of 60 s. A caller
// who brought a deadline of their own keeps it, as in the modbus driver. The returned cancel function
// has to be called once the request has resolved.
func withRequestTimeout(ctx context.Context, requestTimeout time.Duration) (context.Context, context.CancelFunc) {
	if requestTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, requestTimeout)
}
