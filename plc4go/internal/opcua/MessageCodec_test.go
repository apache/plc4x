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
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
)

// A Hello goes out with its chunk type as the letter "F" (OPC UA Part 6, message header) and with
// the length of the whole message, as the bytes of the shared DriverTestsuite say.
func TestMessageCodec_helloOnTheWire(t *testing.T) {
	hello := readWriteModel.NewOpcuaHelloRequest(
		readWriteModel.ChunkType_FINAL,
		VERSION,
		readWriteModel.NewOpcuaProtocolLimits(DEFAULT_RECEIVE_BUFFER_SIZE, DEFAULT_SEND_BUFFER_SIZE, DEFAULT_MAX_MESSAGE_SIZE, DEFAULT_MAX_CHUNK_COUNT),
		readWriteModel.NewPascalString(new("opc.test://hurz")),
	)
	bytes, err := readWriteModel.NewOpcuaAPU(hello).Serialize()
	require.NoError(t, err)

	expected, err := hex.DecodeString("48454c462f00000000000000ffff0000ffff00000000200040000000" + "0f0000006f70632e746573743a2f2f6875727a")
	require.NoError(t, err)
	assert.Equal(t, expected, bytes)
	assert.Equal(t, "HELF", string(bytes[:4]))
	assert.Equal(t, uint32(len(bytes)), binary.LittleEndian.Uint32(bytes[4:8]))

	// And it parses back as what it was.
	parsed, err := readWriteModel.OpcuaAPUParse(t.Context(), bytes, false, false)
	require.NoError(t, err)
	assert.Equal(t, readWriteModel.ChunkType_FINAL, parsed.GetMessage().GetChunk())
}

// A string counts with its characters in the length of the message that carries it.
func TestMessageCodec_pascalStringLength(t *testing.T) {
	assert.Equal(t, uint64(4+5), readWriteModel.NewPascalString(new("hello")).GetLengthInBytes(t.Context()))
	assert.Equal(t, uint64(4), readWriteModel.NewPascalString(nil).GetLengthInBytes(t.Context()))
}
