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
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// An array whose elements are arrays, ARRAY [0..1] OF ARRAY [1..3] OF INT, at 0x4020/0x200. Its
// element type is named in either of the two ways a table names one: by its declaration, as
// TwinCAT 3 does, or by a type of its own (ARR_INT3).
func nestedArrayTables(byAlias bool) *DriverContext {
	innerName, outerName := "ARRAY [1..3] OF INT", "ARRAY [0..1] OF ARRAY [1..3] OF INT"
	outerElement := outerName
	if byAlias {
		innerName, outerName, outerElement = "ARR_INT3", "ARR_ARR", "ARR_INT3"
	}
	inner := driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(6).
		WithMainName(innerName).
		WithSecondaryName("ARRAY [1..3] OF INT").
		WithArrayDimensions(1).
		WithArrayInfo(driverModel.NewAdsDataTypeArrayInfo(1, 3)).
		MustBuild()
	outer := driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(12).
		WithMainName(outerName).
		WithSecondaryName(outerElement).
		WithArrayDimensions(1).
		WithArrayInfo(driverModel.NewAdsDataTypeArrayInfo(0, 2)).
		MustBuild()
	symbol := driverModel.NewAdsSymbolTableEntryBuilder().
		WithGroup(0x4020).
		WithOffset(0x200).
		WithSize(12).
		WithName("MAIN.nested").
		WithDataTypeName(outerName).
		MustBuild()
	return &DriverContext{
		dataTypeTable: map[string]driverModel.AdsDataTypeTableEntry{
			"INT": primitiveEntry("INT", 2), innerName: inner, outerName: outer,
		},
		symbolTable: map[string]driverModel.AdsSymbolTableEntry{"MAIN.nested": symbol},
	}
}

func ints(values ...int16) apiValues.PlcValue {
	list := make([]apiValues.PlcValue, 0, len(values))
	for _, value := range values {
		list = append(list, spiValues.NewPlcINT(value))
	}
	return spiValues.NewPlcList(list)
}

// Reading the array returns a list of two lists of three, and writing that list writes the six
// INTs element after element. The encoder handed each inner list to the INT encoder, which
// panicked, and the decoder could not decode an element that is an array at all.
func TestNestedArray_isReadAndWrittenAsAListOfLists(t *testing.T) {
	for _, byAlias := range []bool{false, true} {
		name := "named by its declaration"
		if byAlias {
			name = "named by a type of its own"
		}
		t.Run(name, func(t *testing.T) {
			for _, test := range []struct {
				address string
				value   any
				offset  uint32
				bytes   []byte
			}{
				{
					address: "MAIN.nested",
					value:   spiValues.NewPlcList([]apiValues.PlcValue{ints(1, 2, 3), ints(-4, -5, -6)}),
					offset:  0x200, bytes: []byte{1, 0, 2, 0, 3, 0, 0xfc, 0xff, 0xfb, 0xff, 0xfa, 0xff},
				},
				{
					address: "MAIN.nested",
					value:   [][]int16{{7, 8, 9}, {10, 11, 12}},
					offset:  0x200, bytes: []byte{7, 0, 8, 0, 9, 0, 10, 0, 11, 0, 12, 0},
				},
				{
					address: "MAIN.nested[1]",
					value:   ints(-1, -2, -3),
					offset:  0x206, bytes: []byte{0xff, 0xff, 0xfe, 0xff, 0xfd, 0xff},
				},
				{
					address: "MAIN.nested[1..1]",
					value:   spiValues.NewPlcList([]apiValues.PlcValue{ints(4, 5, 6)}),
					offset:  0x206, bytes: []byte{4, 0, 5, 0, 6, 0},
				},
			} {
				t.Run(test.address, func(t *testing.T) {
					device := &memoryDevice{}
					connection := connectionWithMemoryDevice(t, device, nestedArrayTables(byAlias))

					written := executeWrite(t, connection, test.address, test.value)

					require.NoError(t, written.GetErr())
					require.Equal(t, apiModel.PlcResponseCode_OK, written.GetResponse().GetResponseCode("value"))
					assert.Equal(t, test.bytes, device.get(test.offset, uint32(len(test.bytes))))

					read := executeRead(t, connection, test.address)
					require.Equal(t, apiModel.PlcResponseCode_OK, read.GetResponseCode(test.address))
					assert.Equal(t, written.GetRequest().GetValue("value").String(), read.GetValue(test.address).String(),
						"a read returns what was written")

					rewritten := executeWrite(t, connection, test.address, read.GetValue(test.address))
					require.NoError(t, rewritten.GetErr(), "what a read returns is written back")
					assert.Equal(t, test.bytes, device.get(test.offset, uint32(len(test.bytes))))
				})
			}
		})
	}
}

// A value of another kind than the type it is written as - a list where one INT is expected -
// is refused with an error. The INT encoder asked the list for its INT, which panicked.
func TestEncode_aListWhereAPrimitiveIsExpectedIsAnError(t *testing.T) {
	connection := connectionWithTypes(primitiveEntry("INT", 2))
	dataType, ok := connection.driverContext.lookupDataType("INT")
	require.True(t, ok)
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))

	var err error
	require.NotPanics(t, func() {
		err = connection.serializePlcValue(dataType, nil, ints(1, 2), wb)
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "INT")
}

// The same through a write request, whose value the caller hands in as it is.
func TestWrite_aValueOfAnotherKindIsRefused(t *testing.T) {
	device := &memoryDevice{}
	connection := connectionWithMemoryDevice(t, device, nil)

	result := executeWrite(t, connection, "0x4040/0x300:INT", ints(1, 2))

	require.Error(t, result.GetErr())
	assert.NotContains(t, result.GetErr().Error(), "panic")
	assert.Equal(t, []byte{0, 0}, device.get(0x300, 2), "nothing is written")
}
