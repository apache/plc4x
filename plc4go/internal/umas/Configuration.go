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

package umas

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what a umas connection string can say about the connection. browser-generate-array-nodes
// is declared not-in plc4go in umas.options: plc4go's browser never generates a node per array element, so
// there is nothing for it to switch off.
type Configuration struct {
	// unitIdentifier is the Modbus unit/slave address every ADU carries. UMAS PLCs answer on 0.
	unitIdentifier uint8
	// requestTimeout bounds every single request/response exchange.
	requestTimeout time.Duration
	// maxFrameSize is the frame size the driver assumes until the PLC reports its own limit in the
	// InitComms response. It only matters for the echo request of the handshake, whose payload is
	// sized from it.
	maxFrameSize uint16
}

// minMaxFrameSize is the smallest frame size the echo request of the handshake can be built from: it
// sends maxFrameSize - 3 bytes of payload. umas.options declares it as the lower end of max-frame-size;
// the session also ignores a smaller size reported by the PLC.
const minMaxFrameSize = uint16(4)

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	return configurationFrom(DefaultUmasOptions())
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in umas.options and read
// by the generated ParseUmasOptions (umas_options.go).
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	defer reader.ReportUnknown("umas")

	parsed, err := ParseUmasOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed UmasOptions) Configuration {
	return Configuration{
		unitIdentifier: parsed.UnitIdentifier,
		requestTimeout: parsed.RequestTimeout,
		maxFrameSize:   parsed.MaxFrameSize,
	}
}

func (c Configuration) String() string {
	return fmt.Sprintf("umas.Configuration{unitIdentifier: %d, requestTimeout: %s, maxFrameSize: %d}",
		c.unitIdentifier, c.requestTimeout, c.maxFrameSize)
}
