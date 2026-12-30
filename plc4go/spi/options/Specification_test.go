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

package options

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseUnsigned(t *testing.T) {
	for _, value := range []string{"0", "255"} {
		_, err := ParseUnsigned("unit", value, 0, 255)
		assert.NoError(t, err, value)
	}
	parsed, err := ParseUnsigned("unit", "42", 0, 255)
	require.NoError(t, err)
	assert.Equal(t, uint64(42), parsed)
	// Out of range, signed, not a number, beyond 64 bits.
	for _, value := range []string{"256", "-1", "+1", "x", "18446744073709551616"} {
		_, err := ParseUnsigned("unit", value, 0, 255)
		assert.ErrorContains(t, err, "unit must be a whole number from 0 to 255. Was "+value, value)
	}
	_, err = ParseUnsigned("timeout", "0", 1, 10)
	assert.Error(t, err, "below the minimum")
}

func TestParseSigned(t *testing.T) {
	parsed, err := ParseSigned("offset", "-5", -10, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(-5), parsed)
	for _, value := range []string{"-11", "11", "x"} {
		_, err := ParseSigned("offset", value, -10, 10)
		assert.ErrorContains(t, err, "offset must be a whole number from -10 to 10. Was "+value, value)
	}
}

func TestParseBoolean(t *testing.T) {
	for value, expected := range map[string]bool{"true": true, "TRUE": true, "False": false, "false": false} {
		parsed, err := ParseBoolean("flag", value)
		require.NoError(t, err, value)
		assert.Equal(t, expected, parsed, value)
	}
	for _, value := range []string{"1", "yes", "t"} {
		_, err := ParseBoolean("flag", value)
		assert.ErrorContains(t, err, "flag must be true or false. Was "+value, value)
	}
}

func TestParseEnum(t *testing.T) {
	parsed, err := ParseEnum("order", "LITTLE", "BIG", "LITTLE")
	require.NoError(t, err)
	assert.Equal(t, "LITTLE", parsed)
	_, err = ParseEnum("order", "little", "BIG", "LITTLE")
	assert.ErrorContains(t, err, "order must be one of BIG, LITTLE. Was little")
}

func TestParseDouble(t *testing.T) {
	for value, expected := range map[string]float64{"1.5": 1.5, "-2": -2, "0": 0} {
		parsed, err := ParseDouble("scale", value)
		require.NoError(t, err, value)
		assert.Equal(t, expected, parsed, value)
	}
	for _, value := range []string{"1e5", "0x1p-2", "Inf", "NaN", ".5", "1.", "x", "1e999"} {
		_, err := ParseDouble("scale", value)
		assert.ErrorContains(t, err, "scale must be a decimal number. Was "+value, value)
	}
}

func TestParseChoice(t *testing.T) {
	parsed, err := ParseChoice("level", "HIGH", "low", "high")
	require.NoError(t, err)
	assert.Equal(t, "high", parsed, "the value as the specification writes it")
	_, err = ParseChoice("level", "medium", "low", "high")
	assert.ErrorContains(t, err, "level must be one of low, high. Was medium")
}
