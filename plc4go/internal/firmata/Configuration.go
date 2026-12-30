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

package firmata

import (
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what a firmata connection string can say about the connection.
type Configuration struct {
	// requestTimeout bounds how long the connect handshake waits for the board to answer the
	// system-reset with its report-firmware message. Firmata has no other request/response
	// interaction - writes are unacknowledged and subscriptions are push - so this is the only
	// place a timeout applies.
	requestTimeout time.Duration
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	return configurationFrom(DefaultFirmataOptions())
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in firmata.options and
// read by the generated ParseFirmataOptions (firmata_options.go).
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	defer reader.ReportUnknown("firmata")

	parsed, err := ParseFirmataOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed FirmataOptions) Configuration {
	return Configuration{
		requestTimeout: parsed.RequestTimeout,
	}
}
