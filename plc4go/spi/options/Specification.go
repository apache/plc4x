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

package options

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/apache/plc4x/plc4go/spi/errors"
)

// Declaration is one connection option as a protocol's options specification
// (protocols/<protocol>/src/main/resources/protocols/<protocol>/<protocol>.options) declares it. The
// code generated from the specification carries one per option of a driver, including the ones
// plc4go does not read, so tests and tools can compare what a driver reads with what is declared.
type Declaration struct {
	// Name is the option as it is written in a connection string.
	Name string
	// Type is the type keyword of the specification: boolean, int, long, double, duration, string, file or enum.
	Type string
	// Default is the default value as the specification writes it, empty when there is none.
	Default string
	// Required says the connection string must set the option.
	Required bool
	// Secret says the value must not be logged.
	Secret bool
	// NotHere is the reason plc4go does not read the option; empty when it does.
	NotHere string
}

// The functions below parse one option value the way the generated code needs it. They exist once
// here, rather than once per generated file, and say in the error which option was wrong.

// ParseUnsigned parses a whole number from minimum to maximum, without a sign.
func ParseUnsigned(name, value string, minimum, maximum uint64) (uint64, error) {
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, errors.Errorf("%s must be a whole number from %d to %d. Was %s", name, minimum, maximum, value)
	}
	return parsed, nil
}

// ParseSigned parses a whole number from minimum to maximum.
func ParseSigned(name, value string, minimum, maximum int64) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, errors.Errorf("%s must be a whole number from %d to %d. Was %s", name, minimum, maximum, value)
	}
	return parsed, nil
}

// ParseBoolean accepts true and false, in any case, and nothing else, as plc4j's ConfigurationFactory
// does for an option of a specification (@Specified). plc4j read a boolean with Boolean.parseBoolean
// before, so a "1" or a "yes" that switched an option on here left it off there.
func ParseBoolean(name, value string) (bool, error) {
	switch {
	case strings.EqualFold(value, "true"):
		return true, nil
	case strings.EqualFold(value, "false"):
		return false, nil
	default:
		return false, errors.Errorf("%s must be true or false. Was %s", name, value)
	}
}

// decimal is how the specification writes a double: digits, optionally a fraction, optionally a sign.
// strconv.ParseFloat alone would also take "1e5", "0x1p-2", "Inf" and "NaN". plc4j's ConfigurationFactory
// reads a double option of a specification (@Specified) with the same pattern and refuses a number too
// large for a double, as this does.
var decimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// ParseDouble parses a decimal number with an optional fraction.
func ParseDouble(name, value string) (float64, error) {
	if !decimal.MatchString(value) {
		return 0, errors.Errorf("%s must be a decimal number. Was %s", name, value)
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, errors.Errorf("%s must be a decimal number. Was %s", name, value)
	}
	return parsed, nil
}

// ParseChoice accepts one of the given values in any case, and returns it as the specification
// writes it: a string option with values compares them without regard to case.
func ParseChoice(name, value string, values ...string) (string, error) {
	for _, candidate := range values {
		if strings.EqualFold(candidate, value) {
			return candidate, nil
		}
	}
	return "", errors.Errorf("%s must be one of %s. Was %s", name, strings.Join(values, ", "), value)
}

// ParseEnum accepts exactly one of the given values, in the same case, as plc4j's Enum.valueOf does.
func ParseEnum(name, value string, values ...string) (string, error) {
	for _, candidate := range values {
		if candidate == value {
			return value, nil
		}
	}
	return "", errors.Errorf("%s must be one of %s. Was %s", name, strings.Join(values, ", "), value)
}
