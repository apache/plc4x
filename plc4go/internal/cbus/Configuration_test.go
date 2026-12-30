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
					"Srchk": {"12331"},
				},
			},
			wantErr: assert.Error,
		},
		{
			name: "broken byte",
			args: args{
				options: map[string][]string{
					"MonitoredApplication2": {"true"},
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
					"Srchk":                 {"false"},
					"Exstat":                {"false"},
					"Pun":                   {"true"},
					"LocalSal":              {"false"},
					"Pcn":                   {"true"},
					"Idmon":                 {"false"},
					"Monitor":               {"false"},
					"Smart":                 {"false"},
					"XonXoff":               {"true"},
					"Connect":               {"false"},
					"MonitoredApplication1": {"123"},
					"MonitoredApplication2": {"123"},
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
		{
			name: "check case sensitivity",
			args: args{
				options: map[string][]string{
					"srchk": {"false"},
				},
			},
			want: Configuration{
				Srchk:                 false,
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

// titleOptions title-cases every key in place, marker included, so the exact-match skip in
// ReportUnknown is not enough here: the title-cased duplicate must not surface as unknown.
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

// The names and values the driver took before c-bus.options keep their meaning, with a warning that names
// the declared spelling.
func TestParseFromOptions_legacySpellings(t *testing.T) {
	for name, testCase := range map[string]struct {
		options map[string][]string
		want    func(*Configuration)
		use     string
	}{
		"field name":               {map[string][]string{"LocalSal": {"false"}}, func(c *Configuration) { c.LocalSal = false }, "local-sal"},
		"field name of two words":  {map[string][]string{"XonXoff": {"true"}}, func(c *Configuration) { c.XonXoff = true }, "xon-xoff"},
		"field name with a number": {map[string][]string{"MonitoredApplication1": {"56"}}, func(c *Configuration) { c.MonitoredApplication1 = 56 }, "monitored-application-1"},
		"title-cased":              {map[string][]string{"Srchk": {"false"}}, func(c *Configuration) { c.Srchk = false }, "srchk"},
		"upper case":               {map[string][]string{"PUN": {"true"}}, func(c *Configuration) { c.Pun = true }, "pun"},
		"boolean 1":                {map[string][]string{"pcn": {"1"}}, func(c *Configuration) { c.Pcn = true }, "true"},
		"boolean F":                {map[string][]string{"connect": {"F"}}, func(c *Configuration) { c.Connect = false }, "false"},
		"application in hex":       {map[string][]string{"monitored-application-2": {"0x38"}}, func(c *Configuration) { c.MonitoredApplication2 = 0x38 }, "56"},
		"application in octal":     {map[string][]string{"monitored-application-2": {"070"}}, func(c *Configuration) { c.MonitoredApplication2 = 0o70 }, "56"},
		"old name and old value":   {map[string][]string{"Smart": {"0"}}, func(c *Configuration) { c.Smart = false }, "false"},
		"old name wins over new":   {map[string][]string{"LocalSal": {"false"}, "local-sal": {"true"}}, func(c *Configuration) { c.LocalSal = false }, "local-sal"},
		// The driver title-cased every name over the field's own spelling, so monitor won over Monitor, and
		// so did MONITOR.
		"one-word name wins over the field's": {map[string][]string{"Monitor": {"false"}, "monitor": {"true"}}, func(c *Configuration) { c.Monitor = true }, "monitor"},
		"title-cased wins over the field's":   {map[string][]string{"Smart": {"true"}, "SMART": {"false"}}, func(c *Configuration) { c.Smart = false }, "smart"},
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			given := fmt.Sprint(testCase.options)
			configuration, err := ParseFromOptions(zerolog.New(&logged), testCase.options)
			assert.NoError(t, err)
			want, _ := ParseFromOptions(zerolog.Nop(), nil)
			testCase.want(&want)
			assert.Equal(t, want, configuration)
			assert.Contains(t, logged.String(), "deprecated")
			assert.Contains(t, logged.String(), testCase.use)
			assert.NotContains(t, logged.String(), "not known")
			assert.Equal(t, given, fmt.Sprint(testCase.options), "the caller's map is left as it is")
		})
	}
}

// A value in any case is the declared spelling of a boolean, and a decimal number that of an application:
// no warning.
func TestParseFromOptions_declaredValuesAreNotDeprecated(t *testing.T) {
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

// A value the option does not take is refused, under the old spelling of the name too, and the declared
// options after it are not reported as unknown on top of the refusal.
func TestParseFromOptions_refusesWhatAnOptionDoesNotTake(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"boolean":                 {"smart": {"maybe"}},
		"boolean, old name":       {"Smart": {"maybe"}},
		"application above 255":   {"monitored-application-1": {"256"}},
		"application not number":  {"monitored-application-1": {"lighting"}},
		"application hex too big": {"MonitoredApplication2": {"0x100"}},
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
