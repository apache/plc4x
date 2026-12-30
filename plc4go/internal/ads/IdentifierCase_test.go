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
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// IEC 61131-3 identifiers are case insensitive. A TwinCAT 3 device stores symbol names as they
// were declared ("MAIN.myBool"), a TwinCAT 2 device stores every one of them in upper case, so an
// address can only be written to match one of the two unless resolution ignores case.
//
// The device here is a TwinCAT 2 one: one function block symbol, upper cased throughout.
func connectionWithUpperCaseSymbol() *Connection {
	boolType := driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(1).
		WithMainName("BOOL").
		WithSecondaryName("BOOL").
		MustBuild()
	member := driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(1).
		WithOffset(4).
		WithMainName("MYBOOL").
		WithSecondaryName("BOOL").
		MustBuild()
	block := driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(8).
		WithMainName("FB_TEST").
		WithSecondaryName("FB_TEST").
		WithNumChildren(1).
		WithChildren(member).
		MustBuild()
	symbol := driverModel.NewAdsSymbolTableEntryBuilder().
		WithGroup(0x4020).
		WithOffset(100).
		WithSize(8).
		WithName("MAIN.FBTEST").
		WithDataTypeName("FB_TEST").
		MustBuild()

	return &Connection{
		log: zerolog.Nop(),
		driverContext: &DriverContext{
			// A TwinCAT 2 device, whose tables hold every name in upper case.
			isTwinCat2: true,
			dataTypeTable: map[string]driverModel.AdsDataTypeTableEntry{
				"BOOL": boolType, "FB_TEST": block,
			},
			symbolTable: map[string]driverModel.AdsSymbolTableEntry{"MAIN.FBTEST": symbol},
		},
	}
}

// Every spelling of the same address resolves to the same place: the member sits 4 bytes into a
// symbol at offset 100.
func TestIdentifierCase_symbolAndMemberResolveWhateverTheSpelling(t *testing.T) {
	for _, address := range []string{
		"MAIN.FBTEST.MYBOOL",
		"MAIN.fbTest.myBool",
		"main.fbtest.mybool",
		"MaIn.FbTeSt.MyBoOl",
	} {
		t.Run(address, func(t *testing.T) {
			tag, err := connectionWithUpperCaseSymbol().resolveSymbolicTag(context.Background(),
				model.SymbolicPlcTag{SymbolicAddress: address})
			require.NoError(t, err)
			assert.Equal(t, uint32(0x4020), tag.IndexGroup)
			assert.Equal(t, uint32(104), tag.IndexOffset)
		})
	}
}

// A name that differs by more than case is still not found.
func TestIdentifierCase_unknownNamesAreStillUnresolved(t *testing.T) {
	_, err := connectionWithUpperCaseSymbol().resolveSymbolicTag(context.Background(),
		model.SymbolicPlcTag{SymbolicAddress: "MAIN.FBTEST.MYBOOLEAN"})
	assert.Error(t, err)

	_, err = connectionWithUpperCaseSymbol().resolveSymbolicTag(context.Background(),
		model.SymbolicPlcTag{SymbolicAddress: "MAIN.OTHER"})
	assert.Error(t, err)
}

// An exact match is preferred, so a table that happens to hold two spellings keeps resolving the
// exact one to itself. IEC 61131-3 does not allow this within one scope, but the preference is
// what keeps every address that resolves today resolving to the same symbol.
func TestIdentifierCase_exactMatchWins(t *testing.T) {
	connection := connectionWithUpperCaseSymbol()
	lowerCased := driverModel.NewAdsSymbolTableEntryBuilder().
		WithGroup(0x4030).
		WithOffset(200).
		WithSize(8).
		WithName("MAIN.fbtest").
		WithDataTypeName("FB_TEST").
		MustBuild()
	connection.driverContext.symbolTable["MAIN.fbtest"] = lowerCased

	entry, ok := connection.driverContext.lookupSymbol("MAIN.fbtest")
	require.True(t, ok)
	assert.Equal(t, uint32(0x4030), entry.GetGroup())

	entry, ok = connection.driverContext.lookupSymbol("MAIN.FBTEST")
	require.True(t, ok)
	assert.Equal(t, uint32(0x4020), entry.GetGroup())
}

func TestIdentifierCase_childByName(t *testing.T) {
	driverContext := connectionWithUpperCaseSymbol().driverContext
	block, ok := driverContext.lookupDataType("FB_TEST")
	require.True(t, ok)

	for _, name := range []string{"MYBOOL", "myBool", "mybool"} {
		child, found := driverContext.childByName(block, name)
		require.True(t, found, name)
		assert.Equal(t, "MYBOOL", child.GetMainName())
	}

	_, found := driverContext.childByName(block, "MYBOOLEAN")
	assert.False(t, found)
}

// GH-2903: TwinCAT 3 keeps the spelling a program declares, so an address written in another case
// resolves there too, not only on TwinCAT 2. The spelling the table holds still resolves to the
// same place.
func TestIdentifierCase_resolvesWhateverTheSpellingOnTwinCat3(t *testing.T) {
	connection := connectionWithUpperCaseSymbol()
	connection.driverContext.isTwinCat2 = false

	for _, address := range []string{"MAIN.FBTEST.MYBOOL", "main.fbtest.mybool"} {
		tag, err := connection.resolveSymbolicTag(context.Background(),
			model.SymbolicPlcTag{SymbolicAddress: address})
		require.NoError(t, err, address)
		assert.Equal(t, uint32(0x4020), tag.IndexGroup)
		assert.Equal(t, uint32(104), tag.IndexOffset)
	}
}

// Tables loaded from the device are indexed by their folded names when they are set, rather than
// searched entry by entry on every miss. Symbol and data type names are both found whatever
// their case, an exact spelling wins, and a name that differs by more than case is not found.
func TestIdentifierCase_tablesSetFromTheDeviceAreIndexedByFoldedName(t *testing.T) {
	declared := connectionWithUpperCaseSymbol().driverContext
	driverContext := &DriverContext{}
	dataTypes := map[string]driverModel.AdsDataTypeTableEntry{}
	for name, entry := range declared.dataTypeTable {
		dataTypes[name] = entry
	}
	symbols := map[string]driverModel.AdsSymbolTableEntry{}
	for name, entry := range declared.symbolTable {
		symbols[name] = entry
	}
	lowerCased := driverModel.NewAdsSymbolTableEntryBuilder().
		WithGroup(0x4030).
		WithName("MAIN.fbtest").
		WithDataTypeName("FB_TEST").
		MustBuild()
	symbols["MAIN.fbtest"] = lowerCased
	driverContext.setTables(dataTypes, symbols)
	require.NotNil(t, driverContext.foldedSymbols)
	require.NotNil(t, driverContext.foldedDataTypes)

	dataType, ok := driverContext.lookupDataType("fb_Test")
	require.True(t, ok)
	assert.Equal(t, "FB_TEST", dataType.GetMainName())

	symbol, ok := driverContext.lookupSymbol("MAIN.FBTEST")
	require.True(t, ok)
	assert.Equal(t, uint32(0x4020), symbol.GetGroup())
	symbol, ok = driverContext.lookupSymbol("MAIN.fbtest")
	require.True(t, ok)
	assert.Equal(t, uint32(0x4030), symbol.GetGroup())
	// Of the two spellings that fold alike, the one sorting first answers for the others.
	symbol, ok = driverContext.lookupSymbol("main.FbTest")
	require.True(t, ok)
	assert.Equal(t, uint32(0x4020), symbol.GetGroup())

	_, ok = driverContext.lookupSymbol("MAIN.OTHER")
	assert.False(t, ok)
	_, ok = driverContext.lookupDataType("FB_TESTS")
	assert.False(t, ok)
}

// The type of a direct address is an identifier as well: "int" names INT, as it does in plc4j.
func TestIdentifierCase_directAddressTypeWhateverItsCase(t *testing.T) {
	for _, address := range []string{"0x4040/0x6E694:INT", "0x4040/0x6E694:int", "0x4040/0x6E694:Int"} {
		tag, err := NewTagHandler().ParseTag(address)
		require.NoError(t, err, address)
		direct, ok := tag.(model.DirectPlcTag)
		require.True(t, ok, "%T", tag)
		assert.Equal(t, "INT", direct.ValueType.String(), address)
	}
}
