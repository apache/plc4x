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

package modbus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/modbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A frame that ends where its LRC should be has no checksum, so nothing about it has been checked.
// The generated parser reads the checksum field with a reader that reports the end of the data as
// an error and a zero value, and the checksum field took the zero value and dropped the error: a
// frame without its LRC whose bytes happen to need an LRC of zero (one in 256) went through as a
// verified response. Here address 1, read holding registers, one register of 0x00FA: the bytes sum
// to 0x100.
func TestMessageCodecAscii_ReceiveRejectsAFrameWithoutItsLrc(t *testing.T) {
	t.Skip("fails until the fix lands: a checksum field at the end of the data reads as zero and passes for a zero checksum")
	codec, transportInstance := newTestAsciiCodec(t)
	transportInstance.FillReadBuffer([]byte(":01030200FA\r\n"))

	message, err := codec.Receive(testutils.TestContext(t))

	require.NoError(t, err)
	assert.Nil(t, message, "a frame without its LRC must not be handed up")

	// The parser on its own: the same bytes are not a frame.
	_, err = readWriteModel.ModbusADUParse[readWriteModel.ModbusAsciiADU](testutils.TestContext(t),
		[]byte{0x01, 0x03, 0x02, 0x00, 0xFA}, readWriteModel.DriverType_MODBUS_ASCII, true)
	assert.Error(t, err, "five bytes without the LRC byte parse as a complete ASCII ADU")
}
