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
	"encoding/hex"
	"strings"
	"time"

	"github.com/rs/zerolog"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what a KNXnet/IP connection string says about the connection. Ported from plc4j's
// KnxNetIpConfiguration, without its ETS project file (knxproj-file-path, knxproj-password), which this
// driver cannot read.
type Configuration struct {
	// groupAddressNumLevels is how many levels a group address is written with: 3 (main/middle/sub),
	// 2 (main/sub) or 1 (sub).
	groupAddressNumLevels uint8
	// connectionType is the layer the tunnel connection asks the gateway for.
	connectionType driverModel.KnxLayer
	// requestTimeout bounds how long the driver waits for a gateway's reply.
	requestTimeout time.Duration
	// natMode makes the client HPAIs name 0.0.0.0:0 (KNX Standard 3/8/2 §5.2.3).
	natMode bool
	// buildingKey is the key a browse authenticates at a device with, if any.
	buildingKey []byte
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	configuration, err := parseConfiguration(spiOptions.NewOptionReader(zerolog.Nop(), nil))
	if err != nil {
		// The defaults come from knxnetip.options, and TestParseFromOptions_defaults holds them to being valid.
		panic(err)
	}
	return configuration
}

// ParseFromOptions reads the connection options out of a parsed connection string. A value an option
// does not take is refused, and an option nothing reads is reported.
//
// What the options are called, their types, ranges and defaults is declared in knxnetip.options and read
// by the generated ParseKnxnetIpOptions (knxnetip_options.go). What is left here is what the
// specification cannot say: the old spellings this driver took (the TUNNEL_ spelling of connection-type,
// buildingKey for building-key) and the hex of building-key.
func ParseFromOptions(localLog zerolog.Logger, options map[string][]string) (Configuration, error) {
	reader := spiOptions.NewOptionReader(localLog, withLegacySpellings(localLog, options))
	// Deferred, so no return path can skip it.
	defer reader.ReportUnknown("knxnet-ip")
	return parseConfiguration(reader)
}

// configurationOf is the configuration of the given options, or the defaults when they do not parse.
// The driver refuses such options before it makes a connection (ParseFromOptions in GetConnection),
// so the defaults only stand in for a Connection that was made without the driver.
func configurationOf(options map[string][]string) Configuration {
	reader := spiOptions.NewOptionReader(zerolog.Nop(), withLegacySpellings(zerolog.Nop(), options))
	configuration, err := parseConfiguration(reader)
	if err != nil {
		return DefaultConfiguration()
	}
	return configuration
}

// legacyBuildingKey is the camel-case spelling of building-key this driver read before knxnetip.options
// declared the option. plc4j never read it.
const legacyBuildingKey = "buildingKey"

// withLegacySpellings is the options with what this driver also took rewritten to the declared spelling,
// each with a warning that names it: a connection-type written as the layer's own name (TUNNEL_RAW) or with
// spaces around it becomes the declared value (RAW), and buildingKey becomes building-key. plc4j never took
// these spellings, and the options specification has no aliases, so they are kept here: a connection string
// that uses one still means what it meant. When buildingKey and building-key are both given, buildingKey
// wins, as the old spellings of the ads driver do. The caller's map is left as it is.
func withLegacySpellings(localLog zerolog.Logger, options map[string][]string) map[string][]string {
	result, copied := options, false
	copyOnce := func() {
		if copied {
			return
		}
		result, copied = make(map[string][]string, len(options)), true
		for key, value := range options {
			result[key] = value
		}
	}
	if values := options["connection-type"]; len(values) > 0 {
		declared := strings.TrimSpace(values[0])
		if len(declared) > len("TUNNEL_") && strings.EqualFold(declared[:len("TUNNEL_")], "TUNNEL_") {
			declared = declared[len("TUNNEL_"):]
		}
		if declared != values[0] {
			localLog.Warn().Str("option", "connection-type").Str("value", values[0]).Str("use", declared).
				Msg("This spelling of the value is deprecated and will be removed; plc4j does not read it")
			copyOnce()
			result["connection-type"] = append([]string{declared}, values[1:]...)
		}
	}
	if values, ok := options[legacyBuildingKey]; ok {
		copyOnce()
		delete(result, legacyBuildingKey)
		// An empty value never stood for a key: it neither replaces building-key nor earns a warning.
		if len(values) > 0 && values[0] != "" {
			// The key itself is never logged: the option is secret.
			localLog.Warn().Str("option", legacyBuildingKey).Str("use", "building-key").
				Msg("This spelling of the option is deprecated and will be removed")
			result["building-key"] = values
		}
	}
	return result
}

func parseConfiguration(reader *spiOptions.OptionReader) (Configuration, error) {
	// traceEnabled is read where the connection is made, as in every driver.
	reader.Ignore("traceEnabled")
	parsed, err := ParseKnxnetIpOptions(reader)
	if err != nil {
		// The generated parser stops at the value it refuses; the declared options after it were not
		// read, and reporting them as not known on top of the refusal would be wrong. An option plc4go
		// does not have is still reported.
		for _, declaration := range KnxnetIpOptionsDeclarations {
			if declaration.NotHere == "" {
				reader.Ignore(declaration.Name)
			}
		}
		return Configuration{}, err
	}
	configuration := Configuration{
		groupAddressNumLevels: parsed.GroupAddressNumLevels,
		requestTimeout:        parsed.RequestTimeout,
		natMode:               parsed.NatMode,
	}
	switch parsed.ConnectionType {
	case "LINK_LAYER":
		configuration.connectionType = driverModel.KnxLayer_TUNNEL_LINK_LAYER
	case "RAW":
		configuration.connectionType = driverModel.KnxLayer_TUNNEL_RAW
	case "BUSMONITOR":
		configuration.connectionType = driverModel.KnxLayer_TUNNEL_BUSMONITOR
	default:
		// Unreachable as long as knxnetip.options and this switch agree, which
		// TestEveryDeclaredConnectionTypeIsKnown checks.
		return Configuration{}, errors.Errorf("connection-type %s has no tunnel layer", parsed.ConnectionType)
	}
	// building-key is a string in the specification; the key is its hex.
	if parsed.BuildingKey != "" {
		buildingKey, err := hex.DecodeString(parsed.BuildingKey)
		if err != nil {
			// Not wrapped: hex's error quotes the byte it refused, and the key is secret.
			return Configuration{}, errors.New("building-key (or buildingKey) must be written in hex, two digits per byte")
		}
		configuration.buildingKey = buildingKey
	}
	return configuration, nil
}
