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

package fields

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/codegen/io"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// An optional complex field that is absent: the complex reader pulls the field's context, the parser of the
// type fails its first assertion, and the reader returns without closing the context (generated parsers return
// early in the same way). ReadOptionalField resets the position and carries on, but the read buffer's nesting
// depth stays raised. A message with enough absent optional complex fields (BACnet ReadPropertyMultiple results
// without propertyArrayIndex, for one) runs into the nesting limit of 1024 and a valid message fails to parse.
func TestReadOptionalField_anAbsentComplexFieldLeavesTheNestingDepthAsItWas(t *testing.T) {
	t.Skip("fails until the fix lands: an absent optional complex field leaves its context pulled on the read buffer")
	readBuffer := utils.NewReadBufferByteBased([]byte{0x00, 0x00})
	absent := io.NewDataReaderComplexDefault(func(context.Context, utils.ReadBuffer) (uint8, error) {
		return 0, utils.ParseAssertError{Message: "not this type"}
	}, readBuffer)
	reader := NewFieldReaderOptional[uint8](zerolog.Nop())

	for i := range 2000 {
		value, err := reader.ReadOptionalField(t.Context(), "optional", absent, true)
		require.NoError(t, err, "absent field %d", i)
		require.Nil(t, value)
	}
	require.NoError(t, readBuffer.PullContext("next"), "a valid field after the absent ones")
}
