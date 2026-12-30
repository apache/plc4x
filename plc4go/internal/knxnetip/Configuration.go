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
	"strconv"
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
	return Configuration{
		groupAddressNumLevels: 3,
		connectionType:        driverModel.KnxLayer_TUNNEL_LINK_LAYER,
		requestTimeout:        defaultRequestTimeout,
	}
}

// ParseFromOptions reads the connection options out of a parsed connection string. A value an option
// does not take is refused, and an option nothing reads is reported.
func ParseFromOptions(localLog zerolog.Logger, options map[string][]string) (Configuration, error) {
	reader := spiOptions.NewOptionReader(localLog, options)
	// Deferred, so no return path can skip it.
	defer reader.ReportUnknown("knxnet-ip")
	return parseConfiguration(reader, options)
}

// configurationOf is the configuration of the given options, or the defaults when they do not parse.
// The driver refuses such options before it makes a connection (ParseFromOptions in GetConnection),
// so the defaults only stand in for a Connection that was made without the driver.
func configurationOf(options map[string][]string) Configuration {
	configuration, err := parseConfiguration(spiOptions.NewOptionReader(zerolog.Nop(), options), options)
	if err != nil {
		return DefaultConfiguration()
	}
	return configuration
}

func parseConfiguration(reader *spiOptions.OptionReader, options map[string][]string) (Configuration, error) {
	// traceEnabled is read where the connection is made, as in every driver.
	reader.Ignore("traceEnabled")
	configuration := DefaultConfiguration()
	if value := reader.Get("group-address-num-levels"); value != "" {
		parsed, err := spiOptions.ParseUnsigned("group-address-num-levels", value, 1, 3)
		if err != nil {
			return Configuration{}, err
		}
		configuration.groupAddressNumLevels = uint8(parsed)
	}
	if value := reader.Get("connection-type"); value != "" {
		switch strings.ToUpper(strings.TrimSpace(value)) {
		case "LINK_LAYER", "TUNNEL_LINK_LAYER":
			configuration.connectionType = driverModel.KnxLayer_TUNNEL_LINK_LAYER
		case "RAW", "TUNNEL_RAW":
			configuration.connectionType = driverModel.KnxLayer_TUNNEL_RAW
		case "BUSMONITOR", "TUNNEL_BUSMONITOR":
			configuration.connectionType = driverModel.KnxLayer_TUNNEL_BUSMONITOR
		default:
			return Configuration{}, errors.Errorf("connection-type must be one of LINK_LAYER, RAW, BUSMONITOR. Was %s", value)
		}
	}
	if value := reader.Get("request-timeout-ms"); value != "" {
		parsed, err := spiOptions.ParseUnsigned("request-timeout-ms", value, 1, 4294967295)
		if err != nil {
			return Configuration{}, err
		}
		configuration.requestTimeout = time.Duration(parsed) * time.Millisecond
	}
	// nat-mode: when given several times, the last value wins.
	reader.Ignore("nat-mode")
	if values := options["nat-mode"]; len(values) > 0 {
		raw := values[len(values)-1]
		parsed, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return Configuration{}, errors.Errorf("nat-mode must be true or false. Was %s", raw)
		}
		configuration.natMode = parsed
	}
	// buildingKey is a spelling only this driver has; see the options specification page.
	reader.Ignore("buildingKey")
	if values := options["buildingKey"]; len(values) > 0 {
		buildingKey, err := hex.DecodeString(values[0])
		if err != nil {
			return Configuration{}, errors.Wrap(err, "buildingKey must be written in hex")
		}
		configuration.buildingKey = buildingKey
	}
	return configuration, nil
}
