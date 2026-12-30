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
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apache/plc4x/plc4go/spi/errors"

	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// RunParserTruncationTestsuite parses every prefix of every message in a parser-serializer
// testsuite and requires each one to fail, if it fails, as an error rather than as a panic.
//
// The remote end decides where a message ends: a datagram can arrive short, and a stream can be
// closed mid-message, so every prefix of a well formed message is something a driver can be handed.
// Truncation is worth exercising in particular because a field read that runs out of bytes is
// reported as an absent optional rather than as a failure, so anything deriving a value from that
// field sees it unset in a case the surrounding condition says cannot happen.
//
// The reference messages of a testsuite make a far better corpus for this than hand-written input,
// because they reach every type the protocol's own tests reach. Whether a prefix parses is left
// open - a truncated message may legitimately parse into a smaller one. Only the manner of failure
// is asserted.
//
// It also parses the testsuite's rejected testcases, input every parser must refuse with an error; see
// parseRejected.
func RunParserTruncationTestsuite(t *testing.T, testPath string, parser Parser, options ...options.WithOption) {
	skippedTestCases := map[string]bool{}
	for _, withOption := range options {
		if option, ok := withOption.(withSkippedTestCases); ok {
			for _, skippedTestCase := range option.skippedTestCases {
				t.Logf("Skipping %s", skippedTestCase)
				skippedTestCases[skippedTestCase] = true
			}
		}
	}

	rootNode := ParseParserSerializerTestSuiteXml(t, testPath)
	testsuite := ParseParserSerializerTestSuite(t, *rootNode, parser, nil)

	messages, prefixes := 0, 0
	for _, testcase := range testsuite.testcases {
		if skippedTestCases[testcase.name] {
			continue
		}
		rawInput, err := hex.DecodeString(testcase.rawInputText)
		if err != nil {
			t.Errorf("testcase %s has raw input that is not hex: %v", testcase.name, err)
			continue
		}
		messages++

		t.Run(testcase.name, func(t *testing.T) {
			// Up to and including the whole message, so the untruncated case is covered too.
			for length := 0; length <= len(rawInput); length++ {
				prefixes++
				if recovered := testsuite.parseRecovering(testcase, rawInput[:length]); recovered != nil {
					t.Errorf("truncated to %d of %d bytes (%s) panicked: %v",
						length, len(rawInput), hex.EncodeToString(rawInput[:length]), recovered)
				}
			}
		})
	}
	t.Logf("parsed every prefix of %d messages of testsuite %s (%d prefixes)", messages, testsuite.name, prefixes)

	for _, testcase := range testsuite.rejectedTestcases {
		t.Run("rejected "+testcase.name, func(t *testing.T) {
			if skippedTestCases[testcase.name] {
				t.Skipf("Testcase %s skipped", testcase.name)
			}
			parseErr, failure := testsuite.parseRejected(testcase, rejectionTimeout)
			if failure != nil {
				t.Error(failure)
				return
			}
			t.Logf("rejected: %v", parseErr)
		})
	}
}

// rejectionTimeout is how long a rejected testcase may take to be refused. Its input is a few bytes; a
// parser that has not given up after this long is looping, and the test fails instead of hanging.
const rejectionTimeout = 10 * time.Second

// parseRejected parses the input of a rejected testcase, which states that the bytes are malformed for
// its root type (a count or length larger than the message, an element that consumes nothing, a value
// wider than its type allows). Every language's parser must refuse them, so a fix made in one language
// shows up as a failing case in the others.
//
// It returns the error the parser refused the input with, or a failure: the input parsed, the parser
// panicked, or it neither returned nor panicked within the timeout. The parse runs in its own goroutine
// for that; one that never returns is left behind, and the failure names it.
func (p *ParserSerializerTestsuite) parseRejected(testcase ParserSerializerTestcase, timeout time.Duration) (parseErr error, failure error) {
	rawInput, err := hex.DecodeString(testcase.rawInputText)
	if err != nil {
		return nil, errors.Wrapf(err, "rejected testcase %s has raw input that is not hex", testcase.name)
	}
	type outcome struct {
		message   any
		err       error
		recovered any
	}
	done := make(chan outcome, 1)
	go func() {
		var result outcome
		defer func() {
			result.recovered = recover()
			done <- result
		}()
		result.message, result.err = p.parser.Parse(testcase.rootType, testcase.parserArguments, p.newReadBuffer(rawInput))
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-done:
		switch {
		case result.recovered != nil:
			return nil, errors.Errorf("%s (%x) must be rejected with an error, but panicked: %v", testcase.name, rawInput, result.recovered)
		case result.err == nil:
			return nil, errors.Errorf("%s (%x) must be rejected, but parsed into %v", testcase.name, rawInput, result.message)
		case notFromTheParser(result.err):
			return nil, errors.Wrapf(result.err, "%s could not be handed to the parser", testcase.name)
		default:
			return result.err, nil
		}
	case <-timer.C:
		return nil, errors.Errorf("%s (%x) was neither parsed nor rejected within %s", testcase.name, rawInput, timeout)
	}
}

// notFromTheParser tells the errors of a protocol's ParserHelper itself apart from those of the parser it
// calls: an unknown root type, or a parser argument that does not convert to the parameter's type. A
// rejected testcase that ends with one of them has a mistake in its root-type or parser-arguments and
// never reached the parser, so it proves nothing.
func notFromTheParser(err error) bool {
	if strings.HasPrefix(err.Error(), "Unsupported type ") {
		return true
	}
	var numError *strconv.NumError
	return errors.As(err, &numError) && err.Error() == "Error parsing: "+numError.Error()
}

func (p *ParserSerializerTestsuite) newReadBuffer(rawInput []byte) utils.ReadBuffer {
	if p.byteOrder == binary.LittleEndian {
		return utils.NewReadBufferByteBased(rawInput, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
	}
	return utils.NewReadBufferByteBased(rawInput)
}

// parseRecovering returns the value recovered from a panic while parsing, or nil if parsing did not
// panic. A returned error is a permitted outcome; only a panic is not.
func (p *ParserSerializerTestsuite) parseRecovering(testcase ParserSerializerTestcase, rawInput []byte) (recovered any) {
	defer func() { recovered = recover() }()

	_, _ = p.parser.Parse(testcase.rootType, testcase.parserArguments, p.newReadBuffer(rawInput))
	return nil
}
