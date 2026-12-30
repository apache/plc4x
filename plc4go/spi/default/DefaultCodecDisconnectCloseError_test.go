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

package _default

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// Disconnect stops the workers, closes the transport and then fails the open expectations. When closing the
// transport fails it returns before failing them: the expire worker is gone too, so their error handlers never
// run and a caller waiting for its answer through them waits for good (or for its own context).
func Test_defaultCodec_Disconnect_failsTheExpectationsAlsoWhenClosingTheTransportFails(t *testing.T) {
	t.Skip("fails until the fix lands: Disconnect returns before failing the expectations when the transport's Close fails")
	requirements := NewMockDefaultCodecRequirements(t)
	requirements.EXPECT().Receive(mock.Anything).RunAndReturn(func(ctx context.Context) (spi.Message, error) {
		<-ctx.Done()
		return nil, nil
	}).Maybe()
	instance := NewMockTransportInstance(t)
	instance.EXPECT().IsConnected().Return(true).Maybe()
	instance.EXPECT().Close().Return(errors.New("close failed")).Maybe()
	codec := buildDefaultCodec(requirements, instance, options.WithCustomLogger(zerolog.New(io.Discard)))
	require.NoError(t, codec.Connect(t.Context()))

	failed := make(chan error, 1)
	codec.Expect(t.Context(), "request",
		func(spi.Message) bool { return true },
		func(spi.Message) error { return nil },
		func(err error) error {
			failed <- err
			return nil
		})

	require.Error(t, codec.Disconnect())
	select {
	case err := <-failed:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("the open expectation was not failed")
	}
}
