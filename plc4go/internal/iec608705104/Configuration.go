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

package iec608705104

import (
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what an IEC 60870-5-104 connection string can say about the connection as a
// whole, declared in iec-60870-5-104.options: request-timeout-ms and ack-threshold.
type Configuration struct {
	// requestTimeout bounds how long each of the two handshake round trips waits for its
	// confirmation.
	requestTimeout time.Duration
	// ackThreshold is how many I-format frames may go unacknowledged before an S-format
	// acknowledgement is sent ('w' in the standard).
	ackThreshold uint16
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	return configurationFrom(DefaultIec608705104Options())
}

// ParseFromOptions reads the connection options out of a parsed connection string and reports the ones
// nothing read.
//
// What the options are called, their types, ranges and defaults is declared in
// iec-60870-5-104.options and read by the generated ParseIec608705104Options
// (iec608705104_options.go).
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	// The connection reads traceEnabled.
	reader.Ignore("traceEnabled")
	defer reader.ReportUnknown("iec-60870-5-104")
	parsed, err := ParseIec608705104Options(reader)
	if err != nil {
		// The generated parser stops at the value it refuses; the declared options after it were not
		// read, and reporting them as not known on top of the refusal would be wrong.
		for _, declaration := range Iec608705104OptionsDeclarations {
			if declaration.NotHere == "" {
				reader.Ignore(declaration.Name)
			}
		}
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed Iec608705104Options) Configuration {
	return Configuration{
		requestTimeout: parsed.RequestTimeout,
		ackThreshold:   parsed.AckThreshold,
	}
}
