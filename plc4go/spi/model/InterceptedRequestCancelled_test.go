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

package model

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/interceptors"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// A multi-tag request split by the SingleItemRequestInterceptor (KNXnet/IP reads, Modbus writes) with a context
// that has already ended: InterceptReadRequest/InterceptWriteRequest return no sub-requests, the merge loop over
// zero results collects no error, and the caller gets a result with Err nil and a response without any of its
// tags. The cancellation is lost; nothing was read or written.
func TestExecuteWithContextAndInterceptor_aCancelledMultiTagRequestReportsTheCancellation(t *testing.T) {
	t.Skip("fails until the fix lands: a cancelled multi-tag request split by the interceptor ends with Err nil")
	interceptor := interceptors.NewSingleItemRequestInterceptor(
		NewDefaultPlcReadRequest, NewDefaultPlcWriteRequest, NewDefaultPlcReadResponse, NewDefaultPlcWriteResponse,
		options.WithCustomLogger(zerolog.Nop()))
	tags := map[string]apiModel.PlcTag{"a": NewMockPlcTag(t), "b": NewMockPlcTag(t)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	t.Run("read", func(t *testing.T) {
		request := NewDefaultPlcReadRequest(tags, []string{"a", "b"}, NewMockPlcReader(t), interceptor)
		select {
		case result := <-request.Execute(ctx):
			require.NotNil(t, result)
			assert.ErrorIs(t, result.GetErr(), context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("no result")
		}
	})
	t.Run("write", func(t *testing.T) {
		request := NewDefaultPlcWriteRequest(tags, []string{"a", "b"}, nil, NewMockPlcWriter(t), interceptor)
		select {
		case result := <-request.Execute(ctx):
			require.NotNil(t, result)
			assert.ErrorIs(t, result.GetErr(), context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("no result")
		}
	})
}
