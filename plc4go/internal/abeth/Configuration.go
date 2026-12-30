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

package abeth

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what an ab-eth connection string can say about the connection.
type Configuration struct {
	// station is the DF1 destination address every request is addressed to. It ends up in the
	// destinationAddress field of the DF1 request message.
	station uint8
	// requestTimeout bounds the connect handshake and every single read.
	requestTimeout time.Duration
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	return configurationFrom(DefaultAbEthOptions())
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in ab-eth.options and
// read by the generated ParseAbEthOptions (abeth_options.go): station is the single byte of the DF1
// destination address, request-timeout-ms at least 1 ms.
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	defer reader.ReportUnknown("ab-eth")

	parsed, err := ParseAbEthOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed AbEthOptions) Configuration {
	return Configuration{
		station:        parsed.Station,
		requestTimeout: parsed.RequestTimeout,
	}
}

func (c Configuration) String() string {
	return fmt.Sprintf("abeth.Configuration{station: %d, requestTimeout: %s}", c.station, c.requestTimeout)
}
