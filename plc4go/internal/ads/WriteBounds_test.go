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
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// The sizes and offsets in the data type table come from the device; encoding a value pads and
// fills by them. These tests give it sizes no value can have.

// encodeBoundedly encodes value as the named type, bounded in time, and returns what was written.
func encodeBoundedly(t *testing.T, connection *Connection, typeName string, arrayInfo []apiModel.ArrayInfo, value apiValues.PlcValue) ([]byte, error) {
	t.Helper()
	dataType, ok := connection.driverContext.lookupDataType(typeName)
	require.True(t, ok, typeName)
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	var err error
	boundedly(t, 10*time.Second, func() {
		err = connection.serializePlcValue(dataType, arrayInfo, value, wb)
	})
	return wb.GetBytes(), err
}

// A struct member is padded to its offset, so an offset beyond the struct is refused rather than
// padded to: here four gigabytes.
func TestEncode_structMemberBeyondTheStruct(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("DINT", 4),
		structEntry("ST_Far", 8, memberEntry("far", "DINT", 0xFFFFFFF0, 4)),
	)
	written, err := encodeBoundedly(t, connection, "ST_Far", nil,
		spiValues.NewPlcStruct(map[string]apiValues.PlcValue{"far": spiValues.NewPlcDINT(1)}))
	require.Error(t, err)
	assert.Empty(t, written)
}

// The same when the struct itself claims a size no value sent to a device can have.
func TestEncode_structLargerThanAFrame(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("DINT", 4),
		structEntry("ST_Huge", math.MaxUint32, memberEntry("far", "DINT", 0xFFFFFFF0, 4)),
	)
	written, err := encodeBoundedly(t, connection, "ST_Huge", nil,
		spiValues.NewPlcStruct(map[string]apiValues.PlcValue{"far": spiValues.NewPlcDINT(1)}))
	require.Error(t, err)
	assert.Empty(t, written)
}

// A struct is still written with the padding between its members.
func TestEncode_structWithPadding(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("BYTE", 1),
		primitiveEntry("DINT", 4),
		structEntry("ST_Padded", 8, memberEntry("a", "BYTE", 0, 1), memberEntry("b", "DINT", 4, 4)),
	)
	written, err := encodeBoundedly(t, connection, "ST_Padded", nil, spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
		"a": spiValues.NewPlcBYTE(0x11),
		"b": spiValues.NewPlcDINT(0x22),
	}))
	require.NoError(t, err)
	assert.Equal(t, []byte{0x11, 0, 0, 0, 0x22, 0, 0, 0}, written)
}

// A member that has no place in the struct's memory, such as a property, is skipped when writing,
// as it is when reading.
func TestEncode_structWithAMemberNotStoredInIt(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("DINT", 4),
		structEntry("ST_WithProperty", 4, memberEntry("a", "DINT", 0, 4), memberEntry("prop", "DINT", notStoredInTheStruct, 4)),
	)
	written, err := encodeBoundedly(t, connection, "ST_WithProperty", nil, spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
		"a": spiValues.NewPlcDINT(7),
	}))
	require.NoError(t, err)
	assert.Equal(t, []byte{7, 0, 0, 0}, written)
}

// A STRING(n) is written n bytes long, padded with zeros, so an n beyond what any frame holds is
// not a string type: STRING(2147483647) overflowed the bit length and padded half a gigabyte.
func TestEncode_stringLongerThanAFrame(t *testing.T) {
	for _, name := range []string{"STRING(2147483647)", "WSTRING(2147483647)", fmt.Sprintf("STRING(%d)", maxStringLength+1)} {
		t.Run(name, func(t *testing.T) {
			_, _, ok := primitiveValueType(name)
			assert.False(t, ok)
			assert.Nil(t, SynthesizePrimitiveType(name))

			connection := connectionWithTypes(primitiveEntry(name, 0))
			written, err := encodeBoundedly(t, connection, name, nil, spiValues.NewPlcSTRING("x"))
			require.Error(t, err)
			assert.Empty(t, written)
		})
	}
}

// The same for a string type the device describes only by its type id and size.
func TestEncode_stringTypeIdLongerThanAFrame(t *testing.T) {
	for _, dataType := range []driverModel.AdsDatatypeId{driverModel.AdsDatatypeId_ADST_STRING, driverModel.AdsDatatypeId_ADST_WSTRING} {
		entry := driverModel.NewAdsDataTypeTableEntryBuilder().
			WithSize(math.MaxUint32).WithMainName("T_Long").WithDataType(dataType).MustBuild()
		_, _, ok := valueTypeForAdsTypeId(entry)
		assert.False(t, ok, dataType.String())
	}
}

// Strings up to the bound are string types still.
func TestEncode_longStringsWithinTheBound(t *testing.T) {
	for _, name := range []string{"STRING(255)", "WSTRING(255)", fmt.Sprintf("STRING(%d)", maxStringLength), fmt.Sprintf("WSTRING(%d)", maxStringLength)} {
		valueType, length, ok := primitiveValueType(name)
		require.True(t, ok, name)
		assert.Contains(t, []apiValues.PlcValueType{apiValues.STRING, apiValues.WSTRING}, valueType)
		assert.LessOrEqual(t, length, int32(maxStringLength))
		assert.NotNil(t, SynthesizePrimitiveType(name), name)
	}
}

// An array is as long as the list the application passes; its elements still have to fit in one
// frame together.
func TestEncode_arrayLargerThanAFrame(t *testing.T) {
	name := fmt.Sprintf("STRING(%d)", maxStringLength)
	connection := connectionWithTypes(primitiveEntry(name, maxStringLength+1))
	list := make([]apiValues.PlcValue, 4)
	for i := range list {
		list[i] = spiValues.NewPlcSTRING("x")
	}
	_, err := encodeBoundedly(t, connection, name,
		[]apiModel.ArrayInfo{&spiModel.DefaultArrayInfo{LowerBound: 0, UpperBound: uint32(len(list) - 1)}},
		spiValues.NewPlcList(list))
	require.Error(t, err)
}

// Members that overlap, or whose size in the table understates their type's, are each written in
// full: here strings that each fill half a frame. Encoding stops before the frame overflows.
func TestEncode_overlappingStringMembersLargerThanAFrame(t *testing.T) {
	name := fmt.Sprintf("STRING(%d)", maxStringLength)
	const members = 4
	overlapping := make([]driverModel.AdsDataTypeTableEntry, 0, members)
	value := map[string]apiValues.PlcValue{}
	for i := range members {
		member := fmt.Sprintf("s%d", i)
		overlapping = append(overlapping, memberEntry(member, name, 0, 1))
		value[member] = spiValues.NewPlcSTRING("x")
	}
	connection := connectionWithTypes(primitiveEntry(name, maxStringLength+1), structEntry("U_Strings", 1, overlapping...))
	written, err := encodeBoundedly(t, connection, "U_Strings", nil, spiValues.NewPlcStruct(value))
	require.Error(t, err)
	assert.LessOrEqual(t, len(written), maxAmsTCPFrameSize)
}
