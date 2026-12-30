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

package model

import (
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// DefaultRequestTimeout is how long the driver waits for the device to answer a request
// when the connection string does not set request-timeout-ms. It is plc4j's default.
const DefaultRequestTimeout = 4 * time.Second

// DefaultMaxDataTypeTableDepth is how deeply nested a data type table entry may be when the
// connection string does not set max-data-type-table-depth. It is plc4j's default; real type
// hierarchies are only a handful of levels deep.
const DefaultMaxDataTypeTableDepth uint16 = 20

type Configuration struct {
	SourceAmsNetId readWriteModel.AmsNetId
	SourceAmsPort  uint16
	TargetAmsNetId readWriteModel.AmsNetId
	TargetAmsPort  uint16
	// RequestTimeout is how long the driver waits for the device to answer a single request.
	RequestTimeout time.Duration
	// SkipSymbolAndDataTypeTables is set by load-symbol-and-data-type-tables=false. The tables
	// are then not uploaded when connecting, and only direct addresses can be used.
	SkipSymbolAndDataTypeTables bool
	// MaxDataTypeTableDepth limits how deeply nested the entries of the uploaded data type
	// table may be (max-data-type-table-depth). Zero, as in a configuration that was built
	// rather than parsed, means the default.
	MaxDataTypeTableDepth uint16
}

func ParseFromOptions(localLogger zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLogger, options)
	defer reader.ReportUnknown("ads")
	// traceEnabled is read where the connection is made, not here.
	reader.Ignore("traceEnabled")

	// Everything is read before anything is checked, so a missing or malformed option that ends
	// the parse early does not leave the ones after it reported as unknown.
	sourceAmsNetId := getFromOptionsAliases(reader, "sourceAmsNetId", "source-ams-net-id")
	sourceAmsPort := getFromOptionsAliases(reader, "sourceAmsPort", "source-ams-port")
	targetAmsNetId := getFromOptionsAliases(reader, "targetAmsNetId", "target-ams-net-id")
	targetAmsPort := getFromOptionsAliases(reader, "targetAmsPort", "target-ams-port")
	requestTimeout := getFromOptionsAliases(reader, "requestTimeoutMs", "request-timeout-ms")
	loadTables := getFromOptionsAliases(reader, "loadSymbolAndDataTypeTables", "load-symbol-and-data-type-tables")
	maxDataTypeTableDepth := getFromOptionsAliases(reader, "max-data-type-table-depth")

	configuration := Configuration{
		RequestTimeout:        DefaultRequestTimeout,
		MaxDataTypeTableDepth: DefaultMaxDataTypeTableDepth,
	}
	var err error

	// Every missing required option is named at once, by its documented name, as plc4j does.
	var missing []string
	for _, required := range []struct{ name, value string }{
		{"source-ams-net-id", sourceAmsNetId},
		{"source-ams-port", sourceAmsPort},
		{"target-ams-net-id", targetAmsNetId},
		{"target-ams-port", targetAmsPort},
	} {
		if required.value == "" {
			missing = append(missing, required.name)
		}
	}
	if len(missing) > 0 {
		return Configuration{}, errors.Errorf("missing required options: %s", strings.Join(missing, ", "))
	}

	if configuration.SourceAmsNetId, err = parseAmsNetId(sourceAmsNetId); err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing source-ams-net-id")
	}
	if configuration.SourceAmsPort, err = parsePort(sourceAmsPort); err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing source-ams-port")
	}
	if configuration.TargetAmsNetId, err = parseAmsNetId(targetAmsNetId); err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing target-ams-net-id")
	}
	if configuration.TargetAmsPort, err = parsePort(targetAmsPort); err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing target-ams-port")
	}

	if requestTimeout != "" {
		timeoutMs, err := strconv.ParseUint(requestTimeout, 10, 32)
		if err != nil {
			return Configuration{}, errors.Wrapf(err, "error parsing request-timeout-ms %q", requestTimeout)
		}
		if timeoutMs == 0 {
			return Configuration{}, errors.New("request-timeout-ms must be greater than zero")
		}
		configuration.RequestTimeout = time.Duration(timeoutMs) * time.Millisecond
	}

	if loadTables != "" {
		// true or false in any case, as plc4j reads it: strconv.ParseBool also took 1, t, 0 and f,
		// and plc4j reads a "1" as false.
		load, err := spiOptions.ParseBoolean("load-symbol-and-data-type-tables", loadTables)
		if err != nil {
			return Configuration{}, err
		}
		configuration.SkipSymbolAndDataTypeTables = !load
	}

	if maxDataTypeTableDepth != "" {
		depth, err := strconv.ParseUint(maxDataTypeTableDepth, 10, 16)
		if err != nil {
			return Configuration{}, errors.Wrapf(err, "error parsing max-data-type-table-depth %q", maxDataTypeTableDepth)
		}
		if depth == 0 {
			return Configuration{}, errors.New("max-data-type-table-depth must be greater than zero")
		}
		configuration.MaxDataTypeTableDepth = uint16(depth)
	}

	return configuration, nil
}

// getFromOptionsAliases returns the value of the first of the keys that is set. Every key is asked for, so
// none of them is reported as unknown. The additional keys are aliases: the kebab-case names
// match the plc4j driver's connection parameters, so the same connection string works with both
// implementations, and the camelCase ones are what this driver read before.
func getFromOptionsAliases(reader *spiOptions.OptionReader, keys ...string) string {
	value := ""
	for _, key := range keys {
		if found := reader.Get(key); found != "" && value == "" {
			value = found
		}
	}
	return value
}

// parsePort parses an AMS port, which is a 16-bit number.
func parsePort(text string) (uint16, error) {
	port, err := strconv.ParseUint(text, 10, 16)
	if err != nil {
		return 0, errors.Wrapf(err, "%q is not an AMS port", text)
	}
	return uint16(port), nil
}

// parseAmsNetId parses an AMS net id written as six dot-separated octets, such as
// "192.168.23.20.1.1".
func parseAmsNetId(text string) (readWriteModel.AmsNetId, error) {
	split := strings.Split(text, ".")
	if len(split) != 6 {
		return nil, errors.Errorf("%q is not an AMS net id: it needs six octets, it has %d", text, len(split))
	}
	var octets [6]uint8
	for i, part := range split {
		octet, err := strconv.ParseUint(part, 10, 8)
		if err != nil {
			return nil, errors.Wrapf(err, "octet %d of %q", i+1, text)
		}
		octets[i] = uint8(octet)
	}
	return readWriteModel.NewAmsNetId(octets[0], octets[1], octets[2], octets[3], octets[4], octets[5]), nil
}
