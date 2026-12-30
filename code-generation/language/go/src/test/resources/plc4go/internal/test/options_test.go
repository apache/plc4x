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

package test

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// The options generated from the test protocol's test.options (test_options.go), which uses every
// part of the options format, used the way a driver uses them: through an OptionReader.

func parse(t *testing.T, options map[string][]string) (TestDeviceOptions, error, string) {
	t.Helper()
	var logged bytes.Buffer
	reader := spiOptions.NewOptionReader(zerolog.New(&logged), options)
	parsed, err := ParseTestDeviceOptions(reader)
	reader.ReportUnknown("test-device")
	return parsed, err, logged.String()
}

func TestTheDefaults(t *testing.T) {
	parsed, err, _ := parse(t, map[string][]string{"host": {"plc"}})
	require.NoError(t, err)

	expected := DefaultTestDeviceOptions()
	expected.Host = "plc"
	assert.Equal(t, expected, parsed)
	assert.Equal(t, 2*time.Second, parsed.RequestTimeout)
	assert.Equal(t, uint8(1), parsed.Unit)
	assert.Equal(t, int32(-5), parsed.Offset)
	assert.Equal(t, int64(10_000_000_000), parsed.Counter)
	assert.Equal(t, 1.5, parsed.Scale)
	assert.Equal(t, 3_000_000_000.0, parsed.Limit)
	assert.True(t, parsed.Enabled)
	assert.Empty(t, parsed.Name)
	assert.Empty(t, parsed.Password)
	assert.Empty(t, parsed.KeyFile)
	assert.Equal(t, "low", parsed.Level)
	// 'in plc4go default' gives Go its own default; the shared one is SAFE.
	assert.Equal(t, TestMode_FAST, parsed.Mode)
	// 'in plc4j default' changes Java only.
	assert.Equal(t, uint8(3), parsed.Retries)
	assert.False(t, parsed.GoOnly)
}

// The Go type of each option follows its type and range.
func TestTheFieldTypes(t *testing.T) {
	fields := reflect.TypeOf(TestDeviceOptions{})
	for name, expected := range map[string]reflect.Type{
		"RequestTimeout": reflect.TypeOf(time.Duration(0)),
		"Unit":           reflect.TypeOf(uint8(0)),
		"Offset":         reflect.TypeOf(int32(0)),
		"Counter":        reflect.TypeOf(int64(0)),
		"Scale":          reflect.TypeOf(float64(0)),
		"Enabled":        reflect.TypeOf(false),
		"KeyFile":        reflect.TypeOf(""),
		"Mode":           reflect.TypeOf(TestMode("")),
		"Retries":        reflect.TypeOf(uint8(0)),
	} {
		field, ok := fields.FieldByName(name)
		require.True(t, ok, name)
		assert.Equal(t, expected, field.Type, name)
	}
	baudRate, ok := reflect.TypeOf(TestSerialOptions{}).FieldByName("BaudRate")
	require.True(t, ok)
	assert.Equal(t, reflect.TypeOf(uint32(0)), baudRate.Type, "range '1..' of an int")
	// Options plc4go does not have are not generated.
	for _, name := range []string{"JavaOnly", "Legacy"} {
		_, ok := fields.FieldByName(name)
		assert.False(t, ok, name)
	}
}

func TestReadsEveryType(t *testing.T) {
	parsed, err, _ := parse(t, map[string][]string{
		"host": {"plc"}, "request-timeout-ms": {"250"}, "unit": {"200"}, "offset": {"-42"},
		"counter": {"12345678901"}, "scale": {"-0.25"}, "enabled": {"FALSE"}, "name": {"line-1"},
		"password": {"hunter2"}, "key-file": {"/etc/key.pem"}, "level": {"MID"}, "mode": {"DEBUG"},
		"retries": {"0"}, "go-only": {"true"},
	})
	require.NoError(t, err)

	assert.Equal(t, 250*time.Millisecond, parsed.RequestTimeout)
	assert.Equal(t, uint8(200), parsed.Unit)
	assert.Equal(t, int32(-42), parsed.Offset)
	assert.Equal(t, int64(12_345_678_901), parsed.Counter)
	assert.Equal(t, -0.25, parsed.Scale)
	assert.False(t, parsed.Enabled)
	assert.Equal(t, "line-1", parsed.Name)
	assert.Equal(t, "hunter2", parsed.Password)
	assert.Equal(t, "/etc/key.pem", parsed.KeyFile)
	assert.Equal(t, "mid", parsed.Level, "'in plc4go values' adds mid; compared without regard to case")
	assert.Equal(t, TestMode_DEBUG, parsed.Mode, "'in plc4go values' adds DEBUG for Go")
	assert.Equal(t, uint8(0), parsed.Retries)
	assert.True(t, parsed.GoOnly)
}

func TestRefusesAMissingRequiredOption(t *testing.T) {
	_, err, _ := parse(t, map[string][]string{"unit": {"2"}})
	assert.EqualError(t, err, "host is required")
}

func TestRefusesWhatTheSpecificationDoesNotAllow(t *testing.T) {
	for option, value := range map[string]string{
		"request-timeout-ms": "0",
		"unit":               "256",
		"offset":             "101",
		"counter":            "x",
		"scale":              "1e5",
		"enabled":            "yes",
		"level":              "medium",
		"limit":              "1e10",
		"mode":               "debug",
		"retries":            "11",
	} {
		t.Run(option, func(t *testing.T) {
			_, err, _ := parse(t, map[string][]string{"host": {"plc"}, option: {value}})
			assert.ErrorContains(t, err, option, "%s=%s", option, value)
		})
	}
}

// An option plc4go does not have is not read, so the reader reports it like any unknown name.
func TestAnOptionPlc4goDoesNotHaveIsReported(t *testing.T) {
	_, err, logged := parse(t, map[string][]string{"host": {"plc"}, "legacy": {"x"}, "java-only": {"1"}})
	require.NoError(t, err)
	assert.Contains(t, logged, "legacy")
	assert.Contains(t, logged, "java-only")
}

func TestNeverShowsASecret(t *testing.T) {
	parsed, err, _ := parse(t, map[string][]string{"host": {"plc"}, "password": {"hunter2"}})
	require.NoError(t, err)

	// %#v and encoding/json do not call String(): log the options with %v or String().
	for _, shown := range []string{parsed.String(), fmt.Sprintf("%v", parsed), fmt.Sprintf("%+v", parsed), fmt.Sprint(&parsed)} {
		assert.NotContains(t, shown, "hunter2")
		assert.Contains(t, shown, "Password: <redacted>")
		assert.Contains(t, shown, "Host: plc")
	}
	assert.True(t, strings.HasPrefix(parsed.String(), "TestDeviceOptions{RequestTimeout: 2s, Unit: 1, Offset: -5, "), parsed.String())
}

func TestTheDeclarations(t *testing.T) {
	declarations := map[string]spiOptions.Declaration{}
	for _, declaration := range TestDeviceOptionsDeclarations {
		declarations[declaration.Name] = declaration
	}
	assert.Len(t, declarations, 17, "every option, also the ones plc4go does not read")
	assert.Equal(t, spiOptions.Declaration{Name: "password", Type: "string", Secret: true}, declarations["password"])
	assert.Equal(t, spiOptions.Declaration{Name: "host", Type: "string", Required: true}, declarations["host"])
	assert.Equal(t, "FAST", declarations["mode"].Default, "the default plc4go uses")
	assert.Equal(t, "3", declarations["retries"].Default)
	assert.Equal(t, "plc4go never had it", declarations["legacy"].NotHere)
	assert.Equal(t, "only the Java runtime needs it", declarations["java-only"].NotHere)
	assert.Empty(t, declarations["go-only"].NotHere)
}

func TestTheEnum(t *testing.T) {
	assert.Equal(t, []TestMode{TestMode_FAST, TestMode_SAFE, TestMode_DEBUG}, TestModeValues)
}

func TestTheTransports(t *testing.T) {
	assert.Equal(t, "tcp", TestDeviceDefaultTransport)
	// udp is not-in plc4go and tls only plc4j, so only tcp gets a port here.
	assert.Equal(t, map[string][]string{"defaultTcpPort": {"1234"}}, TestDeviceDefaultPortOptions())
	// test-serial gives plc4go a default transport of its own ('in plc4go default-transport udp').
	assert.Equal(t, "udp", TestSerialDefaultTransport)
	assert.Equal(t, map[string][]string{"defaultUdpPort": {"1235"}}, TestSerialDefaultPortOptions())
}

func TestAnExtendingDriver(t *testing.T) {
	var logged bytes.Buffer
	reader := spiOptions.NewOptionReader(zerolog.New(&logged), map[string][]string{"host": {"plc"}, "baud-rate": {"19200"}})
	parsed, err := ParseTestSerialOptions(reader)
	require.NoError(t, err)
	assert.Equal(t, "plc", parsed.Host)
	assert.Equal(t, 2*time.Second, parsed.RequestTimeout)
	assert.Equal(t, uint32(19200), parsed.BaudRate)
	assert.Equal(t, uint32(9600), DefaultTestSerialOptions().BaudRate)
	assert.Len(t, TestSerialOptionsDeclarations, len(TestDeviceOptionsDeclarations)+1)
}
