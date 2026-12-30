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

package knxnetip

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/udp"
)

func TestParseFromOptions_defaults(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, DefaultConfiguration(), configuration)
	assert.Equal(t, uint8(3), configuration.groupAddressNumLevels)
	assert.Equal(t, driverModel.KnxLayer_TUNNEL_LINK_LAYER, configuration.connectionType)
	assert.Equal(t, 10*time.Second, configuration.requestTimeout)
	assert.False(t, configuration.natMode)
	assert.Nil(t, configuration.buildingKey)
}

func TestParseFromOptions_everyOption(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"group-address-num-levels": {"2"},
		"connection-type":          {"busmonitor"},
		"request-timeout-ms":       {"2500"},
		"nat-mode":                 {"true"},
		"building-key":             {"0a0b0c0d"},
	})
	require.NoError(t, err)
	assert.Equal(t, uint8(2), configuration.groupAddressNumLevels)
	assert.Equal(t, driverModel.KnxLayer_TUNNEL_BUSMONITOR, configuration.connectionType)
	assert.Equal(t, 2500*time.Millisecond, configuration.requestTimeout)
	assert.True(t, configuration.natMode)
	assert.Equal(t, []byte{0x0a, 0x0b, 0x0c, 0x0d}, configuration.buildingKey)
}

// A value an option does not take used to be logged (or not even that) and replaced by the default,
// so the connection ran with a setting nobody asked for. plc4j refuses all of these.
func TestParseFromOptions_refusesWhatAnOptionDoesNotTake(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"group-address-num-levels not a number": {"group-address-num-levels": {"three"}},
		"group-address-num-levels 0":            {"group-address-num-levels": {"0"}},
		"group-address-num-levels 4":            {"group-address-num-levels": {"4"}},
		"connection-type unknown":               {"connection-type": {"nonsense"}},
		"request-timeout-ms not a number":       {"request-timeout-ms": {"soon"}},
		"request-timeout-ms 0":                  {"request-timeout-ms": {"0"}},
		"nat-mode not a boolean":                {"nat-mode": {"maybe"}},
		"nat-mode 1":                            {"nat-mode": {"1"}},
		"nat-mode t":                            {"nat-mode": {"t"}},
		"building-key not hex":                  {"building-key": {"secret"}},
		"building-key odd length":               {"building-key": {"0a0"}},
		"buildingKey not hex":                   {"buildingKey": {"secret"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFromOptions(zerolog.Nop(), options)
			require.Error(t, err)
			for key := range options {
				assert.Contains(t, err.Error(), key)
			}
		})
	}
}

func TestParseFromOptions_reportsAnOptionNothingReads(t *testing.T) {
	var logged bytes.Buffer
	_, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"knxproj-file-path": {"/tmp/x.knxproj"},
		"traceEnabled":      {"true"},
		"building-key":      {"0a0b0c0d"},
	})
	require.NoError(t, err)
	assert.Contains(t, logged.String(), "knxproj-file-path")
	assert.NotContains(t, logged.String(), "traceEnabled")
	assert.NotContains(t, logged.String(), "building-key")
}

// The driver refuses a connection string with a bad option before it opens anything.
func TestDriver_GetConnection_refusesABadOption(t *testing.T) {
	driver := NewDriver()
	transportUrl := url.URL{Scheme: "udp", Host: "127.0.0.1:3671"}
	_, err := driver.GetConnection(context.Background(), transportUrl,
		map[string]transports.Transport{"udp": udp.NewTransport()},
		map[string][]string{"request-timeout-ms": {"soon"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "request-timeout-ms")
}

// Every value knxnetip.options declares for connection-type has a tunnel layer, so the generated parse
// never hands parseConfiguration one it cannot map. The declared values are taken from the generated
// parser's refusal, which lists them.
func TestEveryDeclaredConnectionTypeIsKnown(t *testing.T) {
	_, err := ParseKnxnetIpOptions(spiOptions.NewOptionReader(zerolog.Nop(), map[string][]string{"connection-type": {"?"}}))
	require.Error(t, err)
	_, list, found := strings.Cut(err.Error(), "must be one of ")
	require.True(t, found, err.Error())
	list, _, _ = strings.Cut(list, ". Was ")
	declared := strings.Split(list, ", ")
	assert.Len(t, declared, 3, "a new value needs a tunnel layer in parseConfiguration")
	for _, value := range declared {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"connection-type": {value}})
		assert.NoError(t, err, value)
	}
}

// Declared options that come after a refused one, building-key among them, are not reported as unknown on
// top of the refusal.
func TestParseFromOptions_aRefusedValueDoesNotMakeBuildingKeyUnknown(t *testing.T) {
	var logged bytes.Buffer
	_, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"group-address-num-levels": {"7"},
		"building-key":             {"0a0b0c0d"},
		"buildingKey":              {"0a0b0c0d"},
		"traceEnabled":             {"true"},
	})
	require.Error(t, err)
	assert.NotContains(t, logged.String(), "not known")
	assert.NotContains(t, logged.String(), "traceEnabled")
}

// An empty buildingKey stood for no key; it does not hide a building-key given with it.
func TestParseFromOptions_anEmptyLegacyBuildingKeyDoesNotHideTheNewOne(t *testing.T) {
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"buildingKey":  {""},
		"building-key": {"0a0b"},
	})
	require.NoError(t, err)
	assert.Equal(t, []byte{0x0a, 0x0b}, configuration.buildingKey)
	assert.NotContains(t, logged.String(), "deprecated")
	assert.NotContains(t, logged.String(), "not known")
}

// An option plc4go does not have is reported after a refused value too.
func TestParseFromOptions_aRefusedValueStillReportsAnOptionPlc4goDoesNotHave(t *testing.T) {
	var logged bytes.Buffer
	_, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"group-address-num-levels": {"7"},
		"knxproj-file-path":        {"/tmp/x.knxproj"},
	})
	require.Error(t, err)
	assert.Contains(t, logged.String(), "knxproj-file-path")
}

// buildingKey is the spelling plc4go read before knxnetip.options declared building-key. It still works,
// with a warning that names building-key and does not show the key.
func TestParseFromOptions_legacyBuildingKeySpelling(t *testing.T) {
	var logged bytes.Buffer
	options := map[string][]string{"buildingKey": {"0a0b0c0d"}}
	configuration, err := ParseFromOptions(zerolog.New(&logged), options)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x0a, 0x0b, 0x0c, 0x0d}, configuration.buildingKey)
	assert.Contains(t, logged.String(), "deprecated")
	assert.Contains(t, logged.String(), "building-key")
	assert.NotContains(t, logged.String(), "not known")
	assert.NotContains(t, logged.String(), "0a0b0c0d")
	assert.Equal(t, map[string][]string{"buildingKey": {"0a0b0c0d"}}, options, "the caller's map is left as it is")
}

// When both spellings are given, buildingKey wins, as the old spellings of the ads driver do.
func TestParseFromOptions_legacyBuildingKeyWinsWhenBothAreGiven(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"buildingKey":  {"0a0b"},
		"building-key": {"0c0d"},
	})
	require.NoError(t, err)
	assert.Equal(t, []byte{0x0a, 0x0b}, configuration.buildingKey)
}

// A key that is not hex is refused without quoting it: the option is secret.
func TestParseFromOptions_aBadBuildingKeyIsNotQuoted(t *testing.T) {
	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"building-key": {"zz-secret"}})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "z")
	assert.NotContains(t, err.Error(), "secret")
}

// The layer's own name and spaces around the value were accepted before the options were generated;
// they still are, with a warning that names the declared value.
func TestParseFromOptions_legacyConnectionTypeSpelling(t *testing.T) {
	for value, want := range map[string]driverModel.KnxLayer{
		"TUNNEL_RAW":        driverModel.KnxLayer_TUNNEL_RAW,
		"tunnel_busmonitor": driverModel.KnxLayer_TUNNEL_BUSMONITOR,
		" LINK_LAYER ":      driverModel.KnxLayer_TUNNEL_LINK_LAYER,
	} {
		t.Run(value, func(t *testing.T) {
			var logged bytes.Buffer
			options := map[string][]string{"connection-type": {value}}
			configuration, err := ParseFromOptions(zerolog.New(&logged), options)
			require.NoError(t, err)
			assert.Equal(t, want, configuration.connectionType)
			assert.Contains(t, logged.String(), "deprecated")
			assert.Equal(t, []string{value}, options["connection-type"], "the caller's map is left as it is")
		})
	}
}

// request-timeout-ms is an int in the specification, as in plc4j: up to 2^31-1 ms.
func TestParseFromOptions_requestTimeoutEndsAtTheLargestInt(t *testing.T) {
	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"request-timeout-ms": {"2147483647"}})
	require.NoError(t, err)
	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"request-timeout-ms": {"2147483648"}})
	require.Error(t, err)
}

// The driver takes its default transport and port from knxnetip.options.
func TestDriver_defaultTransportAndPort(t *testing.T) {
	assert.Equal(t, "udp", KnxnetIpDefaultTransport)
	assert.Equal(t, map[string][]string{"defaultUdpPort": {"3671"}}, KnxnetIpDefaultPortOptions())
	assert.Equal(t, KnxnetIpDefaultTransport, NewDriver().GetDefaultTransport())
}
