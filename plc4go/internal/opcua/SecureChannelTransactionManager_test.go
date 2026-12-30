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
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A transaction submitted before the one ahead of it waits in the queue and is sent right after
// that one, in order. Sending the queued ones used to take the lock of the manager a second time
// while it held it, so the submit of the transaction ahead never returned.
func TestSecureChannelTransactionManager_sendsQueuedTransactionsInOrder(t *testing.T) {
	m := NewSecureChannelTransactionManager(zerolog.Nop())
	first := m.getTransactionIdentifier()
	second := m.getTransactionIdentifier()
	third := m.getTransactionIdentifier()

	var sent []int32
	record := func(transactionId int32) { sent = append(sent, transactionId) }
	require.NoError(t, m.submit(record, third))
	require.NoError(t, m.submit(record, second))
	assert.Empty(t, sent, "nothing goes out before the first transaction")

	done := make(chan error, 1)
	go func() { done <- m.submit(record, first) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the submit of the first transaction does not return")
	}
	assert.Equal(t, []int32{first, second, third}, sent)

	// The next one goes out at once.
	fourth := m.getTransactionIdentifier()
	require.NoError(t, m.submit(record, fourth))
	assert.Equal(t, []int32{first, second, third, fourth}, sent)
}
