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
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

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

// legacyOptionNames are the names this driver read before c-bus.options declared its options, by the
// declared name: the fields of Configuration, matched as written or title-cased (so srchk, Srchk and SRCHK
// were all read, but LocalSal only as written). plc4j never read them, and the options specification has
// no aliases, so they are kept here: a connection string that uses one still means what it meant, with a
// warning that names the declared spelling. When both spellings are given, what won before still wins:
// the driver title-cased every name over the field's own spelling, so a one-word declared name (monitor)
// wins over the field's spelling (Monitor), and any other title-cased spelling (MONITOR, Localsal is none)
// wins over it too; a declared name the driver did not read (local-sal) loses to the old one, as the old
// spellings of the ads driver do.
var legacyOptionNames = map[string]string{
	"srchk":                   "Srchk",
	"exstat":                  "Exstat",
	"pun":                     "Pun",
	"local-sal":               "LocalSal",
	"pcn":                     "Pcn",
	"idmon":                   "Idmon",
	"monitor":                 "Monitor",
	"smart":                   "Smart",
	"xon-xoff":                "XonXoff",
	"connect":                 "Connect",
	"monitored-application-1": "MonitoredApplication1",
	"monitored-application-2": "MonitoredApplication2",
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in c-bus.options and read by
// the generated ParseCBusOptions (cbus_options.go). What is left here is what the specification cannot say:
// the old spellings of the names and values this driver took.
func ParseFromOptions(log zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(log, withLegacySpellings(log, options))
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

// withLegacySpellings is the options with the old spellings rewritten to the declared ones, each with a
// warning: an old name (Srchk, LocalSal, ...) becomes the declared name, a boolean written as
// strconv.ParseBool takes it (1, t, F, ...) becomes true or false, and an application written in another
// base than decimal (0x38, 0o70, 0b111000, or 070, which is octal) becomes its decimal number. The caller's
// map is left as it is.
func withLegacySpellings(log zerolog.Logger, options map[string][]string) map[string][]string {
	result := make(map[string][]string, len(options))
	for key, value := range options {
		result[key] = value
	}
	caser := cases.Title(language.AmericanEnglish)
	declaredNames := make([]string, 0, len(legacyOptionNames))
	for declaredName := range legacyOptionNames {
		declaredNames = append(declaredNames, declaredName)
	}
	sort.Strings(declaredNames)
	for _, declaredName := range declaredNames {
		legacyName := legacyOptionNames[declaredName]
		var legacyKeys []string
		for key := range options {
			if key != declaredName && (key == legacyName || caser.String(key) == legacyName) {
				legacyKeys = append(legacyKeys, key)
			}
		}
		// The title-cased spellings first, in order, and the field's own last: the driver copied every
		// title-cased spelling over the field's own. Sorted, so the choice does not depend on the order of
		// a map.
		sort.Slice(legacyKeys, func(i, j int) bool {
			if (legacyKeys[i] == legacyName) != (legacyKeys[j] == legacyName) {
				return legacyKeys[j] == legacyName
			}
			return legacyKeys[i] < legacyKeys[j]
		})
		// A one-word declared name (srchk) was itself one of those spellings, so it wins over the others.
		declaredValues := options[declaredName]
		taken := caser.String(declaredName) == legacyName && len(declaredValues) > 0 && declaredValues[0] != ""
		for _, key := range legacyKeys {
			values := options[key]
			delete(result, key)
			if len(values) == 0 || values[0] == "" {
				// An empty value never stood for anything: the default was used.
				continue
			}
			log.Warn().Str("option", key).Str("use", declaredName).
				Msg("This spelling of the option is deprecated and will be removed; plc4j does not read it")
			if !taken {
				result[declaredName], taken = values, true
			}
		}
		if values := result[declaredName]; len(values) > 0 && values[0] != "" {
			if declared := legacyValue(declaredName, values[0]); declared != values[0] {
				log.Warn().Str("option", declaredName).Str("value", values[0]).Str("use", declared).
					Msg("This spelling of the value is deprecated and will be removed; plc4j does not read it")
				result[declaredName] = append([]string{declared}, values[1:]...)
			}
		}
	}
	return result
}

// legacyValue is the declared spelling of a value this driver took before c-bus.options, or the value
// as it is when it has none (the generated parser then decides).
func legacyValue(declaredName, value string) string {
	if strings.HasPrefix(declaredName, "monitored-application-") {
		// strconv.ParseUint with base 0 is what this driver parsed the applications with.
		if parsed, err := strconv.ParseUint(value, 0, 8); err == nil {
			return strconv.FormatUint(parsed, 10)
		}
		return value
	}
	if strings.EqualFold(value, "true") || strings.EqualFold(value, "false") {
		return value
	}
	if parsed, err := strconv.ParseBool(value); err == nil {
		return strconv.FormatBool(parsed)
	}
	return value
}
