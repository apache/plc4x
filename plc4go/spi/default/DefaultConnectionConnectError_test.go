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
	"io"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// Connect marks the connection connected whether the codec connected or not (bacnetip, firmata and
// iec608705104 connect through it). A connection whose codec failed to connect reports IsConnected true.
func Test_defaultConnection_Connect_aFailedCodecConnectLeavesTheConnectionUnconnected(t *testing.T) {
	t.Skip("fails until the fix lands: Connect sets connected also when the codec failed to connect")
	codec := NewMockMessageCodec(t)
	codec.EXPECT().Connect(mock.Anything).Return(errors.New("connection refused"))
	requirements := NewMockDefaultConnectionRequirements(t)
	requirements.EXPECT().GetMessageCodec().Return(codec)
	connection := buildDefaultConnection(requirements, options.WithCustomLogger(zerolog.New(io.Discard)))

	assert.Error(t, connection.Connect(t.Context()))
	assert.False(t, connection.IsConnected())
}
