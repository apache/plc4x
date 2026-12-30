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

package eip

import (
	"bytes"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFromOptionsDefaults(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, int8(1), configuration.backplane)
	assert.Equal(t, int8(0), configuration.slot)
	assert.True(t, configuration.bigEndian)
	assert.False(t, configuration.forceUnconnectedOperation)
	assert.Equal(t, "", configuration.communicationPath)
	assert.Equal(t, uint16(0), configuration.connectionSerialNumber)
}

func TestParseFromOptionsCamelCase(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"bigEndian":                 {"false"},
		"forceUnconnectedOperation": {"true"},
		"communicationPath":         {"1,4,2,192.168.0.1,1,1"},
		"connectionSerialNumber":    {"4660"},
	})
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
	assert.True(t, configuration.forceUnconnectedOperation)
	assert.Equal(t, "1,4,2,192.168.0.1,1,1", configuration.communicationPath)
	assert.Equal(t, uint16(4660), configuration.connectionSerialNumber)
}

func TestParseFromOptionsKebabCase(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"big-endian":                  {"false"},
		"force-unconnected-operation": {"true"},
		"connection-serial-number":    {"4660"},
	})
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
	assert.True(t, configuration.forceUnconnectedOperation)
	assert.Equal(t, uint16(4660), configuration.connectionSerialNumber)
}

func TestParseFromOptionsAliasPrecedence(t *testing.T) {
	// When both spellings of an aliased option are supplied with conflicting
	// values, getFromOptionsAliases resolves keys in the order given - the
	// camelCase spelling is listed first, so it wins.
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"bigEndian":  {"false"},
		"big-endian": {"true"},
	})
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
}

func TestParseFromOptionsBadBool(t *testing.T) {
	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"bigEndian": {"maybe"},
	})
	require.Error(t, err)
}

// A boolean option is true or false, in any case, and nothing else, as plc4j reads it. strconv.ParseBool
// also took 1, t, 0 and f here, and plc4j reads "1" as false, so the same connection string spoke big-endian
// in one binding and little-endian in the other.
func TestParseFromOptionsBooleansAreTrueOrFalse(t *testing.T) {
	for _, name := range []string{"big-endian", "force-unconnected-operation"} {
		for _, value := range []string{"1", "0", "t", "f", "T", "F", "yes"} {
			_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{name: {value}})
			assert.Error(t, err, "%s=%s", name, value)
		}
	}
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"big-endian":                  {"FALSE"},
		"force-unconnected-operation": {"True"},
	})
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
	assert.True(t, configuration.forceUnconnectedOperation)
}

// request-timeout-ms, as plc4j declares it: 10 s by default, at least 1 ms.
func TestParseFromOptionsRequestTimeout(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, configuration.requestTimeout)

	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"request-timeout-ms": {"2500"}})
	require.NoError(t, err)
	assert.Equal(t, 2500*time.Millisecond, configuration.requestTimeout)

	for _, value := range []string{"0", "-1", "abc", "2147483648"} {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"request-timeout-ms": {value}})
		assert.Error(t, err, value)
	}
}

// A backplane hop whose slot is not a link address (0 to 255) is refused, as plc4j fails such a
// connection (out of range: when it opens a connected session); before, the hop was logged and left out, or the slot wrapped, so the requests went to
// another module than the one named.
func TestParseFromOptionsRefusesABadBackplaneSlotInTheCommunicationPath(t *testing.T) {
	for _, path := range []string{"1,x", "1,256", "1,-1", "1,4,2,192.168.0.1,1,y"} {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"communication-path": {path}})
		assert.Error(t, err, path)
	}
	for _, path := range []string{"1,0", "1,255", "1,+4", "1,4,2,192.168.0.1,1,1",
		// Ignored alike by plc4j and plc4go: an odd number of values, a port other than 1 or 2.
		"1,4,2", "3,1"} {
		configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"communication-path": {path}})
		require.NoError(t, err, path)
		assert.Equal(t, path, configuration.communicationPath)
	}
}

// The eip and logix drivers parse their options with one ParseFromOptions, so eip.options has to
// declare the same options, transport and ports for both.
func TestTheTwoDriversDeclareTheSameOptions(t *testing.T) {
	assert.Equal(t, EipOptionsDeclarations, LogixOptionsDeclarations)
	assert.Equal(t, EipDefaultTransport, LogixDefaultTransport)
	assert.Equal(t, EipDefaultPortOptions(), LogixDefaultPortOptions())
	assert.Equal(t, map[string][]string{"defaultTcpPort": {"44818"}}, EipDefaultPortOptions())
}

func TestTheDefaultsAreValid(t *testing.T) {
	configuration, err := configurationFrom(DefaultEipOptions())
	require.NoError(t, err)
	parsed, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, parsed, configuration)
}

// backplane and slot travel as an int 8; eip.options holds them to that range, as this driver did.
func TestParseFromOptionsBackplaneAndSlotRange(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"backplane": {"-128"}, "slot": {"127"},
	})
	require.NoError(t, err)
	assert.Equal(t, int8(-128), configuration.backplane)
	assert.Equal(t, int8(127), configuration.slot)
	for _, name := range []string{"backplane", "slot"} {
		for _, value := range []string{"128", "-129", "x"} {
			_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{name: {value}})
			assert.Error(t, err, "%s=%s", name, value)
		}
	}
	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"connection-serial-number": {"65536"}})
	assert.Error(t, err)
}

// The camel-case spellings plc4j never read still work, with a warning that names the declared
// spelling, and are not reported as unknown. The caller's options are left as they are.
func TestTheCamelCaseSpellingsAreDeprecated(t *testing.T) {
	var logged bytes.Buffer
	options := map[string][]string{"bigEndian": {"false"}}
	configuration, err := ParseFromOptions(zerolog.New(&logged), options)
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
	assert.Contains(t, logged.String(), "deprecated")
	assert.Contains(t, logged.String(), `"use":"big-endian"`)
	assert.NotContains(t, logged.String(), "not known")
	assert.Equal(t, map[string][]string{"bigEndian": {"false"}}, options)

	// An empty camel-case value leaves the declared spelling in charge, as it did.
	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{
		"bigEndian": {""}, "big-endian": {"false"},
	})
	require.NoError(t, err)
	assert.False(t, configuration.bigEndian)
}
