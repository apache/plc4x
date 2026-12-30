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
)

// The short (KNX layout) float reads a sign, a 5-bit exponent and a 10-bit mantissa. The error of the mantissa
// read is dropped: with fewer bits left than the mantissa needs, the value 0 comes back without an error.
func TestReadBufferByteBased_ReadFloat32OfATruncatedShortFloatIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: ReadFloat32 drops the error of the mantissa read and returns 0")
	// One byte: sign and exponent fit, the mantissa does not.
	readBuffer := NewReadBufferByteBased([]byte{0x12})
	value, err := readBuffer.ReadFloat32("value", 16)
	assert.Error(t, err, "got %v", value)
}
