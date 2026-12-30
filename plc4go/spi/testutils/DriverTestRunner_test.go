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
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/testutils/xmldom"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// fakeMessage serializes to its payload and renders as its name.
type fakeMessage struct {
	name    string
	payload []byte
}

func (m fakeMessage) String() string { return "rendered " + m.name }

func (m fakeMessage) Serialize() ([]byte, error) { return m.payload, nil }

func (m fakeMessage) SerializeWithWriteBuffer(_ context.Context, writeBuffer utils.WriteBuffer) error {
	return writeBuffer.WriteByteArray("payload", m.payload)
}

// countingParser parses an element named Good into a fakeMessage and fails on anything else.
type countingParser struct {
	parsed map[string]int
}

func (p *countingParser) Parse(typeName string, xmlString string, _ ...string) (any, error) {
	p.parsed[typeName]++
	if typeName != "Good" {
		return nil, errors.Errorf("cannot parse %s", typeName)
	}
	return fakeMessage{name: typeName, payload: []byte{0x01, 0x02}}, nil
}

// The messages of a testsuite are parsed, serialized and rendered before any step runs, once for
// all testcases: the driver waits for an answer no longer than its request timeout, and rendering
// a large message took longer than that under the race detector when a step did it. A message that
// cannot be parsed fails the step that sends or expects it, as before.
func TestParseDriverTestsuite_prepareMessagesBeforeAnyStepRuns(t *testing.T) {
	document, err := xmldom.Parse(strings.NewReader(`<driver-testsuite byteOrder="BIG_ENDIAN">
  <name>fake</name>
  <protocol-name>fake</protocol-name>
  <driver-name>fake</driver-name>
  <setup>
    <outgoing-plc-message name="request"><Good/></outgoing-plc-message>
    <incoming-plc-message name="response"><Good/></incoming-plc-message>
  </setup>
  <testcase>
    <name>a testcase</name>
    <steps>
      <delay name="wait">10</delay>
      <incoming-plc-message name="broken"><Bad/></incoming-plc-message>
    </steps>
  </testcase>
</driver-testsuite>`))
	require.NoError(t, err)
	parser := &countingParser{parsed: map[string]int{}}
	testsuite := ParseDriverTestsuite(t, *document.Root, parser, nil)

	testsuite.prepareMessages(t.Context())

	assert.Equal(t, map[string]int{"Good": 2, "Bad": 1}, parser.parsed)
	for _, step := range testsuite.setupSteps {
		require.NoError(t, step.prepareErr, step.name)
		assert.Equal(t, []byte{0x01, 0x02}, step.messageBytes, step.name)
		assert.Equal(t, "rendered Good", step.messageText, step.name)
	}
	steps := testsuite.testcases[0].steps
	assert.Nil(t, steps[0].message, "a delay has no message")
	assert.NoError(t, steps[0].prepareErr)
	assert.ErrorContains(t, steps[1].prepareErr, "cannot parse Bad")
}
