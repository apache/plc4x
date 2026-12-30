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

package eip

import (
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

type Configuration struct {
	backplane                 int8
	slot                      int8
	bigEndian                 bool
	forceUnconnectedOperation bool
	communicationPath         string
	connectionSerialNumber    uint16 // 0 = pick a random one per connection (test support option)
	// requestTimeout bounds each read and write request, and five of it the connect handshake.
	requestTimeout time.Duration
}

// legacyOptionNames are the camel-case spellings this driver read beside the names plc4j declares, by the
// declared name. plc4j never read them, and the options specification has no aliases, so they are kept here:
// a connection string that uses one still means what it meant, with a warning that names the declared
// spelling. When both spellings are given, the camel-case one wins, as it did.
var legacyOptionNames = map[string]string{
	"big-endian":                  "bigEndian",
	"force-unconnected-operation": "forceUnconnectedOperation",
	"communication-path":          "communicationPath",
	"connection-serial-number":    "connectionSerialNumber",
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in eip.options and read by
// the generated ParseEipOptions (eip_options.go). The eip and logix drivers declare the same options
// there (TestTheTwoDriversDeclareTheSameOptions), so the eip ones stand for both. What is left here is
// what the specification cannot say: the old camel-case spellings, and the check of the communication
// path.
func ParseFromOptions(localLogger zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLogger, withLegacyOptionNames(localLogger, options))
	for _, legacyName := range legacyOptionNames {
		reader.Ignore(legacyName)
	}
	defer reader.ReportUnknown("eip")

	parsed, err := ParseEipOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed)
}

// withLegacyOptionNames is the options with the value of each camel-case spelling under its declared name,
// so the generated parser reads it. The caller's map is left as it is.
func withLegacyOptionNames(localLogger zerolog.Logger, options map[string][]string) map[string][]string {
	result, copied := options, false
	for declaredName, legacyName := range legacyOptionNames {
		values, ok := options[legacyName]
		if !ok || len(values) == 0 || values[0] == "" {
			// An empty value never stood for anything: the declared spelling was read instead.
			continue
		}
		localLogger.Warn().Str("option", legacyName).Str("use", declaredName).
			Msg("This spelling of the option is deprecated and will be removed; plc4j does not read it")
		if !copied {
			result, copied = make(map[string][]string, len(options)), true
			for key, value := range options {
				result[key] = value
			}
		}
		result[declaredName] = values
	}
	return result
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed EipOptions) (Configuration, error) {
	if err := validateCommunicationPath(parsed.CommunicationPath); err != nil {
		return Configuration{}, err
	}
	return Configuration{
		// eip.options holds both to -128..127, the int 8 they travel as.
		backplane:                 int8(parsed.Backplane),
		slot:                      int8(parsed.Slot),
		bigEndian:                 parsed.BigEndian,
		forceUnconnectedOperation: parsed.ForceUnconnectedOperation,
		communicationPath:         parsed.CommunicationPath,
		connectionSerialNumber:    parsed.ConnectionSerialNumber,
		requestTimeout:            parsed.RequestTimeout,
	}, nil
}

// validateCommunicationPath refuses a backplane hop (1,<slot>) whose slot is not a whole number from 0
// to 255, the link address a port segment carries. plc4j refuses a slot that is not a number when it
// creates the connection (Integer.parseInt), and one out of range when it writes the route into the
// Forward_Open of a connected session (uint 8 link address); this driver logged the hop and left it
// out, or wrapped the slot, and so routed the requests to another module than the one named. It is
// refused here up front, also for a connection that ends up unconnected and never sends the route.
// What both bindings ignore alike (an odd number of values, a port other than 1 or 2) is left to
// buildRoutingAddress.
func validateCommunicationPath(communicationPath string) error {
	if communicationPath == "" {
		return nil
	}
	parts := strings.Split(communicationPath, ",")
	if len(parts)%2 != 0 {
		return nil
	}
	for i := 0; i+1 < len(parts); i += 2 {
		if parts[i] != "1" {
			continue
		}
		// Integer.parseInt and strconv.Atoi take a leading '+'.
		if _, err := spiOptions.ParseUnsigned("communication-path slot", strings.TrimPrefix(parts[i+1], "+"), 0, 255); err != nil {
			return errors.Wrapf(err, "Error parsing communication-path %s", communicationPath)
		}
	}
	return nil
}
