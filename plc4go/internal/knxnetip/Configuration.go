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
	configuration, err := parseConfiguration(spiOptions.NewOptionReader(zerolog.Nop(), nil), nil)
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
// specification cannot say: the TUNNEL_ spelling of connection-type, and buildingKey.
func ParseFromOptions(localLog zerolog.Logger, options map[string][]string) (Configuration, error) {
	reader := spiOptions.NewOptionReader(localLog, withLegacyConnectionType(localLog, options))
	// Deferred, so no return path can skip it.
	defer reader.ReportUnknown("knxnet-ip")
	return parseConfiguration(reader, options)
}

// configurationOf is the configuration of the given options, or the defaults when they do not parse.
// The driver refuses such options before it makes a connection (ParseFromOptions in GetConnection),
// so the defaults only stand in for a Connection that was made without the driver.
func configurationOf(options map[string][]string) Configuration {
	reader := spiOptions.NewOptionReader(zerolog.Nop(), withLegacyConnectionType(zerolog.Nop(), options))
	configuration, err := parseConfiguration(reader, options)
	if err != nil {
		return DefaultConfiguration()
	}
	return configuration
}

// withLegacyConnectionType is the options with a connection-type written as this driver also took it,
// the layer's own name (TUNNEL_RAW) or with spaces around it, rewritten to the declared value (RAW).
// plc4j never took these spellings, and the options specification has no aliases, so they are kept
// here: a connection string that uses one still means what it meant, with a warning that names the
// declared spelling. The caller's map is left as it is.
func withLegacyConnectionType(localLog zerolog.Logger, options map[string][]string) map[string][]string {
	values := options["connection-type"]
	if len(values) == 0 {
		return options
	}
	declared := strings.TrimSpace(values[0])
	if len(declared) > len("TUNNEL_") && strings.EqualFold(declared[:len("TUNNEL_")], "TUNNEL_") {
		declared = declared[len("TUNNEL_"):]
	}
	if declared == values[0] {
		return options
	}
	localLog.Warn().Str("option", "connection-type").Str("value", values[0]).Str("use", declared).
		Msg("This spelling of the value is deprecated and will be removed; plc4j does not read it")
	result := make(map[string][]string, len(options))
	for key, value := range options {
		result[key] = value
	}
	result["connection-type"] = append([]string{declared}, values[1:]...)
	return result
}

func parseConfiguration(reader *spiOptions.OptionReader, options map[string][]string) (Configuration, error) {
	// traceEnabled is read where the connection is made, as in every driver. buildingKey is read below,
	// after the declared options; ignored first, so a bad value of a declared option does not get it
	// reported as unknown.
	reader.Ignore("traceEnabled", "buildingKey")
	parsed, err := ParseKnxnetIpOptions(reader)
	if err != nil {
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
	// buildingKey is a spelling only this driver has, which the options specification cannot declare
	// (its names are lower case, words separated by '-'); it is read here until it is renamed.
	if values := options["buildingKey"]; len(values) > 0 {
		buildingKey, err := hex.DecodeString(values[0])
		if err != nil {
			return Configuration{}, errors.Wrap(err, "buildingKey must be written in hex")
		}
		configuration.buildingKey = buildingKey
	}
	return configuration, nil
}
