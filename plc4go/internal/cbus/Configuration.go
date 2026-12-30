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

package cbus

import (
	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

//go:generate go tool plc4xGenerator -type=Configuration
type Configuration struct {
	Srchk    bool
	Exstat   bool
	Pun      bool
	LocalSal bool
	Pcn      bool
	Idmon    bool
	Monitor  bool
	Smart    bool
	XonXoff  bool
	Connect  bool

	MonitoredApplication1 byte
	MonitoredApplication2 byte
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in c-bus.options and read by
// the generated ParseCBusOptions (cbus_options.go); only the names and values written there are taken.
func ParseFromOptions(log zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(log, options)
	// traceEnabled is read where the connection is made, as in every driver.
	reader.Ignore("traceEnabled")
	defer reader.ReportUnknown("c-bus")

	parsed, err := ParseCBusOptions(reader)
	if err != nil {
		// The generated parser stops at the value it refuses; the declared options after it were not
		// read, and reporting them as not known on top of the refusal would be wrong. An option plc4go
		// does not have is still reported.
		for _, declaration := range CBusOptionsDeclarations {
			if declaration.NotHere == "" {
				reader.Ignore(declaration.Name)
			}
		}
		return Configuration{}, err
	}
	return Configuration{
		Srchk:                 parsed.Srchk,
		Exstat:                parsed.Exstat,
		Pun:                   parsed.Pun,
		LocalSal:              parsed.LocalSal,
		Pcn:                   parsed.Pcn,
		Idmon:                 parsed.Idmon,
		Monitor:               parsed.Monitor,
		Smart:                 parsed.Smart,
		XonXoff:               parsed.XonXoff,
		Connect:               parsed.Connect,
		MonitoredApplication1: parsed.MonitoredApplication1,
		MonitoredApplication2: parsed.MonitoredApplication2,
	}, nil
}
