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

package bacnetip

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	model "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
)

// A CharacterString tag of 8193 bytes (an encoding byte and 8192 characters) fits in a segmented
// response. Its length in bits does not fit the 16 bits it is computed in; the tag must not come
// out as an empty string that leaves its characters to be read as the tags after it.
func TestCharacterStringTag_aLengthAbove8192IsNotReadAsEmpty(t *testing.T) {
	t.Skip("fails until the fix lands: BACnetTagPayloadCharacterString computes actualLength*8-8 in uint16, which wraps for a length above 8192")
	text := bytes.Repeat([]byte{'A'}, 8192)
	// Application tag 7 (CharacterString), extended length 0x2001 = 8193, encoding UTF-8 (0).
	data := append([]byte{0x75, 0xFE, 0x20, 0x01, 0x00}, text...)

	tag, err := model.BACnetApplicationTagParse[model.BACnetApplicationTag](context.Background(), data)

	if err == nil {
		characterString, ok := tag.(model.BACnetApplicationTagCharacterString)
		if assert.True(t, ok, "%T", tag) {
			assert.Equal(t, len(text), len(characterString.GetValue()), "the tag was read as a string of another length")
		}
	}
}

// A CharacterString tag of length 0 has not even its encoding byte. It must be an error, not a
// string read out of the bytes after it.
func TestCharacterStringTag_aLengthOf0IsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: BACnetTagPayloadCharacterString computes 0*8-8 in uint16, which wraps to 65528 bits read past the tag")
	// Application tag 7 (CharacterString) of length 0, followed by 8191 bytes of other tags.
	data := append([]byte{0x70, 0x00}, bytes.Repeat([]byte{0x21}, 8191)...)

	tag, err := model.BACnetApplicationTagParse[model.BACnetApplicationTag](context.Background(), data)

	assert.Error(t, err, "got a %T", tag)
}

// A BitString tag of length 1 holds only its unused-bits byte and so no bits at all; an unused-bits
// count of 1 contradicts it. It must be an error, not a bit read out of the next tag.
func TestBitStringTag_moreUnusedBitsThanBitsIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: BACnetTagPayloadBitString's count (1-1)*8-1 becomes the 'no array' marker as a uint64, and the unused bit is read from the next byte")
	// Application tag 8 (BitString) of length 1, unused bits 1, then the next tag's byte.
	data := []byte{0x81, 0x01, 0x91}

	tag, err := model.BACnetApplicationTagParse[model.BACnetApplicationTag](context.Background(), data)

	assert.Error(t, err, "got a %T", tag)
}
