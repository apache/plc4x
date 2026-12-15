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
)

// DefaultRequestTimeout is how long the driver waits for the device to answer a request
// when the connection string does not set request-timeout-ms. It is plc4j's default.
const DefaultRequestTimeout = 4 * time.Second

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
}

func ParseFromOptions(localLogger zerolog.Logger, options map[string][]string) (Configuration, error) {
	configuration := Configuration{}

	sourceAmsNetId := getFromOptions(localLogger, options, "sourceAmsNetId", "source-ams-net-id")
	if sourceAmsNetId == "" {
		return Configuration{}, errors.New("Required parameter sourceAmsNetId missing")
	}
	split := strings.Split(sourceAmsNetId, ".")
	octet1, err := strconv.ParseUint(split[0], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	octet2, err := strconv.ParseUint(split[1], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	octet3, err := strconv.ParseUint(split[2], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	octet4, err := strconv.ParseUint(split[3], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	octet5, err := strconv.ParseUint(split[4], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	octet6, err := strconv.ParseUint(split[5], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing SourceAmsNetId")
	}
	configuration.SourceAmsNetId = readWriteModel.NewAmsNetId(
		uint8(octet1),
		uint8(octet2),
		uint8(octet3),
		uint8(octet4),
		uint8(octet5),
		uint8(octet6),
	)
	sourceAmsPort := getFromOptions(localLogger, options, "sourceAmsPort", "source-ams-port")
	if sourceAmsPort == "" {
		return Configuration{}, errors.New("Required parameter sourceAmsPort missing")
	}
	parsedUint, err := strconv.ParseUint(sourceAmsPort, 10, 16)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing sourceAmsPort")
	}
	configuration.SourceAmsPort = uint16(parsedUint)
	targetAmsNetId := getFromOptions(localLogger, options, "targetAmsNetId", "target-ams-net-id")
	if targetAmsNetId == "" {
		return Configuration{}, errors.New("Required parameter targetAmsNetId missing")
	}
	split = strings.Split(targetAmsNetId, ".")
	octet1, err = strconv.ParseUint(split[0], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	octet2, err = strconv.ParseUint(split[1], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	octet3, err = strconv.ParseUint(split[2], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	octet4, err = strconv.ParseUint(split[3], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	octet5, err = strconv.ParseUint(split[4], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	octet6, err = strconv.ParseUint(split[5], 10, 8)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing TargetAmsNetId")
	}
	configuration.TargetAmsNetId = readWriteModel.NewAmsNetId(
		uint8(octet1),
		uint8(octet2),
		uint8(octet3),
		uint8(octet4),
		uint8(octet5),
		uint8(octet6),
	)
	targetAmsPort := getFromOptions(localLogger, options, "targetAmsPort", "target-ams-port")
	if targetAmsPort == "" {
		return Configuration{}, errors.New("Required parameter targetAmsPort missing")
	}
	parsedUint, err = strconv.ParseUint(targetAmsPort, 10, 16)
	if err != nil {
		return Configuration{}, errors.Wrap(err, "error parsing targetAmsPort")
	}
	configuration.TargetAmsPort = uint16(parsedUint)

	configuration.RequestTimeout = DefaultRequestTimeout
	if requestTimeout := getFromOptions(localLogger, options, "requestTimeoutMs", "request-timeout-ms"); requestTimeout != "" {
		timeoutMs, err := strconv.ParseUint(requestTimeout, 10, 32)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "error parsing requestTimeoutMs")
		}
		if timeoutMs == 0 {
			return Configuration{}, errors.New("requestTimeoutMs must be greater than zero")
		}
		configuration.RequestTimeout = time.Duration(timeoutMs) * time.Millisecond
	}

	if loadTables := getFromOptions(localLogger, options, "loadSymbolAndDataTypeTables", "load-symbol-and-data-type-tables"); loadTables != "" {
		load, err := strconv.ParseBool(loadTables)
		if err != nil {
			return Configuration{}, errors.Wrap(err, "error parsing loadSymbolAndDataTypeTables")
		}
		configuration.SkipSymbolAndDataTypeTables = !load
	}

	return configuration, nil
}

// getFromOptions returns the value of the first key present in the options. The additional
// keys are aliases: the kebab-case names match the plc4j driver's connection parameters, so
// the same connection string works with both implementations.
func getFromOptions(localLogger zerolog.Logger, options map[string][]string, keys ...string) string {
	for _, key := range keys {
		if optionValues, ok := options[key]; ok {
			if len(optionValues) <= 0 {
				continue
			}
			if len(optionValues) > 1 {
				localLogger.Warn().Str("key", key).Msg("Options key must be unique")
			}
			return optionValues[0]
		}
	}
	return ""
}
