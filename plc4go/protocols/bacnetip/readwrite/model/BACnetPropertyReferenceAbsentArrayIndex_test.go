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
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/utils"
)

// A property reference without its optional array index: the generated parser of the array index (a context tag)
// pulls its contexts, fails on the tag number of the next reference and returns. The optional field resets the
// position and goes on; every context the failed parse opened has to be closed again, or a list of more than a
// few hundred such references runs into the nesting limit of the read buffer and a valid message fails to parse.
func TestBACnetPropertyReference_absentArrayIndexLeavesTheNestingDepthAsItWas(t *testing.T) {
	const references = 2000
	// context tag 0, length 1: property identifier present-value (85); no array index (context tag 1)
	readBuffer := utils.NewReadBufferByteBased(bytes.Repeat([]byte{0x09, 0x55}, references))
	for i := range references {
		reference, err := BACnetPropertyReferenceParseWithBuffer(t.Context(), readBuffer)
		require.NoError(t, err, "reference %d", i)
		require.Nil(t, reference.GetArrayIndex(), "reference %d", i)
	}
}
