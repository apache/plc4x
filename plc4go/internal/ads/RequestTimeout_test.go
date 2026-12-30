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

package ads

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

func TestRequestTimeout_comesFromTheConfiguration(t *testing.T) {
	connection := &Connection{configuration: model.Configuration{RequestTimeout: 1500 * time.Millisecond}}
	assert.Equal(t, 1500*time.Millisecond, connection.requestTimeout())
}

func TestRequestTimeout_fallsBackToTheDefaultWhenNotSet(t *testing.T) {
	connection := &Connection{}
	assert.Equal(t, 4*time.Second, connection.requestTimeout())
}

func TestReadWithTimeout_givesUpAfterTheGivenTimeout(t *testing.T) {
	neverAnswered := make(chan readWriteModel.AmsPacket)

	start := time.Now()
	_, err := ReadWithTimeout[readWriteModel.AdsReadResponse](context.Background(), neverAnswered, nil, 50*time.Millisecond)
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "timeout after 50ms")
	assert.Less(t, elapsed, 2*time.Second, "the default timeout must not be used")
}

// A caller that stops waiting (the connection was closed, the context ended) is not told the
// device timed out: a connect that failed for that reason reported "timeout after 4s" after a
// fraction of that.
func TestReadWithTimeout_aCallerThatStopsWaitingIsNotReportedAsATimeout(t *testing.T) {
	neverAnswered := make(chan readWriteModel.AmsPacket)
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("connection closed"))

	start := time.Now()
	_, err := ReadWithTimeout[readWriteModel.AdsReadResponse](ctx, neverAnswered, nil, 5*time.Second)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "timeout")
	assert.Contains(t, err.Error(), "connection closed")
	assert.Less(t, time.Since(start), time.Second, "the request must not wait for its timeout")
}

func TestReadWithTimeout_returnsAnErrorTheCodecReportsAtOnce(t *testing.T) {
	neverAnswered := make(chan readWriteModel.AmsPacket)
	failed := make(chan error, 1)
	failed <- errors.New("disconnected")

	start := time.Now()
	_, err := ReadWithTimeout[readWriteModel.AdsReadResponse](context.Background(), neverAnswered, failed, 5*time.Second)

	require.EqualError(t, err, "disconnected")
	assert.Less(t, time.Since(start), time.Second, "the request must not wait for its timeout")
}

func TestReadWithTimeout_returnsTheResponseWhenItArrivesInTime(t *testing.T) {
	answered := make(chan readWriteModel.AmsPacket, 1)
	netId := readWriteModel.NewAmsNetId(127, 0, 0, 1, 1, 1)
	answered <- readWriteModel.NewAdsReadResponse(netId, 851, netId, 65534, readWriteModel.ReturnCode_OK, 1, readWriteModel.ReturnCode_OK, []byte{0x01})

	response, err := ReadWithTimeout[readWriteModel.AdsReadResponse](context.Background(), answered, nil, time.Second)

	require.NoError(t, err)
	assert.Equal(t, []byte{0x01}, response.GetData())
}
