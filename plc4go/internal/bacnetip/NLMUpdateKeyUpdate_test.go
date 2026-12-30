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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	model "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
)

// An Update-Key-Set network message announces in its control flags which parts of key set 1 and
// key set 2 it carries: one flag for key revision, activation time and expiration time, one for
// key count and keys. Each part is read when its own flag is set, and key set 2 has as many keys as
// its own key count says.
func TestNLMUpdateKeyUpdate_eachKeySetIsReadAsItsFlagsSay(t *testing.T) {
	type keySet struct {
		revision   *byte
		activation *uint32
		expiration *uint32
		keyIds     []uint16
	}
	ptr := func(v uint32) *uint32 { return &v }
	rev := func(v byte) *byte { return &v }
	tests := []struct {
		name       string
		data       []byte
		set1, set2 keySet
	}{
		{
			name: "set 1 revision, activation and expiration time",
			// control flags 0x80: set 1 key revision, activation time, expiration time present
			data: []byte{0x0E, 0x80, 0x01, 0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x20},
			set1: keySet{revision: rev(0x01), activation: ptr(0x10), expiration: ptr(0x20)},
		},
		{
			name: "set 2 only",
			// control flags 0x18: set 2 key revision, activation time, expiration time present; set 2 key count, keys present
			data: []byte{0x0E, 0x18, 0x02, 0x00, 0x00, 0x00, 0x30, 0x00, 0x00, 0x00, 0x40,
				0x02, 0x00, 0x02, 0x01, 0xCC, 0x00, 0x03, 0x01, 0xDD},
			set2: keySet{revision: rev(0x02), activation: ptr(0x30), expiration: ptr(0x40), keyIds: []uint16{2, 3}},
		},
		{
			name: "both sets with different key counts",
			// control flags 0xD8: everything of set 1 and set 2 present
			data: []byte{0x0E, 0xD8,
				0x01, 0x00, 0x00, 0x00, 0x10, 0x00, 0x00, 0x00, 0x20, 0x01, 0x00, 0x01, 0x02, 0xAA, 0xBB,
				0x02, 0x00, 0x00, 0x00, 0x30, 0x00, 0x00, 0x00, 0x40, 0x02, 0x00, 0x02, 0x01, 0xCC, 0x00, 0x03, 0x01, 0xDD},
			set1: keySet{revision: rev(0x01), activation: ptr(0x10), expiration: ptr(0x20), keyIds: []uint16{1}},
			set2: keySet{revision: rev(0x02), activation: ptr(0x30), expiration: ptr(0x40), keyIds: []uint16{2, 3}},
		},
	}
	keyIds := func(entries []model.NLMUpdateKeyUpdateKeyEntry) []uint16 {
		var ids []uint16
		for _, entry := range entries {
			ids = append(ids, entry.GetKeyIdentifier())
		}
		return ids
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nlm, err := model.NLMParse[model.NLM](context.Background(), tt.data, uint16(len(tt.data)))
			require.NoError(t, err)
			update, ok := nlm.(model.NLMUpdateKeyUpdate)
			require.True(t, ok, "%T", nlm)
			assert.Equal(t, tt.set1.revision, update.GetSet1KeyRevision(), "set 1 key revision")
			assert.Equal(t, tt.set1.activation, update.GetSet1ActivationTime(), "set 1 activation time")
			assert.Equal(t, tt.set1.expiration, update.GetSet1ExpirationTime(), "set 1 expiration time")
			assert.Equal(t, tt.set1.keyIds, keyIds(update.GetSet1Keys()), "set 1 keys")
			assert.Equal(t, tt.set2.revision, update.GetSet2KeyRevision(), "set 2 key revision")
			assert.Equal(t, tt.set2.activation, update.GetSet2ActivationTime(), "set 2 activation time")
			assert.Equal(t, tt.set2.expiration, update.GetSet2ExpirationTime(), "set 2 expiration time")
			assert.Equal(t, tt.set2.keyIds, keyIds(update.GetSet2Keys()), "set 2 keys")
		})
	}
}
