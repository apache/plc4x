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
	"bytes"
	"fmt"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

func TestParseFromOptions(t *testing.T) {
	type args struct {
		options map[string][]string
	}
	tests := []struct {
		name    string
		args    args
		want    Configuration
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "broken bool",
			args: args{
				options: map[string][]string{
					"srchk": {"12331"},
				},
			},
			wantErr: assert.Error,
		},
		{
			name: "broken byte",
			args: args{
				options: map[string][]string{
					"monitored-application-2": {"true"},
				},
			},
			wantErr: assert.Error,
		},
		{
			name: "check no options",
			want: Configuration{
				Srchk:                 true,
				Exstat:                true,
				Pun:                   false,
				LocalSal:              true,
				Pcn:                   false,
				Idmon:                 true,
				Monitor:               true,
				Smart:                 true,
				XonXoff:               false,
				Connect:               true,
				MonitoredApplication1: 255,
				MonitoredApplication2: 255,
			},
			wantErr: assert.NoError,
		},
		{
			name: "check all options",
			args: args{
				options: map[string][]string{
					"srchk":                   {"false"},
					"exstat":                  {"false"},
					"pun":                     {"true"},
					"local-sal":               {"false"},
					"pcn":                     {"true"},
					"idmon":                   {"false"},
					"monitor":                 {"false"},
					"smart":                   {"false"},
					"xon-xoff":                {"true"},
					"connect":                 {"false"},
					"monitored-application-1": {"123"},
					"monitored-application-2": {"123"},
				},
			},
			want: Configuration{
				Srchk:                 false,
				Exstat:                false,
				Pun:                   true,
				LocalSal:              false,
				Pcn:                   true,
				Idmon:                 false,
				Monitor:               false,
				Smart:                 false,
				XonXoff:               true,
				Connect:               false,
				MonitoredApplication1: 123,
				MonitoredApplication2: 123,
			},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), tt.args.options)
			if !tt.wantErr(t, err, fmt.Sprintf("ParseFromOptions(%v)", tt.args.options)) {
				return
			}
			assert.Equalf(t, tt.want, got, "ParseFromOptions(%v)", tt.args.options)
		})
	}
}

// The marker of the active transport is not a connection option and is not reported.
func TestParseFromOptions_saysNothingAboutTheActiveTransportMarker(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	_, err := ParseFromOptions(log, map[string][]string{spiOptions.ActiveTransportOption: {"tcp"}})

	assert.NoError(t, err)
	assert.Empty(t, logged.String())
}

// The defaults of c-bus.options are those the driver had before it was generated.
func TestDefaultCBusOptions(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	assert.NoError(t, err)
	assert.Equal(t, Configuration{
		Exstat:   true,
		LocalSal: true,
		Idmon:    true,
		Monitor:  true,
		Smart:    true,
		Srchk:    true,
		Connect:  true,

		MonitoredApplication1: 0xFF,
		MonitoredApplication2: 0xFF,
	}, configuration)
}

// The declared names, lower case with words separated by '-'.
func TestParseFromOptions_declaredNames(t *testing.T) {
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"srchk":                   {"false"},
		"exstat":                  {"false"},
		"pun":                     {"true"},
		"local-sal":               {"false"},
		"pcn":                     {"true"},
		"idmon":                   {"false"},
		"monitor":                 {"false"},
		"smart":                   {"false"},
		"xon-xoff":                {"true"},
		"connect":                 {"false"},
		"monitored-application-1": {"56"},
		"monitored-application-2": {"0"},
		"traceEnabled":            {"true"},
	})
	assert.NoError(t, err)
	assert.Equal(t, Configuration{
		Pun:                   true,
		Pcn:                   true,
		XonXoff:               true,
		MonitoredApplication1: 56,
		MonitoredApplication2: 0,
	}, configuration)
	// srchk used to be applied and reported as unknown at once, and so was traceEnabled.
	assert.Empty(t, logged.String())
}

// Only the names c-bus.options declares are read: the field names and other spellings of a name are not
// known, reported as such, and leave the option at its default.
func TestParseFromOptions_otherSpellingsOfANameAreNotKnown(t *testing.T) {
	for _, name := range []string{"Srchk", "SRCHK", "LocalSal", "localSal", "local_sal", "XonXoff", "MonitoredApplication1", "Monitor"} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{name: {"false"}})
			assert.NoError(t, err)
			defaults, _ := ParseFromOptions(zerolog.Nop(), nil)
			assert.Equal(t, defaults, configuration)
			assert.Contains(t, logged.String(), name)
			assert.Contains(t, logged.String(), "not known")
		})
	}
}

// A boolean is true or false, an application a decimal number: the other spellings strconv took (1, t, F,
// 0x38, 070) are refused.
func TestParseFromOptions_otherSpellingsOfAValueAreRefused(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"boolean 1":            {"pcn": {"1"}},
		"boolean t":            {"pcn": {"t"}},
		"boolean F":            {"connect": {"F"}},
		"boolean 0":            {"smart": {"0"}},
		"application in hex":   {"monitored-application-2": {"0x38"}},
		"application in octal": {"monitored-application-2": {"0o70"}},
		"application binary":   {"monitored-application-1": {"0b111000"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseFromOptions(zerolog.Nop(), options)
			assert.Error(t, err)
		})
	}
	// A leading zero is still a decimal number, not octal.
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"monitored-application-2": {"070"}})
	if assert.NoError(t, err) {
		assert.Equal(t, byte(70), configuration.MonitoredApplication2)
	}
}

// A boolean in any case and an application as a decimal number are taken without a warning.
func TestParseFromOptions_declaredValuesAreTakenQuietly(t *testing.T) {
	var logged bytes.Buffer
	configuration, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"srchk":                   {"FALSE"},
		"pun":                     {"True"},
		"monitored-application-1": {"255"},
	})
	assert.NoError(t, err)
	assert.False(t, configuration.Srchk)
	assert.True(t, configuration.Pun)
	assert.Empty(t, logged.String())
}

// A value the option does not take is refused, and the declared options after it are not reported as
// unknown on top of the refusal.
func TestParseFromOptions_refusesWhatAnOptionDoesNotTake(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"boolean":                {"smart": {"maybe"}},
		"application above 255":  {"monitored-application-1": {"256"}},
		"application not number": {"monitored-application-1": {"lighting"}},
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			options["xon-xoff"] = []string{"true"}
			_, err := ParseFromOptions(zerolog.New(&logged), options)
			assert.Error(t, err)
			assert.NotContains(t, logged.String(), "not known")
		})
	}
}

// The per-driver getFromOptions this used to cover is gone: every driver now reads options
// through spi/options.OptionReader, and its behaviour is covered once, in OptionReader_test.go.
