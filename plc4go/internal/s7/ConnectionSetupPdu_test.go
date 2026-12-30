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
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi/options"
)

// A PDU length below what every S7 device supports (240 bytes) cannot carry the requests the
// driver splits reads into: below the 14 bytes of an empty read response the size computation
// wrapped around and no read was split any more, from 14 to 19 bytes every read was cut into
// one-byte requests. plc4j refuses such a setup answer (S7CotpConnection.doSetupCommunication, the
// smaller of 240 and the configured PDU size); the connect has to fail here as well.
func TestConnect_aPduLengthBelowTheMinimumFailsTheConnect(t *testing.T) {
	t.Skip("fails until the fix lands: the negotiated pdu length is taken without a lower bound")
	for _, pduLength := range []uint16{0, 13, 16} {
		t.Run(fmt.Sprintf("pdu length %d", pduLength), func(t *testing.T) {
			driver := NewDriver(options.WithCustomLogger(zerolog.Nop()))
			_, err := connectWithOptions(t, driver, t.Name(), fakeS7Plc(t, 1, 1, pduLength), nil, 10*time.Second)
			assert.Error(t, err, "a connection with a PDU length of %d bytes", pduLength)
		})
	}
}
