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

package configparity

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The values an option takes are the same in both bindings: what PLC4J refuses when it reads a connection
// string, PLC4Go refuses, and the other way round. Both generate the rule from the protocol's options
// specification - PLC4J as a @Specified annotation that ConfigurationFactory enforces, PLC4Go as the calls
// into spi/options in the generated parser - so this compares the two generated results: it reads the
// range and the values out of the generated Java (without building it), derives the edge cases PLC4J's
// SpecifiedOptionsTester offers its side (the ends of a range and one past each, a sign, blanks, an
// exponent, true/false and 1/yes, a value in another case), and offers each one to the PLC4Go driver.

// specifiedField matches one option of a configuration class generated from an options specification: its
// name, a converter (which reads the value by hand in both bindings), the members of its @Specified, whether it
// is required and the Java type of its field.
var specifiedField = regexp.MustCompile(
	`@ConfigurationParameter\("([^"]+)"\)\s*(@ParameterConverter\([^)]*\)\s*)?@Specified(?:\(([^)]*)\))?\s*(@Required)?(?s:.*?)private\s+([\w.]+)\s+\w+\s*[=;]`)

var (
	specifiedMin    = regexp.MustCompile(`min\s*=\s*(-?[0-9]+)L?`)
	specifiedMax    = regexp.MustCompile(`max\s*=\s*(-?[0-9]+)L?`)
	specifiedValues = regexp.MustCompile(`values\s*=\s*(\{[^}]*\}|"[^"]*")`)
	quotedValue     = regexp.MustCompile(`"([^"]*)"`)
)

// javaRule is how PLC4J reads one option, as the generated @Specified says.
type javaRule struct {
	name     string
	javaType string
	required bool
	min, max int64
	values   []string
}

// goAlsoTakes are values PLC4J refuses and PLC4Go still takes, each with the reason. Every one is an old
// spelling PLC4Go reads by hand with a deprecation warning before its generated parser runs; PLC4J never
// read them. Anything else PLC4Go takes and PLC4J refuses is a divergence nobody decided to have.
var goAlsoTakes = map[string]map[string]map[string]string{
	"knxnetip": {
		"connection-type": {
			" LINK_LAYER": "plc4go reads the layer with blanks around it, with a deprecation warning",
			" RAW":        "plc4go reads the layer with blanks around it, with a deprecation warning",
			" BUSMONITOR": "plc4go reads the layer with blanks around it, with a deprecation warning",
		},
	},
	"c-bus": {
		"srchk": {
			"1": "plc4go reads what strconv.ParseBool took before, with a deprecation warning",
			"0": "plc4go reads what strconv.ParseBool took before, with a deprecation warning",
			"t": "plc4go reads what strconv.ParseBool took before, with a deprecation warning",
			"f": "plc4go reads what strconv.ParseBool took before, with a deprecation warning",
		},
	},
}

// javaRulesOf reads the rules of every option PLC4J generates for a driver from its specification.
func javaRulesOf(t *testing.T, javaDir string) map[string]javaRule {
	t.Helper()
	root := filepath.Join(plc4jDrivers, javaDir, "src", "main", "generated")
	rules := map[string]javaRule{}
	for _, source := range configurationSourcesIn(t, root) {
		prefix := ""
		if strings.HasSuffix(source.name, "TransportConfiguration.java") {
			transport := generatedTransport.FindSubmatch(source.content)
			require.NotNil(t, transport, "%s names no transport", source.name)
			prefix = string(transport[1]) + "."
		}
		matches := specifiedField.FindAllSubmatch(source.content, -1)
		// Every generated option carries @Specified: an option the expression does not match would not be compared.
		require.Equal(t, strings.Count(string(source.content), "@ConfigurationParameter("), len(matches),
			"%s has options this test does not read; the generated layout changed", source.name)
		for _, match := range matches {
			if len(match[2]) > 0 {
				continue
			}
			rule := javaRule{name: prefix + string(match[1]), javaType: string(match[5]), required: len(match[4]) > 0,
				min: math.MinInt64, max: math.MaxInt64}
			members := string(match[3])
			if found := specifiedMin.FindStringSubmatch(members); found != nil {
				rule.min, _ = strconv.ParseInt(found[1], 10, 64)
			}
			if found := specifiedMax.FindStringSubmatch(members); found != nil {
				rule.max, _ = strconv.ParseInt(found[1], 10, 64)
			}
			if found := specifiedValues.FindStringSubmatch(members); found != nil {
				for _, value := range quotedValue.FindAllStringSubmatch(found[1], -1) {
					rule.values = append(rule.values, value[1])
				}
			}
			rules[rule.name] = rule
		}
	}
	return rules
}

// probe is one value offered to both bindings, and whether PLC4J takes it.
type probe struct {
	value string
	takes bool
}

// probesOf derives the cases of a rule as plc4j/utils/test-utils SpecifiedOptionsTester does.
func probesOf(t *testing.T, rule javaRule) []probe {
	var probes []probe
	if !rule.required {
		// No value is the default in both; for a required option it is a missing one, which is not about its value.
		probes = append(probes, probe{"", true})
	}
	typeMin, typeMax := int64(math.MinInt64), int64(math.MaxInt64)
	switch rule.javaType {
	case "boolean":
		probes = append(probes, probe{"true", true}, probe{"TRUE", true}, probe{"False", true})
		for _, refused := range []string{"1", "0", "yes", "no", "on", "off", "t", "f", " true", "false "} {
			probes = append(probes, probe{refused, false})
		}
		return probes
	case "byte":
		typeMin, typeMax = math.MinInt8, math.MaxInt8
	case "short":
		typeMin, typeMax = math.MinInt16, math.MaxInt16
	case "int":
		typeMin, typeMax = math.MinInt32, math.MaxInt32
	case "long":
	case "double", "float":
		probes = append(probes, probe{"1.5", true}, probe{"-0.25", true}, probe{"3", true})
		for _, refused := range []string{"1e5", "NaN", "Infinity", "0x1p3", " 1.5", ".5"} {
			probes = append(probes, probe{refused, false})
		}
		return probes
	case "String":
		for _, value := range rule.values {
			probes = append(probes, probe{value, true}, probe{strings.ToUpper(value), true},
				probe{strings.ToLower(value), true}, probe{"x" + value, false}, probe{" " + value, false})
		}
		return probes
	case "File":
		return probes
	default:
		require.NotEmpty(t, rule.values, "%s is an enum option without values", rule.name)
		for _, value := range rule.values {
			probes = append(probes, probe{value, true}, probe{" " + value, false})
			for _, otherCase := range []string{strings.ToLower(value), strings.ToUpper(value)} {
				if otherCase != value {
					probes = append(probes, probe{otherCase, false})
				}
			}
		}
		return append(probes, probe{"NOT_A_VALUE", false})
	}
	minimum, maximum := max(rule.min, typeMin), min(rule.max, typeMax)
	probes = append(probes, probe{strconv.FormatInt(minimum, 10), true}, probe{strconv.FormatInt(maximum, 10), true})
	if maximum >= 0 {
		probes = append(probes, probe{"0" + strconv.FormatInt(maximum, 10), true})
	}
	if minimum > typeMin {
		probes = append(probes, probe{strconv.FormatInt(minimum-1, 10), false})
	}
	if maximum < typeMax {
		probes = append(probes, probe{strconv.FormatInt(maximum+1, 10), false})
	}
	if minimum >= 0 {
		probes = append(probes, probe{"+" + strconv.FormatInt(minimum, 10), false}, probe{"-0", false})
	} else if maximum >= 0 {
		probes = append(probes, probe{"+" + strconv.FormatInt(maximum, 10), true})
	}
	for _, refused := range []string{"abc", "1.5", "0x1", "1e3", " " + strconv.FormatInt(maximum, 10),
		strconv.FormatInt(maximum, 10) + " ", "99999999999999999999"} {
		probes = append(probes, probe{refused, false})
	}
	return probes
}

func TestASpecifiedOptionTakesTheSameValuesInBothBindings(t *testing.T) {
	for driverName, driver := range specifiedDrivers {
		t.Run(driverName, func(t *testing.T) {
			readHere := map[string]bool{}
			for _, declarations := range driver.declarations {
				for _, declaration := range declarations {
					if declaration.NotHere == "" {
						readHere[declaration.Name] = true
					}
				}
			}
			rules := javaRulesOf(t, driverName)
			require.NotEmpty(t, rules, "plc4j's %s driver has no generated option, which is a bug in this extraction", driverName)
			names := make([]string, 0, len(rules))
			for name := range rules {
				names = append(names, name)
			}
			sort.Strings(names)

			var differences []string
			shared, compared := 0, 0
			for _, name := range names {
				if !readHere[name] {
					// Not in plc4go: the specification says so, and the other tests check it.
					continue
				}
				shared++
				for _, probe := range probesOf(t, rules[name]) {
					err := driver.parse(zerolog.Nop(), map[string][]string{name: {probe.value}})
					goTakes := err == nil
					compared++
					if goTakes == probe.takes {
						continue
					}
					if reason, known := goAlsoTakes[driverName][name][probe.value]; known && goTakes {
						assert.NotEmpty(t, reason)
						continue
					}
					if probe.takes {
						differences = append(differences, fmt.Sprintf("  %s=%q: plc4j takes it, plc4go refuses it: %v", name, probe.value, err))
					} else {
						differences = append(differences, fmt.Sprintf("  %s=%q: plc4j refuses it, plc4go takes it", name, probe.value))
					}
				}
			}
			if shared > 0 {
				assert.NotZero(t, compared, "no option of %s was compared", driverName)
			}
			assert.Empty(t, differences, "the bindings read these values of %s differently:\n%s\n"+
				"Both generate the rule from the options specification, so a difference is a hand-written check "+
				"or alias on one side, or a generator that does not say what the specification says.",
				driverName, strings.Join(differences, "\n"))

			for name, values := range goAlsoTakes[driverName] {
				for value := range values {
					assert.Contains(t, rules, name, "goAlsoTakes lists %s, which plc4j does not generate - drop it", name)
					err := driver.parse(zerolog.Nop(), map[string][]string{name: {value}})
					assert.NoError(t, err, "goAlsoTakes lists %s=%q, which plc4go refuses now - drop it", name, value)
				}
			}
		})
	}
}
