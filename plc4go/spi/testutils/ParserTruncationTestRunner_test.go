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

package testutils

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// probeParser parses a message for testing the runners: the first byte of the input says how it goes.
type probeParser struct {
	// release ends a parse that hangs, so the test leaves no goroutine behind.
	release chan struct{}
	// arguments records the parser arguments of the last parse.
	arguments []string
}

func (p *probeParser) Parse(typeName string, arguments []string, readBuffer utils.ReadBuffer) (any, error) {
	p.arguments = arguments
	// Like a generated ParserHelper: an unknown root type and an argument that does not convert are
	// refused before parsing.
	if typeName != "Probe" {
		return nil, errors.Errorf("Unsupported type %s", typeName)
	}
	if len(arguments) == 1 {
		if _, err := utils.StrToBool(arguments[0]); err != nil {
			return nil, errors.Wrap(err, "Error parsing")
		}
	}
	behaviour, err := readBuffer.ReadUint8("behaviour", 8)
	if err != nil {
		return nil, err
	}
	switch behaviour {
	case 0x00:
		return "probe", nil
	case 0x01:
		return nil, errors.New("refused")
	case 0x02:
		panic("probe panics")
	case 0x03:
		<-p.release
		return nil, errors.New("released")
	default:
		return nil, errors.Errorf("unknown behaviour %d", behaviour)
	}
}

const rejectedTestsuite = "plc4go/spi/testutils/testdata/RejectedTestsuite.xml"

func parseRejectedTestsuite(t *testing.T) (*ParserSerializerTestsuite, *probeParser) {
	t.Helper()
	parser := &probeParser{release: make(chan struct{})}
	t.Cleanup(func() { close(parser.release) })
	testsuite := ParseParserSerializerTestSuite(t, *ParseParserSerializerTestSuiteXml(t, rejectedTestsuite), parser, nil)
	return testsuite, parser
}

func rejectedTestcase(t *testing.T, testsuite *ParserSerializerTestsuite, name string) ParserSerializerTestcase {
	t.Helper()
	for _, testcase := range testsuite.rejectedTestcases {
		if testcase.name == name {
			return testcase
		}
	}
	t.Fatalf("no rejected testcase %s", name)
	return ParserSerializerTestcase{}
}

func TestParseParserSerializerTestSuite_KeepsRejectedTestcasesApart(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	require.Len(t, testsuite.testcases, 1)
	assert.Equal(t, "Parses", testsuite.testcases[0].name)
	assert.Len(t, testsuite.rejectedTestcases, 7)
	for _, testcase := range testsuite.rejectedTestcases {
		assert.Empty(t, testcase.referenceXml, testcase.name)
	}
}

func TestParseRejected_RefusedInputPasses(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	parseErr, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Refused"), time.Second)
	require.NoError(t, failure)
	assert.EqualError(t, parseErr, "refused")
}

func TestParseRejected_ParsedInputFails(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Parsed"), time.Second)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "must be rejected, but parsed")
}

func TestParseRejected_PanicFails(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Panics"), time.Second)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "panicked: probe panics")
}

func TestParseRejected_HangFailsAfterTheTimeout(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Hangs"), 50*time.Millisecond)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "neither parsed nor rejected within 50ms")
}

func TestParseRejected_PassesTheParserArguments(t *testing.T) {
	testsuite, parser := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "With arguments"), time.Second)
	require.NoError(t, failure)
	assert.Equal(t, []string{"a", "b"}, parser.arguments)
}

func TestParseRejected_UnknownRootTypeFails(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Unknown root type"), time.Second)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "could not be handed to the parser: Unsupported type NoSuchType")
}

func TestParseRejected_ParserArgumentThatDoesNotConvertFails(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(rejectedTestcase(t, testsuite, "Argument that does not convert"), time.Second)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "could not be handed to the parser: Error parsing")
}

func TestNotFromTheParser_KeepsAParserErrorThatWrapsAConversion(t *testing.T) {
	// A parser that converts text from the message wraps the conversion error further; that is a rejection.
	_, convErr := utils.StrToBool("maybe")
	assert.False(t, notFromTheParser(errors.Wrap(errors.Wrap(convErr, "Error parsing"), "Error parsing 'value' field")))
	assert.True(t, notFromTheParser(errors.Wrap(convErr, "Error parsing")))
}

func TestParseRejected_RawInputThatIsNotHex(t *testing.T) {
	testsuite, _ := parseRejectedTestsuite(t)
	_, failure := testsuite.parseRejected(ParserSerializerTestcase{name: "not hex", rawInputText: "zz"}, time.Second)
	require.Error(t, failure)
	assert.Contains(t, failure.Error(), "not hex")
}

func TestRunParserTruncationTestsuite_RunsTheRejectedTestcases(t *testing.T) {
	// The cases that must fail are skipped here; the ones above show that they do.
	parser := &probeParser{release: make(chan struct{})}
	defer close(parser.release)
	RunParserTruncationTestsuite(t, rejectedTestsuite, parser, WithSkippedTestCases("Parsed", "Panics", "Hangs", "Unknown root type", "Argument that does not convert"))
}
