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

package eip

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
)

// A CIP STRING carries a 32-bit length. A length that does not fit the 16 bits the driver reads
// must not be cut down to its low half and returned as a good, shorter string.
func TestParsePlcValue_aStringLengthAbove16BitsIsNotTruncated(t *testing.T) {
	t.Skip("fails until the fix lands: parseStructured reads only the low 16 bits of the 4-byte STRING length")
	tag, err := NewTagHandler().ParseTag("%s:STRING")
	require.NoError(t, err)
	raw := make([]byte, stringDataOffset+4)
	binary.LittleEndian.PutUint16(raw, uint16(readWriteModel.CIPStructTypeCode_STRING))
	binary.LittleEndian.PutUint32(raw[stringLenOffset:], 0x00010002) // 65538 bytes announced, 4 sent
	copy(raw[stringDataOffset:], "abcd")

	value, err := parsePlcValue(tag.(PlcTag), raw, readWriteModel.CIPDataTypeCode_STRING)

	assert.Error(t, err, "got %v", value)
}
