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

package s7

import (
	"context"
	"io"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// A PLC answers the COTP connection request with something other than a connection confirm: a
// disconnect request (it refuses the connection) or a data frame. The connect has to fail on it
// without the driver panicking. The check of the setup's expectation type-asserted the frame to a
// connection confirm without looking, and panicked inside the codec's receive worker; the worker
// recovered, logged the panic with its stack and was started again, and the connect waited for its
// timeout.
func TestConnect_aPlcRefusingTheCotpConnectionCausesNoPanic(t *testing.T) {
	t.Skip("fails until the fix lands: the cotp setup type-asserts the answer to a connection confirm without checking")
	var panics atomic.Int32
	logger := zerolog.New(io.Discard).Hook(zerolog.HookFunc(func(_ *zerolog.Event, _ zerolog.Level, message string) {
		if message == "panic-ed" || message == "panic-ed while receiving" {
			panics.Add(1)
		}
	}))
	driver := NewDriver(options.WithCustomLogger(logger))

	refusingPlc := func(transportInstance *test.TransportInstance, data []byte) {
		packet, err := readWriteModel.TPKTPacketParse(context.Background(), data)
		if err != nil {
			t.Errorf("fake PLC: unparseable frame %x: %v", data, err)
			return
		}
		request, ok := packet.GetPayload().(readWriteModel.COTPPacketConnectionRequest)
		if !ok {
			return
		}
		refusal, err := readWriteModel.NewTPKTPacket(readWriteModel.NewCOTPPacketDisconnectRequest(
			nil, nil, request.GetSourceReference(), 0x0001, readWriteModel.COTPProtocolClass_CLASS_0)).Serialize()
		if err != nil {
			t.Errorf("fake PLC: serializing the disconnect request: %v", err)
			return
		}
		transportInstance.FillReadBuffer(refusal)
	}

	_, err := connectWithOptions(t, driver, t.Name(), refusingPlc, map[string][]string{"read-timeout-ms": {"500"}}, 0)

	assert.Error(t, err, "a refused connection is not a connection")
	assert.Zero(t, panics.Load(), "panics in the codec while the PLC refused the connection")
}
