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

package ads

import (
	"bytes"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// requiredOptions are the options every ADS connection string has to carry.
func requiredOptions() map[string][]string {
	return map[string][]string{
		"source-ams-net-id": {"192.168.23.220.1.1"},
		"source-ams-port":   {"65534"},
		"target-ams-net-id": {"192.168.23.20.1.1"},
		"target-ams-port":   {"851"},
	}
}

func TestParseFromOptions_requestTimeoutDefaultsWhenNotGiven(t *testing.T) {
	configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), requiredOptions())
	require.NoError(t, err)
	assert.Equal(t, DefaultAdsOptions().RequestTimeout, configuration.RequestTimeout)
}

func TestParseFromOptions_requestTimeoutIsTakenFromTheOptions(t *testing.T) {
	for _, key := range []string{"request-timeout-ms", "requestTimeoutMs"} {
		t.Run(key, func(t *testing.T) {
			options := requiredOptions()
			options[key] = []string{"1500"}
			configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
			require.NoError(t, err)
			assert.Equal(t, 1500*time.Millisecond, configuration.RequestTimeout)
		})
	}
}

func TestParseFromOptions_requestTimeoutMustBeAPositiveNumber(t *testing.T) {
	for _, value := range []string{"0", "-1", "abc", "1.5"} {
		t.Run(value, func(t *testing.T) {
			options := requiredOptions()
			options["request-timeout-ms"] = []string{value}
			_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
			assert.Error(t, err)
		})
	}
}

func TestParseFromOptions_tablesAreLoadedWhenNotSaidOtherwise(t *testing.T) {
	configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), requiredOptions())
	require.NoError(t, err)
	assert.False(t, configuration.SkipSymbolAndDataTypeTables)
}

func TestParseFromOptions_loadSymbolAndDataTypeTables(t *testing.T) {
	for _, testCase := range []struct {
		key, value string
		skip       bool
	}{
		{"load-symbol-and-data-type-tables", "false", true},
		{"load-symbol-and-data-type-tables", "true", false},
		{"loadSymbolAndDataTypeTables", "false", true},
	} {
		t.Run(testCase.key+"="+testCase.value, func(t *testing.T) {
			options := requiredOptions()
			options[testCase.key] = []string{testCase.value}
			configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
			require.NoError(t, err)
			assert.Equal(t, testCase.skip, configuration.SkipSymbolAndDataTypeTables)
		})
	}
}

func TestParseFromOptions_loadSymbolAndDataTypeTablesMustBeABoolean(t *testing.T) {
	options := requiredOptions()
	options["load-symbol-and-data-type-tables"] = []string{"maybe"}
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
	assert.Error(t, err)
}

// true or false, in any case, as plc4j reads it. strconv.ParseBool also took 1, t, 0 and f, and
// plc4j reads a 1 as false: load-symbol-and-data-type-tables=0 skipped the tables here and loaded
// them there.
func TestParseFromOptions_loadSymbolAndDataTypeTablesTakesOnlyTrueOrFalse(t *testing.T) {
	for value, skip := range map[string]bool{"TRUE": false, "False": true, "fAlSe": true} {
		options := requiredOptions()
		options["load-symbol-and-data-type-tables"] = []string{value}
		configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
		require.NoError(t, err, value)
		assert.Equal(t, skip, configuration.SkipSymbolAndDataTypeTables, value)
	}
	for _, value := range []string{"1", "0", "t", "f", "yes"} {
		options := requiredOptions()
		options["load-symbol-and-data-type-tables"] = []string{value}
		_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
		assert.Error(t, err, value)
	}
}

// parseLogging parses the options and returns what was logged as well, which is where an
// option nothing read is reported.
func parseLogging(t *testing.T, options map[string][]string) (model.Configuration, string, error) {
	t.Helper()
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), options)
	return configuration, logged.String(), err
}

// A misspelt option is reported, with the option it was probably meant to be, instead of being
// dropped in silence.
func TestParseFromOptions_anUnknownOptionIsReported(t *testing.T) {
	options := requiredOptions()
	options["request-timeout"] = []string{"2000"}

	configuration, logged, err := parseLogging(t, options)

	require.NoError(t, err)
	assert.Equal(t, DefaultAdsOptions().RequestTimeout, configuration.RequestTimeout)
	assert.Contains(t, logged, "request-timeout")
	assert.Contains(t, logged, "not known")
	assert.Contains(t, logged, "request-timeout-ms", "the likely meant option is suggested")
}

// Every option the driver reads, under either spelling, and traceEnabled, which the connection
// reads, are not reported.
func TestParseFromOptions_knownOptionsAreNotReported(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"kebab-case": {
			"source-ams-net-id":                {"192.168.23.220.1.1"},
			"source-ams-port":                  {"65534"},
			"target-ams-net-id":                {"192.168.23.20.1.1"},
			"target-ams-port":                  {"851"},
			"request-timeout-ms":               {"1500"},
			"load-symbol-and-data-type-tables": {"false"},
			"max-data-type-table-depth":        {"10"},
			"traceEnabled":                     {"true"},
		},
		"camelCase": {
			"sourceAmsNetId":              {"192.168.23.220.1.1"},
			"sourceAmsPort":               {"65534"},
			"targetAmsNetId":              {"192.168.23.20.1.1"},
			"targetAmsPort":               {"851"},
			"requestTimeoutMs":            {"1500"},
			"loadSymbolAndDataTypeTables": {"false"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, logged, err := parseLogging(t, options)
			require.NoError(t, err)
			assert.NotContains(t, logged, "not known")
		})
	}
}

// A declared option is not reported as unknown when the parse gives up because a required option is
// missing.
func TestParseFromOptions_aFailedParseStillReadsEveryOption(t *testing.T) {
	_, logged, err := parseLogging(t, map[string][]string{"max-data-type-table-depth": {"10"}})

	assert.Error(t, err)
	assert.NotContains(t, logged, "not known")
}

func TestParseFromOptions_maxDataTypeTableDepth(t *testing.T) {
	configuration, err := ParseFromOptions(testutils.ProduceTestingLogger(t), requiredOptions())
	require.NoError(t, err)
	assert.Equal(t, DefaultAdsOptions().MaxDataTypeTableDepth, configuration.MaxDataTypeTableDepth)

	options := requiredOptions()
	options["max-data-type-table-depth"] = []string{"5"}
	configuration, err = ParseFromOptions(testutils.ProduceTestingLogger(t), options)
	require.NoError(t, err)
	assert.Equal(t, uint16(5), configuration.MaxDataTypeTableDepth)

	for _, value := range []string{"0", "-1", "abc", "70000"} {
		t.Run(value, func(t *testing.T) {
			options := requiredOptions()
			options["max-data-type-table-depth"] = []string{value}
			_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
			assert.Error(t, err)
		})
	}
}

// A net id that is not six octets is an error. One with fewer octets used to index past the end
// of the split and panic.
func TestParseFromOptions_aMalformedNetIdIsAnError(t *testing.T) {
	for _, netId := range []string{"192.168.23.20", "192.168.23.20.1.1.1", "192.168.23.20.1.x", "192.168.23.256.1.1", ""} {
		for _, key := range []string{"source-ams-net-id", "target-ams-net-id"} {
			t.Run(key+"="+netId, func(t *testing.T) {
				options := requiredOptions()
				options[key] = []string{netId}
				assert.NotPanics(t, func() {
					_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
					assert.Error(t, err)
				})
			})
		}
	}
}

func TestParseFromOptions_everyMissingRequiredOptionIsNamed(t *testing.T) {
	options := requiredOptions()
	delete(options, "source-ams-net-id")
	delete(options, "target-ams-port")
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source-ams-net-id, target-ams-port")
}

func TestParseFromOptions_errorsNameTheDocumentedOption(t *testing.T) {
	for _, testCase := range []struct{ key, value, named string }{
		{"sourceAmsPort", "65536", "source-ams-port"},
		{"targetAmsNetId", "1.2.3", "target-ams-net-id"},
		{"requestTimeoutMs", "soon", "request-timeout-ms"},
		{"loadSymbolAndDataTypeTables", "maybe", "load-symbol-and-data-type-tables"},
	} {
		t.Run(testCase.key, func(t *testing.T) {
			options := requiredOptions()
			options[testCase.key] = []string{testCase.value}
			_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), options)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.named)
		})
	}
}

// The defaults of ads.options are plc4j's, and the configuration they give is what a connection
// string with only the required options gives.
func TestTheDefaultsAreThoseOfTheSpecification(t *testing.T) {
	defaults := DefaultAdsOptions()
	assert.Equal(t, 4*time.Second, defaults.RequestTimeout)
	assert.Equal(t, uint16(20), defaults.MaxDataTypeTableDepth)
	assert.True(t, defaults.LoadSymbolAndDataTypeTables)
	assert.Equal(t, "tcp", AdsDefaultTransport)
	assert.Equal(t, map[string][]string{"defaultTcpPort": {"48898"}}, AdsDefaultPortOptions())

	configuration, err := ParseFromOptions(zerolog.Nop(), requiredOptions())
	require.NoError(t, err)
	assert.Equal(t, defaults.RequestTimeout, configuration.RequestTimeout)
	assert.Equal(t, defaults.MaxDataTypeTableDepth, configuration.MaxDataTypeTableDepth)
	assert.False(t, configuration.SkipSymbolAndDataTypeTables)
	assert.Equal(t, uint16(851), configuration.TargetAmsPort)
	assert.Equal(t, uint16(65534), configuration.SourceAmsPort)
	assert.Equal(t, readWriteModel.NewAmsNetId(192, 168, 23, 20, 1, 1), configuration.TargetAmsNetId)
	assert.Equal(t, readWriteModel.NewAmsNetId(192, 168, 23, 220, 1, 1), configuration.SourceAmsNetId)
}

// request-timeout-ms is an int of milliseconds in ads.options, as in plc4j: up to 2147483647 (about
// 25 days). This driver took up to 4294967295 before.
func TestParseFromOptions_requestTimeoutEndsAtTheLargestInt(t *testing.T) {
	options := requiredOptions()
	options["request-timeout-ms"] = []string{"2147483647"}
	configuration, err := ParseFromOptions(zerolog.Nop(), options)
	require.NoError(t, err)
	assert.Equal(t, 2147483647*time.Millisecond, configuration.RequestTimeout)

	options["request-timeout-ms"] = []string{"2147483648"}
	_, err = ParseFromOptions(zerolog.Nop(), options)
	assert.Error(t, err)
}

// The camel-case spellings plc4j never read still work, the camel-case one winning over the declared
// one as before, with a warning that names the declared spelling, and are not reported as unknown. The
// caller's options are left as they are.
func TestParseFromOptions_theCamelCaseSpellingsAreDeprecated(t *testing.T) {
	options := requiredOptions()
	options["requestTimeoutMs"] = []string{"1500"}
	options["request-timeout-ms"] = []string{"2500"}
	configuration, logged, err := parseLogging(t, options)
	require.NoError(t, err)
	assert.Equal(t, 1500*time.Millisecond, configuration.RequestTimeout)
	assert.Contains(t, logged, "deprecated")
	assert.Contains(t, logged, `"use":"request-timeout-ms"`)
	assert.NotContains(t, logged, "not known")
	assert.Equal(t, []string{"2500"}, options["request-timeout-ms"])

	// An empty camel-case value leaves the declared spelling in charge, as it did.
	options = requiredOptions()
	options["loadSymbolAndDataTypeTables"] = []string{""}
	options["load-symbol-and-data-type-tables"] = []string{"false"}
	configuration, logged, err = parseLogging(t, options)
	require.NoError(t, err)
	assert.True(t, configuration.SkipSymbolAndDataTypeTables)
	assert.NotContains(t, logged, "deprecated")
}

// A missing required option is named by its declared name also when only its camel-case spelling
// was meant, and the camel-case spelling fills it.
func TestParseFromOptions_aRequiredOptionCanComeUnderItsCamelCaseSpelling(t *testing.T) {
	options := requiredOptions()
	options["targetAmsPort"] = options["target-ams-port"]
	delete(options, "target-ams-port")
	configuration, err := ParseFromOptions(zerolog.Nop(), options)
	require.NoError(t, err)
	assert.Equal(t, uint16(851), configuration.TargetAmsPort)
}
