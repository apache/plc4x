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

package slmp

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what an slmp connection string can say about the connection.
type Configuration struct {
	// monitoringTimer is the SLMP monitoring timer written into every 3E request frame. Zero means
	// "wait infinitely" as far as the device is concerned; the client-side bound is requestTimeout.
	// It is an unsigned 16-bit field on the wire, which is why it is typed as one here - plc4j
	// carries it as an int and has to range-check it by hand in SlmpConnection.validateConfiguration.
	monitoringTimer uint16
	// requestTimeout bounds every single read and write.
	requestTimeout time.Duration
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	return configurationFrom(DefaultSlmpOptions())
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in slmp.options and read
// by the generated ParseSlmpOptions (slmp_options.go): monitoring-timer is refused outside 0..65535
// (the unsigned 16-bit field of the 3E frame) and request-timeout-ms below 1 ms. plc4j defers both
// checks to SlmpConnection.validateConfiguration, as its generated configuration does not enforce
// ranges yet.
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	defer reader.ReportUnknown("slmp")

	parsed, err := ParseSlmpOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed SlmpOptions) Configuration {
	return Configuration{
		monitoringTimer: parsed.MonitoringTimer,
		requestTimeout:  parsed.RequestTimeout,
	}
}

func (c Configuration) String() string {
	return fmt.Sprintf("slmp.Configuration{monitoringTimer: 0x%04X, requestTimeout: %s}", c.monitoringTimer, c.requestTimeout)
}
