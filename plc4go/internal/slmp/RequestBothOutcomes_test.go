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

package slmp

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/slmp/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/pool"
	"github.com/apache/plc4x/plc4go/spi/transactions"
)

// expiredWhileWritingCodec does what DefaultCodec does when the device stops reading (TCP zero window): the write
// blocks until the request's deadline (the caller's deadline, which also ends the caller's wait), the expire
// worker times the expectation out and runs its error handler, and the write fails and SendRequest returns the
// error too.
type expiredWhileWritingCodec struct {
	*stubCodec
}

func (c expiredWhileWritingCodec) SendRequest(ctx context.Context, _ string, _ spi.Message, _ spi.AcceptsMessage, _ spi.HandleMessage, handleError spi.HandleError) error {
	<-ctx.Done()
	// The write deadline and the expiry fire just after the caller saw its context end.
	time.Sleep(50 * time.Millisecond)
	_ = handleError(errors.New("timeout"))
	return errors.New("i/o timeout")
}

// The operation sends both outcomes into errChan, which holds one. The caller stopped waiting when its context
// ended, the first send fills the channel, the second send blocks the executor's worker for good (Requests.go, the errChan send after SendRequest failed).
// The shared executor has NumCPU workers for every connection of the process; here one worker is enough to see
// the next request never run. umas/Requests.go and abeth/Requests.go have the same two unguarded sends.
func TestSendTransactedRequestAndWait_aRequestWithTwoOutcomesFreesTheWorker(t *testing.T) {
	t.Skip("fails until the fix lands: the second outcome of a request blocks on its full errChan and holds the executor's worker")
	executor := pool.NewFixedSizeExecutor(1, 10)
	executor.Start()
	t.Cleanup(func() { go executor.Stop() })
	tm := transactions.NewRequestTransactionManager(1, transactions.WithCustomExecutor(executor))
	t.Cleanup(func() { _ = tm.Close() })
	request := readWriteModel.NewSlmpRequestFrame3E(0x0000, commandBatchRead, subCommandWordUnits,
		readWriteModel.NewSlmpReadRequest(350, readWriteModel.SlmpDeviceCode_D, 2))

	firstCtx, firstCancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer firstCancel()
	_, err := sendTransactedRequestAndWait(firstCtx, zerolog.Nop(), expiredWhileWritingCodec{newStubCodec()}, tm, "read", request)
	require.Error(t, err)
	time.Sleep(200 * time.Millisecond)

	codec := newStubCodec()
	go func() {
		select {
		case next := <-codec.requests:
			_ = next.handleMessage(readWriteModel.NewSlmpResponseFrame3E(0, []byte{0x34, 0x12, 0x78, 0x56}))
		case <-time.After(5 * time.Second):
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err = sendTransactedRequestAndWait(ctx, zerolog.Nop(), codec, tm, "read", request)
	require.NoError(t, err, "the next request did not run: the executor's only worker is still blocked in the first one")
}
