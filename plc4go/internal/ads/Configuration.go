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

package ads

import (
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// legacyOptionNames are the camel-case spellings this driver read beside the names plc4j declares, by the
// declared name. plc4j never read them, and the options specification has no aliases, so they are kept here:
// a connection string that uses one still means what it meant, with a warning that names the declared
// spelling. When both spellings are given, the camel-case one wins, as it did.
var legacyOptionNames = map[string]string{
	"source-ams-net-id":                "sourceAmsNetId",
	"source-ams-port":                  "sourceAmsPort",
	"target-ams-net-id":                "targetAmsNetId",
	"target-ams-port":                  "targetAmsPort",
	"request-timeout-ms":               "requestTimeoutMs",
	"load-symbol-and-data-type-tables": "loadSymbolAndDataTypeTables",
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in ads.options and read by
// the generated ParseAdsOptions (ads_options.go). What is left here is what the specification cannot say:
// the old camel-case spellings, the parsing of the AMS net ids (strings in the specification), and that
// every missing required option is named at once, as plc4j does.
func ParseFromOptions(localLogger zerolog.Logger, options map[string][]string) (model.Configuration, error) {
	options = withLegacyOptionNames(localLogger, options)
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLogger, options)
	for _, legacyName := range legacyOptionNames {
		reader.Ignore(legacyName)
	}
	// traceEnabled is read where the connection is made, not here.
	reader.Ignore("traceEnabled")
	defer reader.ReportUnknown("ads")

	// Every missing required option is named at once, by its declared name, as plc4j does. Nothing is
	// parsed then, so the declared options that were given are not reported as unknown either.
	var missing []string
	for _, declaration := range AdsOptionsDeclarations {
		if values := options[declaration.Name]; declaration.Required && (len(values) == 0 || values[0] == "") {
			missing = append(missing, declaration.Name)
		}
	}
	if len(missing) > 0 {
		for _, declaration := range AdsOptionsDeclarations {
			reader.Ignore(declaration.Name)
		}
		sort.Strings(missing)
		return model.Configuration{}, errors.Errorf("missing required options: %s", strings.Join(missing, ", "))
	}

	// The generated parser stops at the first malformed option, as in every driver with an options
	// specification: a declared option after it is then reported as not known.
	parsed, err := ParseAdsOptions(reader)
	if err != nil {
		return model.Configuration{}, err
	}
	return configurationFrom(parsed)
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed AdsOptions) (model.Configuration, error) {
	sourceAmsNetId, err := parseAmsNetId(parsed.SourceAmsNetId)
	if err != nil {
		return model.Configuration{}, errors.Wrap(err, "error parsing source-ams-net-id")
	}
	targetAmsNetId, err := parseAmsNetId(parsed.TargetAmsNetId)
	if err != nil {
		return model.Configuration{}, errors.Wrap(err, "error parsing target-ams-net-id")
	}
	return model.Configuration{
		SourceAmsNetId:              sourceAmsNetId,
		SourceAmsPort:               parsed.SourceAmsPort,
		TargetAmsNetId:              targetAmsNetId,
		TargetAmsPort:               parsed.TargetAmsPort,
		RequestTimeout:              parsed.RequestTimeout,
		SkipSymbolAndDataTypeTables: !parsed.LoadSymbolAndDataTypeTables,
		MaxDataTypeTableDepth:       parsed.MaxDataTypeTableDepth,
	}, nil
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
