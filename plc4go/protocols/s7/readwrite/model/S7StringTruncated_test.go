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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi/utils"
)

// An S7 STRING says how many characters it holds (current length). When the frame ends before those characters
// do, ParseS7String stops at the end of the buffer and returns the characters it found as the whole string:
// the read reports OK with a shortened value. The same holds for WSTRING.
func TestParseS7String_aStringShorterThanItsCurrentLengthIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: ParseS7String returns a string cut short by the end of the frame as valid")
	t.Run("STRING", func(t *testing.T) {
		// max length 10, current length 5, only two characters follow
		value, err := ParseS7String(context.Background(), utils.NewReadBufferByteBased([]byte{10, 5, 'a', 'b'}), 10, "UTF8")
		assert.Error(t, err, "got %q", value)
	})
	t.Run("WSTRING", func(t *testing.T) {
		value, err := ParseS7String(context.Background(), utils.NewReadBufferByteBased([]byte{0, 10, 0, 5, 0, 'a', 0, 'b'}), 10, "UTF16")
		assert.Error(t, err, "got %q", value)
	})
}
