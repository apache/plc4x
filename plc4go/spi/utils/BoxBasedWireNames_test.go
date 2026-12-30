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

package utils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Rendering a parsed message (String(), the debug and trace logs of every driver) writes it into a box based
// write buffer. Names in it can come from the device: the members of an ADS struct (internal/ads/Reader.go builds
// a PlcStruct keyed by the names the PLC reports). A name with an empty line in it leaves a header line without
// border runes, and unwrap slices runes[1:len-1] of it.
func TestWriteBufferBoxBased_aContextNameWithAnEmptyLineDoesNotPanic(t *testing.T) {
	t.Skip("fails until the fix lands: a box name containing an empty line panics in unwrap")
	writeBuffer := NewWriteBufferBoxBased(WithWriteBufferBoxBasedMergeSingleBoxes(), WithWriteBufferBoxBasedOmitEmptyBoxes())
	require.NotPanics(t, func() {
		require.NoError(t, writeBuffer.PushContext("outer"))
		require.NoError(t, writeBuffer.PushContext("member\n\nname"))
		require.NoError(t, writeBuffer.WriteUint8("value", 8, 42))
		require.NoError(t, writeBuffer.PopContext("member\n\nname"))
		require.NoError(t, writeBuffer.PopContext("outer"))
		_ = writeBuffer.GetBox().String()
	})
}
