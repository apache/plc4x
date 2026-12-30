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

package modbus

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseConfiguration(t *testing.T, connectionOptions map[string][]string) Configuration {
	t.Helper()
	configuration, err := ParseFromOptions(zerolog.Nop(), connectionOptions)
	require.NoError(t, err)
	return configuration
}

// A connection string that says nothing gets what plc4j's ModbusTcpConfiguration defaults to.
func TestParseFromOptions_defaults(t *testing.T) {
	configuration := parseConfiguration(t, map[string][]string{})

	assert.Equal(t, uint8(1), configuration.unitIdentifier)
	assert.Equal(t, BigEndianOrder, configuration.defaultPayloadByteOrder)
	assert.Equal(t, "4x00001:BOOL", configuration.pingAddress)
	assert.Equal(t, 5*time.Second, configuration.requestTimeout)
	assert.Equal(t, uint16(2000), configuration.maxCoilsPerRequest)
	assert.Equal(t, uint16(125), configuration.maxRegistersPerRequest)
	assert.Equal(t, DefaultConfiguration(), configuration)
}

// plc4j spells the option default-unit-identifier, the Go driver has always called it
// unit-identifier. Both work, so that neither an existing connection string nor one copied from
// plc4j breaks.
// One name, the same one plc4j declares. This driver used to accept "unit-identifier" as well,
// which plc4j never did - so that connection string set the unit here and was silently ignored
// there. It is now reported as an unknown option like any other name nothing reads.
func TestParseFromOptions_unitIdentifier(t *testing.T) {
	assert.Equal(t, uint8(9), parseConfiguration(t, map[string][]string{"default-unit-identifier": {"9"}}).unitIdentifier)

	// The old spelling no longer binds; the default stands.
	assert.Equal(t, DefaultModbusTcpOptions().DefaultUnitIdentifier, parseConfiguration(t, map[string][]string{"unit-identifier": {"9"}}).unitIdentifier)
}

func TestParseFromOptions_defaultPayloadByteOrder(t *testing.T) {
	for _, name := range []string{"BIG_ENDIAN", "LITTLE_ENDIAN", "BIG_ENDIAN_BYTE_SWAP", "LITTLE_ENDIAN_BYTE_SWAP"} {
		t.Run(name, func(t *testing.T) {
			expected, ok := ByteOrderByName(name)
			require.True(t, ok)
			configuration := parseConfiguration(t, map[string][]string{"default-payload-byte-order": {name}})
			assert.Equal(t, expected, configuration.defaultPayloadByteOrder)
		})
	}
}

func TestParseFromOptions_pingAddress(t *testing.T) {
	configuration := parseConfiguration(t, map[string][]string{"ping-address": {"holding-register:5:INT"}})
	assert.Equal(t, "holding-register:5:INT", configuration.pingAddress)
}

// The request timeout is stated in milliseconds, as it is in plc4j.
func TestParseFromOptions_requestTimeout(t *testing.T) {
	configuration := parseConfiguration(t, map[string][]string{"request-timeout-ms": {"250"}})
	assert.Equal(t, 250*time.Millisecond, configuration.requestTimeout)
}

// The two ceilings the read optimizer merges within. plc4j has declared and documented them since
// 0.13.0; this driver never read them, so a connection string that named them was ignored here.
func TestParseFromOptions_maxPerRequest(t *testing.T) {
	configuration := parseConfiguration(t, map[string][]string{
		"max-coils-per-request":     {"64"},
		"max-registers-per-request": {"20"},
	})
	assert.Equal(t, uint16(64), configuration.maxCoilsPerRequest)
	assert.Equal(t, uint16(20), configuration.maxRegistersPerRequest)

	// Each stands on its own; naming one leaves the other at its default.
	assert.Equal(t, DefaultModbusTcpOptions().MaxRegistersPerRequest,
		parseConfiguration(t, map[string][]string{"max-coils-per-request": {"64"}}).maxRegistersPerRequest)
	assert.Equal(t, DefaultModbusTcpOptions().MaxCoilsPerRequest,
		parseConfiguration(t, map[string][]string{"max-registers-per-request": {"20"}}).maxCoilsPerRequest)
}

// An option the driver can't make sense of is an error - silently falling back to a default would
// leave the caller talking to the device in a way they didn't ask for.
// TestParseFromOptions_clampsPerRequestCeilings covers a value that is usable but out of range.
//
// These are CLAMPED rather than rejected, deliberately. plc4j declares both options as plain ints
// with no validation, so a connection string that opens a connection there has to open one here -
// refusing it would make the option less portable than it was while plc4go ignored it entirely,
// which is the opposite of the point of supporting it. It also cannot break an existing
// deployment: a connection string carrying a nonsense ceiling works today (silently ignored) and
// must keep working. The value is pinned to something usable and the reason is logged.
//
// Values that are not numbers at all are still an error - see TestParseFromOptions_rejectsBadValues.
func TestParseFromOptions_clampsPerRequestCeilings(t *testing.T) {
	for _, test := range []struct {
		name         string
		options      map[string][]string
		wantCoils    uint16
		wantRegister uint16
	}{
		{"zero reads nothing, so the default stands", map[string][]string{
			"max-coils-per-request": {"0"}, "max-registers-per-request": {"0"}},
			maxCoilQuantity, maxRegisterQuantity},
		{"beyond what one request can carry is clamped", map[string][]string{
			"max-coils-per-request": {"2001"}, "max-registers-per-request": {"126"}},
			maxCoilQuantity, maxRegisterQuantity},
		{"a usable value is taken as given", map[string][]string{
			"max-coils-per-request": {"8"}, "max-registers-per-request": {"1"}},
			8, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			configuration, err := ParseFromOptions(zerolog.Nop(), test.options)
			require.NoError(t, err, "a usable-but-out-of-range ceiling must not stop the connection opening")
			assert.Equal(t, test.wantCoils, configuration.maxCoilsPerRequest)
			assert.Equal(t, test.wantRegister, configuration.maxRegistersPerRequest)
		})
	}
}

// single-coil-write is off unless the connection string turns it on, as in plc4j.
func TestParseFromOptions_singleCoilWrite(t *testing.T) {
	assert.False(t, parseConfiguration(t, map[string][]string{}).singleCoilWrite)
	assert.True(t, parseConfiguration(t, map[string][]string{"single-coil-write": {"true"}}).singleCoilWrite)
	assert.False(t, parseConfiguration(t, map[string][]string{"single-coil-write": {"false"}}).singleCoilWrite)
	assert.True(t, parseConfiguration(t, map[string][]string{"single-coil-write": {"TRUE"}}).singleCoilWrite)
}

func TestParseFromOptions_rejectsBadValues(t *testing.T) {
	for _, test := range []struct {
		name              string
		connectionOptions map[string][]string
	}{
		{"unit identifier beyond a byte", map[string][]string{"default-unit-identifier": {"256"}}},
		{"unit identifier that isn't a number", map[string][]string{"default-unit-identifier": {"nope"}}},
		{"unknown byte order", map[string][]string{"default-payload-byte-order": {"MIDDLE_ENDIAN"}}},
		{"unparsable ping address", map[string][]string{"ping-address": {"this is not an address"}}},
		{"request timeout that isn't a number", map[string][]string{"request-timeout-ms": {"soon"}}},
		{"request timeout of zero", map[string][]string{"request-timeout-ms": {"0"}}},
		{"coils per request that isn't a number", map[string][]string{"max-coils-per-request": {"lots"}}},
		{"registers per request that isn't a number", map[string][]string{"max-registers-per-request": {"lots"}}},
		{"coils per request beyond a uint16", map[string][]string{"max-coils-per-request": {"65536"}}},
		{"single-coil-write that isn't a boolean", map[string][]string{"single-coil-write": {"sometimes"}}},
		{"single-coil-write as a number, which plc4j reads as false", map[string][]string{"single-coil-write": {"1"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseFromOptions(zerolog.Nop(), test.connectionOptions)
			assert.Error(t, err)
		})
	}
}

// The request timeout becomes the deadline the codec derives the lifetime of its expectation from.
func TestWithRequestTimeout(t *testing.T) {
	t.Run("applies the configured timeout", func(t *testing.T) {
		ctx, cancel := withRequestTimeout(context.Background(), time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.WithinDuration(t, time.Now().Add(time.Minute), deadline, 5*time.Second)
	})
	t.Run("keeps a deadline the caller brought", func(t *testing.T) {
		callerDeadline := time.Now().Add(time.Hour)
		callerCtx, cancelCaller := context.WithDeadline(context.Background(), callerDeadline)
		defer cancelCaller()

		ctx, cancel := withRequestTimeout(callerCtx, time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.Equal(t, callerDeadline, deadline)
	})
	t.Run("adds no deadline without a timeout", func(t *testing.T) {
		ctx, cancel := withRequestTimeout(context.Background(), 0)
		defer cancel()
		_, ok := ctx.Deadline()
		assert.False(t, ok)
	})
	t.Run("cancelling releases the request", func(t *testing.T) {
		ctx, cancel := withRequestTimeout(context.Background(), time.Minute)
		cancel()
		assert.Error(t, ctx.Err())
	})
}

// The defaults modbus.options declares are what DefaultConfiguration builds on, so they have to be
// valid here, and the per-request ceilings have to be the ones the modbus specification imposes:
// merging up to them asks for the largest request that can be answered at all.
func TestTheDefaultsAreValid(t *testing.T) {
	_, err := configurationFrom(zerolog.Nop(), DefaultModbusTcpOptions())
	require.NoError(t, err)
	assert.Equal(t, uint16(maxCoilQuantity), DefaultModbusTcpOptions().MaxCoilsPerRequest)
	assert.Equal(t, uint16(maxRegisterQuantity), DefaultModbusTcpOptions().MaxRegistersPerRequest)
}

// Every byte order modbus.options lets a connection string name is one this driver knows, and the
// other way round: a value one has and the other lacks would be documented and refused, or
// accepted and undocumented.
func TestEveryDeclaredByteOrderIsKnown(t *testing.T) {
	declared := map[string]bool{}
	for _, value := range ModbusByteOrderValues {
		_, ok := ByteOrderByName(string(value))
		assert.True(t, ok, "modbus.options declares %s, which ByteOrder does not know", value)
		declared[string(value)] = true
	}
	for _, name := range byteOrderNames {
		assert.True(t, declared[name], "ByteOrder knows %s, which modbus.options does not declare", name)
	}
}

// ParseFromOptions reads the modbus-tcp options for all three drivers, which is only right while
// modbus.options declares the same ones for each. The conversions do not compile unless the three
// option structs have the same fields.
func TestTheThreeDriversDeclareTheSameOptions(t *testing.T) {
	assert.Equal(t, ModbusTcpOptionsDeclarations, ModbusRtuOptionsDeclarations)
	assert.Equal(t, ModbusTcpOptionsDeclarations, ModbusAsciiOptionsDeclarations)
	assert.Equal(t, DefaultModbusTcpOptions(), ModbusTcpOptions(DefaultModbusRtuOptions()))
	assert.Equal(t, DefaultModbusTcpOptions(), ModbusTcpOptions(DefaultModbusAsciiOptions()))
}
