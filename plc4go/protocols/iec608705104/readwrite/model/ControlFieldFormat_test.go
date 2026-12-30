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
)

// The first control octet tells the frame formats apart: bit 0 clear is an I-format (data) frame, 01 an S-format
// and 11 a U-format frame. The typeSwitch of APDU (iec-60870-5-104.mspec) lists the S and U control fields it
// knows and sends every other value to the I-format catch-all, also those with bit 0 set. An unknown U-format
// function, or an S-format frame with a reserved bit set, is parsed as a data frame: the connection acknowledges it
// and hands its payload to the subscribers as a measurement.
func TestAPDUParse_aControlFieldWithBitZeroSetIsNoDataFrame(t *testing.T) {
	t.Skip("fails until the fix lands: control fields with bit 0 set that are no known S or U frame parse as I-format frames")
	// A single point information (M_SP_NA_1, cause spontaneous, common address 1, IOA 1, value on) behind the
	// control field 03 00 00 00: a U-format control octet without any function bit.
	frame := []byte{0x68, 0x0E, 0x03, 0x00, 0x00, 0x00, 0x01, 0x01, 0x03, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x01}
	apdu, err := APDUParse[APDU](context.Background(), frame)
	if err == nil {
		_, isDataFrame := apdu.(APDUIFormat)
		assert.False(t, isDataFrame, "parsed as %T", apdu)
	}
}
