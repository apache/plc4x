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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ReadBigFloat hands the float64 it read to big.NewFloat, which panics with big.ErrNaN on a NaN. A NaN is eight
// bytes a device can send like any other.
func TestReadBufferByteBased_ReadBigFloatOfANaNIsNoPanic(t *testing.T) {
	t.Skip("fails until the fix lands: ReadBigFloat panics on a NaN read from the buffer")
	readBuffer := NewReadBufferByteBased([]byte{0x7F, 0xF8, 0, 0, 0, 0, 0, 0})
	require.NotPanics(t, func() {
		_, err := readBuffer.ReadBigFloat("value", 64)
		assert.Error(t, err, "a NaN has no big.Float representation")
	})
}
