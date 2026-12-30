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

	"github.com/stretchr/testify/assert"
)

// The command byte of a status reply says how many bytes follow it. A status reply carries the application and
// the block start (2 bytes) before its status bytes, an extended status reply the coding, the application and the
// block start (3 bytes). The counts in c-bus.mspec ('commandTypeContainer.numBytes - 2' for STATUS,
// 'commandTypeContainer.numBytes - 3' for STATUS_EXTENDED) are computed without checking that numBytes covers
// that header: for STATUS with 1 byte, int32(1)-2 = -1 becomes uint64 max, the "no array" marker
// (CALDataStatus.go, statusBytes), and the reply parses without status bytes; for STATUS_EXTENDED with 2 bytes
// the uint8 subtraction wraps (CALDataStatusExtended.go, numberOfStatusBytes) and up to 255 bytes after the reply
// are read as its status bytes. Both reach every language generated from the mspec.
func TestCALDataParse_aStatusReplyShorterThanItsHeaderIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: the STATUS and STATUS_EXTENDED counts in c-bus.mspec underflow when the command byte declares fewer bytes than the reply header")
	tests := []struct {
		name  string
		bytes []byte
	}{
		{name: "status, 1 byte", bytes: []byte{0xC1, 0x38, 0x00}},
		// 2-3 wraps to 255: the 255 bytes behind the reply are taken as its status bytes.
		{name: "extended status, 2 bytes", bytes: append([]byte{0xE2, 0x00, 0x38, 0x00}, bytes.Repeat([]byte{0x55}, 255)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := CALDataParse[CALData](t.Context(), tt.bytes, NewRequestContext(false))
			assert.Error(t, err, "parsed as %v", data)
		})
	}
}
