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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	assert.Equal(t, DefaultRequestTimeout, configuration.RequestTimeout)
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
