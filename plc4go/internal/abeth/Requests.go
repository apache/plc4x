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

package abeth

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// sendRequestAndWait sends one request through the codec and blocks until the accepted response, an
// error, or ctx cancellation. Every outcome resolves - no code path may leave the caller waiting
// forever.
func sendRequestAndWait(
	ctx context.Context,
	codec spi.MessageCodec,
	name string,
	request spi.Message,
	accepts func(spi.Message) bool,
) (spi.Message, error) {
	type outcome struct {
		message spi.Message
		err     error
	}
	result := make(chan outcome, 1)
	deliver := func(o outcome) {
		select {
		case result <- o:
		default:
		}
	}
	if err := codec.SendRequest(ctx, name, request, accepts, func(message spi.Message) error {
		deliver(outcome{message: message})
		return nil
	}, func(err error) error {
		deliver(outcome{err: err})
		return nil
	}); err != nil {
		return nil, errors.Wrapf(err, "error sending %s request", name)
	}
	select {
	case <-ctx.Done():
		return nil, errors.Wrapf(ctx.Err(), "%s aborted", name)
	case r := <-result:
		if r.err != nil {
			return nil, errors.Wrapf(r.err, "error waiting for %s response", name)
		}
		return r.message, nil
	}
}

// sendTransactedRequestAndWait is sendRequestAndWait routed through the request transaction manager,
// which is what keeps ab-eth's one-request-at-a-time promise: the manager is created with a
// concurrency of one, so a read waits for the read before it to finish.
func sendTransactedRequestAndWait(
	ctx context.Context,
	log zerolog.Logger,
	codec spi.MessageCodec,
	tm transactions.RequestTransactionManager,
	name string,
	request spi.Message,
	accepts func(spi.Message) bool,
) (spi.Message, error) {
	type outcome struct {
		message spi.Message
		err     error
	}
	result := make(chan outcome, 1)
	transaction := tm.StartTransaction(name)
	transaction.Submit(name+"Operation", func(transactionContext context.Context, transaction transactions.RequestTransaction) {
		reqCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(transactionContext, cancel)
		deliver := func(o outcome) {
			stop()
			cancel()
			select {
			case result <- o:
			default:
			}
		}
		if err := codec.SendRequest(reqCtx, name, request, accepts, func(message spi.Message) error {
			deliver(outcome{message: message})
			return transaction.EndRequest()
		}, func(err error) error {
			deliver(outcome{err: err})
			return transaction.EndRequest()
		}); err != nil {
			deliver(outcome{err: errors.Wrapf(err, "error sending %s request", name)})
			if failErr := transaction.FailRequest(err); failErr != nil {
				log.Debug().Err(failErr).Msg("error failing request")
			}
		}
	})
	select {
	case <-ctx.Done():
		return nil, errors.Wrapf(ctx.Err(), "%s aborted", name)
	case r := <-result:
		if r.err != nil {
			return nil, errors.Wrapf(r.err, "error waiting for %s response", name)
		}
		return r.message, nil
	}
}
