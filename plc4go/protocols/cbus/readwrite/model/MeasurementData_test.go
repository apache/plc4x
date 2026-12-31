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
	"github.com/stretchr/testify/require"
)

// The raw value of a measurement is its two value bytes, the first the high byte. plc4go shifted the 8 bit high
// byte by 8 without widening it first and so lost it: 0x12 0x34 read as 0x34.
func TestMeasurementDataParse_rawValueKeepsTheHighByte(t *testing.T) {
	raw := []byte{0x0E, 0x01, 0x02, 0x00, 0x01, 0x12, 0x34}
	data, err := MeasurementDataParse[MeasurementData](t.Context(), raw)
	require.NoError(t, err)
	measurement, ok := data.(MeasurementDataChannelMeasurementData)
	require.True(t, ok, "%T", data)
	assert.EqualValues(t, 0x12, measurement.GetMsb())
	assert.EqualValues(t, 0x34, measurement.GetLsb())
	assert.EqualValues(t, 0x1234, measurement.GetRawValue())

	serialized, err := measurement.Serialize()
	require.NoError(t, err)
	assert.Equal(t, raw, serialized)
}
