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
	"runtime/debug"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// The data type table is uploaded from the device, and the decoder follows the names in it. These
// tests give it tables whose shape makes an unguarded decoder recurse or loop without end.

// structEntry is a struct type of the given size with the given members.
func structEntry(name string, size uint32, members ...driverModel.AdsDataTypeTableEntry) driverModel.AdsDataTypeTableEntry {
	return driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(size).
		WithMainName(name).
		WithDataType(driverModel.AdsDatatypeId_ADST_BIGTYPE).
		WithNumChildren(uint16(len(members))).
		WithChildren(members...).
		MustBuild()
}

// memberEntry is a member of a struct: its name, its type's name, its offset and its size.
func memberEntry(name string, typeName string, offset uint32, size uint32) driverModel.AdsDataTypeTableEntry {
	return driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(size).
		WithOffset(offset).
		WithMainName(name).
		WithSecondaryName(typeName).
		MustBuild()
}

// primitiveEntry is a primitive type as TwinCAT 3 declares it.
func primitiveEntry(name string, size uint32) driverModel.AdsDataTypeTableEntry {
	return driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(size).
		WithMainName(name).
		WithSecondaryName(name).
		MustBuild()
}

// arrayEntry is an array type with the given dimensions.
func arrayEntry(name string, elementType string, size uint32, dimensions ...driverModel.AdsDataTypeArrayInfo) driverModel.AdsDataTypeTableEntry {
	return driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(size).
		WithMainName(name).
		WithSecondaryName("ARRAY OF " + elementType).
		WithArrayDimensions(uint16(len(dimensions))).
		WithArrayInfo(dimensions...).
		MustBuild()
}

// connectionWithTypes is a connection whose data type table holds the given entries.
func connectionWithTypes(entries ...driverModel.AdsDataTypeTableEntry) *Connection {
	table := map[string]driverModel.AdsDataTypeTableEntry{}
	for _, entry := range entries {
		table[entry.GetMainName()] = entry
	}
	return &Connection{
		log:           zerolog.Nop(),
		driverContext: &DriverContext{dataTypeTable: table},
	}
}

// boundedly runs f and fails the test if it does not finish within the time given. The stack is
// limited for the run, so a decoder that recursed without end would stop at a small stack rather
// than at the runtime's default of a gigabyte.
func boundedly(t *testing.T, within time.Duration, f func()) {
	t.Helper()
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatalf("did not finish within %s", within)
	}
}

// decodeBoundedly decodes data as the named type, bounded in time and stack.
func decodeBoundedly(t *testing.T, connection *Connection, typeName string, data []byte) (apiValues.PlcValue, error) {
	t.Helper()
	dataType, ok := connection.driverContext.lookupDataType(typeName)
	require.True(t, ok, typeName)
	var value apiValues.PlcValue
	var err error
	boundedly(t, 10*time.Second, func() {
		rb := utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
		value, err = connection.parsePlcValue(dataType, dataType.GetArrayInfo(), rb)
	})
	return value, err
}

// A struct that contains itself has no end: decoding it is an error, not a stack overflow, which
// would end the whole process.
func TestDecode_structContainingItself(t *testing.T) {
	connection := connectionWithTypes(
		structEntry("ST_Self", 4, memberEntry("self", "ST_Self", 0, 4)),
	)
	_, err := decodeBoundedly(t, connection, "ST_Self", make([]byte, 4))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "contains itself")
}

// The same through a chain of types and an array in between.
func TestDecode_structContainingItselfThroughAChain(t *testing.T) {
	connection := connectionWithTypes(
		structEntry("ST_A", 8, memberEntry("b", "ST_B", 0, 8)),
		structEntry("ST_B", 8, memberEntry("list", "ARRAY [0..1] OF ST_A", 0, 8)),
		arrayEntry("ARRAY [0..1] OF ST_A", "ST_A", 8, driverModel.NewAdsDataTypeArrayInfo(0, 2)),
	)
	_, err := decodeBoundedly(t, connection, "ST_A", make([]byte, 8))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "contains itself")
}

// A type used twice side by side is not a struct containing itself.
func TestDecode_sameStructTwiceSideBySide(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("DINT", 4),
		structEntry("ST_Inner", 4, memberEntry("v", "DINT", 0, 4)),
		structEntry("ST_Outer", 8, memberEntry("x", "ST_Inner", 0, 4), memberEntry("y", "ST_Inner", 4, 4)),
	)
	value, err := decodeBoundedly(t, connection, "ST_Outer", []byte{1, 0, 0, 0, 2, 0, 0, 0})
	require.NoError(t, err)
	assert.Equal(t, int32(1), value.GetValue("x").GetValue("v").GetInt32())
	assert.Equal(t, int32(2), value.GetValue("y").GetValue("v").GetInt32())
}

// Distinct struct types nested deeper than any program declares them end in an error. The data is
// plenty, so it is the nesting that ends it.
func TestDecode_nestingDeeperThanTheBound(t *testing.T) {
	var entries []driverModel.AdsDataTypeTableEntry
	for i := range maxDecodeDepth + 1 {
		entries = append(entries, structEntry(fmt.Sprintf("ST_%d", i), 0, memberEntry("next", fmt.Sprintf("ST_%d", i+1), 0, 0)))
	}
	_, err := decodeBoundedly(t, connectionWithTypes(entries...), "ST_0", make([]byte, 1024))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "deeper than")
}

// An array whose inner dimension is empty consumes no bytes per element, so the outer dimension
// alone decides how often the loop runs: up to 2^32 times, collecting an empty list each time.
func TestDecode_arrayOfEmptyDimensions(t *testing.T) {
	connection := connectionWithTypes(
		primitiveEntry("DINT", 4),
		arrayEntry("ARRAY [..] OF DINT", "DINT", 0,
			driverModel.NewAdsDataTypeArrayInfo(0, math.MaxInt32), driverModel.NewAdsDataTypeArrayInfo(0, 0)),
	)
	_, err := decodeBoundedly(t, connection, "ARRAY [..] OF DINT", nil)
	require.Error(t, err)
}

// The same with elements that are structs without members.
func TestDecode_arrayOfEmptyStructs(t *testing.T) {
	connection := connectionWithTypes(
		structEntry("ST_Empty", 0),
		arrayEntry("ARRAY [..] OF ST_Empty", "ST_Empty", 0, driverModel.NewAdsDataTypeArrayInfo(0, math.MaxUint32)),
	)
	_, err := decodeBoundedly(t, connection, "ARRAY [..] OF ST_Empty", make([]byte, 16))
	require.Error(t, err)
}

// Members that overlap - as the members of a UNION do - are each read from the same bytes. A
// chain of types that each hold the next one twice at the same offset doubles the values with
// every type, over a single byte.
func TestDecode_overlappingMembersFanningOut(t *testing.T) {
	entries := []driverModel.AdsDataTypeTableEntry{primitiveEntry("BYTE", 1)}
	const levels = 40
	for i := range levels {
		next := fmt.Sprintf("U_%d", i+1)
		if i == levels-1 {
			next = "BYTE"
		}
		entries = append(entries, structEntry(fmt.Sprintf("U_%d", i), 1, memberEntry("a", next, 0, 1), memberEntry("b", next, 0, 1)))
	}
	_, err := decodeBoundedly(t, connectionWithTypes(entries...), "U_0", []byte{0x42})
	require.Error(t, err)
}

// Large arrays of real data decode in full.
func TestDecode_largeArrayStillDecodes(t *testing.T) {
	const elements = 1 << 20
	connection := connectionWithTypes(
		primitiveEntry("BYTE", 1),
		arrayEntry("ARRAY [..] OF BYTE", "BYTE", elements, driverModel.NewAdsDataTypeArrayInfo(0, elements)),
	)
	value, err := decodeBoundedly(t, connection, "ARRAY [..] OF BYTE", make([]byte, elements))
	require.NoError(t, err)
	assert.Equal(t, uint32(elements), value.GetLength())
}

// A struct of BIT members next to a view of the same byte, in an array, as a UNION of a byte and
// its bits is declared: more values than bytes, which the bound allows for.
func TestDecode_arrayOfBitViewsStillDecodes(t *testing.T) {
	bits := make([]driverModel.AdsDataTypeTableEntry, 0, 8)
	for bit := range uint32(8) {
		bits = append(bits, driverModel.NewAdsDataTypeTableEntryBuilder().
			WithSize(1).WithOffset(bit).WithFlagBitValues(true).
			WithMainName(fmt.Sprintf("Bit_%d", bit)).WithSecondaryName("BIT").MustBuild())
	}
	const elements = 4096
	connection := connectionWithTypes(
		primitiveEntry("BYTE", 1),
		structEntry("ST_Bits", 1, bits...),
		structEntry("U_ByteBits", 1, memberEntry("byte", "BYTE", 0, 1), memberEntry("bits", "ST_Bits", 0, 1)),
		arrayEntry("ARRAY [..] OF U_ByteBits", "U_ByteBits", elements, driverModel.NewAdsDataTypeArrayInfo(0, elements)),
	)
	data := make([]byte, elements)
	data[elements-1] = 0x81
	value, err := decodeBoundedly(t, connection, "ARRAY [..] OF U_ByteBits", data)
	require.NoError(t, err)
	last := value.GetIndex(elements - 1)
	assert.True(t, last.GetValue("bits").GetValue("Bit_7").GetBool())
	assert.Equal(t, uint8(0x81), last.GetValue("byte").GetUint8())
}

// In an answer to a multi-item read, each item decodes out of its own slot: the data of the items
// after it does not let it decode more. The first item is a byte that overlapping members read
// over and over, more often than one byte of data pays for.
func TestDecode_multiReadItemBoundedByItsSlot(t *testing.T) {
	const members, elements = 2000, 64 * 1024
	overlapping := make([]driverModel.AdsDataTypeTableEntry, 0, members)
	for i := range members {
		overlapping = append(overlapping, memberEntry(fmt.Sprintf("m%d", i), "BYTE", 0, 1))
	}
	connection := connectionWithTypes(
		primitiveEntry("BYTE", 1),
		structEntry("U_Overlapping", 1, overlapping...),
		arrayEntry("ARRAY [..] OF BYTE", "BYTE", elements, driverModel.NewAdsDataTypeArrayInfo(0, elements)),
	)
	union, _ := connection.driverContext.lookupDataType("U_Overlapping")
	bytes, _ := connection.driverContext.lookupDataType("ARRAY [..] OF BYTE")
	tags := map[string]*model.DirectPlcTag{
		"union": {DataType: union},
		"bytes": {DataType: bytes},
	}
	answer := make([]byte, 2*4+1+elements) // two return codes of 0, then the data

	codes, values := connection.decodeMultiReadResponse([]string{"union", "bytes"}, tags, answer)

	assert.Equal(t, apiModel.PlcResponseCode_INTERNAL_ERROR, codes["union"])
	require.Equal(t, apiModel.PlcResponseCode_OK, codes["bytes"])
	assert.Equal(t, uint32(elements), values["bytes"].GetLength())
}

// Overlapping members that are strings each copy the bytes they are read from, so a few thousand
// of them over a kilobyte would take megabytes per kilobyte: the bytes read are what is charged.
func TestDecode_overlappingStrings(t *testing.T) {
	const size, members = 1024, 2000
	stringType := fmt.Sprintf("STRING(%d)", size-1)
	overlapping := make([]driverModel.AdsDataTypeTableEntry, 0, members)
	for i := range members {
		overlapping = append(overlapping, memberEntry(fmt.Sprintf("s%d", i), stringType, 0, size))
	}
	connection := connectionWithTypes(
		primitiveEntry(stringType, size),
		structEntry("U_Strings", size, overlapping...),
	)
	data := make([]byte, size)
	for i := range data[:size-1] {
		data[i] = 'x'
	}
	_, err := decodeBoundedly(t, connection, "U_Strings", data)
	require.Error(t, err)
}

// Elements that occupy no bytes do not get more allowance from more data.
func TestDecode_manyEmptyStructsBesideData(t *testing.T) {
	const data, elements = 1 << 20, 100_000
	connection := connectionWithTypes(
		structEntry("ST_Empty", 0),
		arrayEntry("ARRAY [..] OF ST_Empty", "ST_Empty", 0, driverModel.NewAdsDataTypeArrayInfo(0, elements)),
	)
	_, err := decodeBoundedly(t, connection, "ARRAY [..] OF ST_Empty", make([]byte, data))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "occupy no bytes")
}

// Members that are not stored in the struct, such as properties, are passed over at a cost, so a
// struct of thousands of them in an array does not make the decoder loop for free.
func TestDecode_manyMembersNotStored(t *testing.T) {
	const properties, elements = 20_000, 1024
	members := []driverModel.AdsDataTypeTableEntry{memberEntry("b", "BYTE", 0, 1)}
	for i := range properties {
		members = append(members, memberEntry(fmt.Sprintf("p%d", i), "BYTE", notStoredInTheStruct, 1))
	}
	connection := connectionWithTypes(
		primitiveEntry("BYTE", 1),
		structEntry("FB_Properties", 1, members...),
		arrayEntry("ARRAY [..] OF FB_Properties", "FB_Properties", elements, driverModel.NewAdsDataTypeArrayInfo(0, elements)),
	)
	_, err := decodeBoundedly(t, connection, "ARRAY [..] OF FB_Properties", make([]byte, elements))
	require.Error(t, err)
}
