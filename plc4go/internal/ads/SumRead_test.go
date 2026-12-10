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
	"context"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

// Answers to a sum read (ADSIGRP_MULTIPLE_READ) recorded from real devices, with the second item
// at an index group the device does not have (0x1234). The device answers it with 0x702 and still
// keeps its slot in the data, filled with zeros, so the items after it have to be read from after
// that slot.
func TestDecodeMultiReadResponse_aFailedItemKeepsItsSlot(t *testing.T) {
	for _, test := range []struct {
		name   string
		types  []string // data type of each item; the failed one gives its slot size
		answer string   // return codes, then the data of every item
		want   []any    // the value of each item, nil for the failed one
	}{
		{
			name:  "TwinCAT 2.11, items of one size",
			types: []string{"INT", "INT", "INT", "INT"},
			answer: "00000000" + "02070000" + "00000000" + "00000000" +
				"b800" + "0000" + "b800" + "b800",
			want: []any{int16(184), nil, int16(184), int16(184)},
		},
		{
			name:  "TwinCAT 3.1.4026, items of one size",
			types: []string{"INT", "INT", "INT", "INT"},
			answer: "00000000" + "02070000" + "00000000" + "00000000" +
				"0b00" + "0000" + "0b00" + "0b00",
			want: []any{int16(11), nil, int16(11), int16(11)},
		},
		{
			name:  "TwinCAT 2.11, items of different sizes",
			types: []string{"USINT", "DINT", "INT"},
			answer: "00000000" + "02070000" + "00000000" +
				"00" + "00000000" + "0a00",
			want: []any{uint8(0), nil, int16(10)},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			answer, err := hex.DecodeString(test.answer)
			require.NoError(t, err)
			var tagNames []string
			tags := map[string]*model.DirectPlcTag{}
			for i, dataType := range test.types {
				tagName := fmt.Sprintf("item%d", i+1)
				tagNames = append(tagNames, tagName)
				tags[tagName] = &model.DirectPlcTag{DataType: SynthesizePrimitiveType(dataType)}
			}
			connection := &Connection{log: zerolog.Nop()}

			codes, values := connection.decodeMultiReadResponse(tagNames, tags, answer)

			for i, tagName := range tagNames {
				if test.want[i] == nil {
					assert.Equal(t, apiModel.PlcResponseCode_REMOTE_ERROR, codes[tagName], tagName)
					assert.Nil(t, values[tagName], tagName)
					continue
				}
				require.Equal(t, apiModel.PlcResponseCode_OK, codes[tagName], tagName)
				require.NotNil(t, values[tagName], tagName)
				switch want := test.want[i].(type) {
				case int16:
					assert.Equal(t, want, values[tagName].GetInt16(), tagName)
				case uint8:
					assert.Equal(t, want, values[tagName].GetUint8(), tagName)
				}
			}
		})
	}
}

// readRequestFor builds a read request of the given tags, in the given order.
func readRequestFor(names []string, tags map[string]apiModel.PlcTag) apiModel.PlcReadRequest {
	return spiModel.NewDefaultPlcReadRequest(tags, names, nil, nil)
}

// A symbol the device's table does not have - one a new program removed or renamed - is left out
// of the multi-item read and answered with INVALID_ADDRESS; the tags around it are still read.
// Before, the first such tag failed the whole read, and no tag got a value.
func TestResolveMultiReadTags_anUnknownSymbolIsLeftOut(t *testing.T) {
	connection := connectionWithUpperCaseSymbol()
	readRequest := readRequestFor([]string{"member", "missing", "direct"}, map[string]apiModel.PlcTag{
		"member":  model.SymbolicPlcTag{SymbolicAddress: "MAIN.FBTEST.MYBOOL"},
		"missing": model.SymbolicPlcTag{SymbolicAddress: "MAIN.NOSUCHSYMBOL"},
		"direct":  model.DirectPlcTag{IndexGroup: 0x4020, IndexOffset: 200, DataType: SynthesizePrimitiveType("INT")},
	})

	tagNames, tags, unresolved := connection.resolveMultiReadTags(context.Background(), readRequest)

	assert.Equal(t, []string{"member", "direct"}, tagNames, "the resolved tags, in request order")
	assert.Equal(t, map[string]apiModel.PlcResponseCode{"missing": apiModel.PlcResponseCode_INVALID_ADDRESS}, unresolved)
	require.Contains(t, tags, "member")
	assert.Equal(t, uint32(104), tags["member"].IndexOffset)
	require.Contains(t, tags, "direct")
	assert.Equal(t, uint32(200), tags["direct"].IndexOffset)
}

// When no tag resolves there is nothing to ask the device for. The read still answers, with
// INVALID_ADDRESS for every tag, rather than an error; the connection here has no device at all.
func TestMultiRead_noTagResolvesAnswersWithoutTheDevice(t *testing.T) {
	connection := connectionWithUpperCaseSymbol()
	readRequest := readRequestFor([]string{"first", "second"}, map[string]apiModel.PlcTag{
		"first":  model.SymbolicPlcTag{SymbolicAddress: "MAIN.NOSUCHSYMBOL"},
		"second": model.SymbolicPlcTag{SymbolicAddress: "GVL.ALSOMISSING"},
	})
	result := make(chan apiModel.PlcReadRequestResult, 1)

	connection.multiRead(context.Background(), readRequest, result)

	readResult := <-result
	require.NoError(t, readResult.GetErr())
	response := readResult.GetResponse()
	require.NotNil(t, response)
	assert.Equal(t, apiModel.PlcResponseCode_INVALID_ADDRESS, response.GetResponseCode("first"))
	assert.Equal(t, apiModel.PlcResponseCode_INVALID_ADDRESS, response.GetResponseCode("second"))
}
