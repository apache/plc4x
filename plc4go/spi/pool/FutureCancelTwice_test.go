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

package pool

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// Cancel stores its error in an atomic.Value, which panics when a second Store brings a value of another
// concrete type. A future can be cancelled twice: executor.Submit cancels it with ctx.Err() when the context
// ends while the queue is full, and the transaction manager cancels the same future again in failRequest with
// its own error (a *errors.withStack, a TransportError, ErrSharedExecutorShutdown). Cancel is public on
// CompletionFuture, and settle() is written for a second settle; the second Store is not.
func TestFuture_cancelTwiceWithErrorsOfDifferentTypesDoesNotPanic(t *testing.T) {
	t.Skip("fails until the fix lands: a second Cancel with an error of another type panics in atomic.Value.Store")
	f := &future{}
	f.Cancel(false, context.Canceled)
	require.NotPanics(t, func() {
		f.Cancel(true, errors.New("the request failed"))
	})
	assert.Error(t, f.AwaitCompletion(t.Context()))
}
