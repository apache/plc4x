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
	"strconv"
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

func ParseFromOptions(localLogger zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLogger, options)
	defer reader.ReportUnknown("eip")

	configuration := Configuration{
		backplane:      1,
		slot:           0,
		bigEndian:      true,
		requestTimeout: 10 * time.Second,
	}
	if localRackString := reader.Get("backplane"); localRackString != "" {
		parsedBackplane, err := strconv.ParseInt(localRackString, 10, 8)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "Error parsing backplane")
		}
		configuration.backplane = int8(parsedBackplane)
	}
	if localSlotString := reader.Get("slot"); localSlotString != "" {
		parsedSlot, err := strconv.ParseInt(localSlotString, 10, 8)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "Error parsing slot")
		}
		configuration.slot = int8(parsedSlot)
	}
	if bigEndianString := getFromOptionsAliases(reader, "bigEndian", "big-endian"); bigEndianString != "" {
		// true or false in any case, as plc4j reads it: strconv.ParseBool also took 1, t, 0 and f,
		// and plc4j reads a "1" as false.
		parsedBigEndian, err := spiOptions.ParseBoolean("big-endian", bigEndianString)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "Error parsing bigEndian")
		}
		configuration.bigEndian = parsedBigEndian
	}
	if forceUnconnectedString := getFromOptionsAliases(reader, "forceUnconnectedOperation", "force-unconnected-operation"); forceUnconnectedString != "" {
		parsedForceUnconnected, err := spiOptions.ParseBoolean("force-unconnected-operation", forceUnconnectedString)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "Error parsing forceUnconnectedOperation")
		}
		configuration.forceUnconnectedOperation = parsedForceUnconnected
	}
	configuration.communicationPath = getFromOptionsAliases(reader, "communicationPath", "communication-path")
	if err := validateCommunicationPath(configuration.communicationPath); err != nil {
		return Configuration{}, err
	}
	if serialNumberString := getFromOptionsAliases(reader, "connectionSerialNumber", "connection-serial-number"); serialNumberString != "" {
		parsedSerialNumber, err := strconv.ParseUint(serialNumberString, 10, 16)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "Error parsing connectionSerialNumber")
		}
		configuration.connectionSerialNumber = uint16(parsedSerialNumber)
	}
	if requestTimeoutString := reader.Get("request-timeout-ms"); requestTimeoutString != "" {
		parsedRequestTimeout, err := spiOptions.ParseUnsigned("request-timeout-ms", requestTimeoutString, 1, 2147483647)
		if err != nil {
			return Configuration{}, err
		}
		configuration.requestTimeout = time.Duration(parsedRequestTimeout) * time.Millisecond
	}
	return configuration, nil
}

func getFromOptionsAliases(reader *spiOptions.OptionReader, keys ...string) string {
	for _, key := range keys {
		if value := reader.Get(key); value != "" {
			return value
		}
	}
	return ""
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
