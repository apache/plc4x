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
	"testing"

	"github.com/stretchr/testify/assert"
)

// The application data whose length is the command byte's minus the bytes read before it ends in a parse error
// when the command byte declares fewer bytes than those. plc4go's read buffer already refused the negative byte
// counts; the mspec now says so for every language.
func TestApplicationDataParse_aCommandShorterThanItsHeaderIsAnError(t *testing.T) {
	t.Run("lighting label, 1 byte", func(t *testing.T) {
		// group, text label options, language: 3 bytes
		data, err := LightingDataParse[LightingData](t.Context(), []byte{0xA1, 0x01, 0x00, 0x01, 0x55, 0x55})
		assert.Error(t, err, "parsed as %v", data)
	})
	t.Run("security off, 0 bytes", func(t *testing.T) {
		data, err := SecurityDataParse[SecurityData](t.Context(), []byte{0x00, 0x01, 0x55})
		assert.Error(t, err, "parsed as %v", data)
	})
	t.Run("telephony line off hook, 1 byte", func(t *testing.T) {
		// argument and reason: 2 bytes
		data, err := TelephonyDataParse[TelephonyData](t.Context(), []byte{0xA1, 0x02, 0x01, 0x55})
		assert.Error(t, err, "parsed as %v", data)
	})
	t.Run("telephony line off hook, 2 bytes", func(t *testing.T) {
		data, err := TelephonyDataParse[TelephonyData](t.Context(), []byte{0xA2, 0x02, 0x01})
		if assert.NoError(t, err) {
			assert.Equal(t, "", data.(TelephonyDataLineOffHook).GetNumber())
		}
	})
}
