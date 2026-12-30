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

package transactions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/options"
)

// AwaitCompletion waits for the transaction to leave the running ones in a poll loop that never looks at its
// context: a caller that gave up (cbus Reader.createMessageTransactionAndWait passes the read's context) stays
// blocked until something else ends the transaction, and then gets nil instead of the context's error.
func TestRequestTransaction_AwaitCompletionReturnsWhenTheContextEnds(t *testing.T) {
	t.Skip("fails until the fix lands: AwaitCompletion ignores its context while it waits for the transaction to end")
	manager := NewRequestTransactionManager(1, options.WithCustomLogger(produceTestingLogger(t)))
	t.Cleanup(func() { _ = manager.Close() })

	transaction := manager.StartTransaction("never answered")
	transaction.Submit("send", func(context.Context, RequestTransaction) {
		// The request went out; the answer that would end the transaction never comes.
	})
	t.Cleanup(func() { _ = transaction.EndRequest() })

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- transaction.AwaitCompletion(ctx) }()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		t.Fatal("AwaitCompletion did not return after its context ended")
	}
}
