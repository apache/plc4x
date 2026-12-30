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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
)

// A Hello goes out with its chunk type as the letter "F" (OPC UA Part 6, message header).
func TestMessageCodec_helloOnTheWire(t *testing.T) {
	hello := readWriteModel.NewOpcuaHelloRequest(
		readWriteModel.ChunkType_FINAL,
		VERSION,
		readWriteModel.NewOpcuaProtocolLimits(DEFAULT_RECEIVE_BUFFER_SIZE, DEFAULT_SEND_BUFFER_SIZE, DEFAULT_MAX_MESSAGE_SIZE, DEFAULT_MAX_CHUNK_COUNT),
		readWriteModel.NewPascalString(new("opc.test://hurz")),
	)
	bytes, err := readWriteModel.NewOpcuaAPU(hello).Serialize()
	require.NoError(t, err)

	assert.Equal(t, "HELF", string(bytes[:4]))

	// And it parses back as what it was.
	parsed, err := readWriteModel.OpcuaAPUParse(t.Context(), bytes, false, false)
	require.NoError(t, err)
	assert.Equal(t, readWriteModel.ChunkType_FINAL, parsed.GetMessage().GetChunk())
}
