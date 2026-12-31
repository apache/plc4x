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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// A direct address names the type of what lies there: with a selection the type of each element
// (0x4040/0x80[0..3]:INT), which no table needs to hold, and it may name a type of the device's
// table, such as an enum. The cases are those of plc4j's AdsDirectAddressTest.

const (
	directInts    = 0x80 // INTs 10, 20, 30, 40
	directStrings = 0xa0 // STRING(5)s "ONE" and "TWO"
)

func deviceWithDirectValues() *memoryDevice {
	device := &memoryDevice{}
	for i := uint32(0); i < 4; i++ {
		device.put(directInts+2*i, byte(10*(i+1)), 0)
	}
	device.put(directStrings, 'O', 'N', 'E')
	device.put(directStrings+6, 'T', 'W', 'O')
	return device
}

// eModeEntry is an enum based on INT, as TwinCAT 3 declares one.
func eModeEntry() driverModel.AdsDataTypeTableEntry {
	return driverModel.NewAdsDataTypeTableEntryBuilder().
		WithSize(2).
		WithMainName("E_MODE").
		WithSecondaryName("INT").
		WithDataType(driverModel.AdsDatatypeId_ADST_INT16).
		MustBuild()
}

// directTables are the tables of a TwinCAT 3 device: with INT in them, as it uploads it, or
// without, as when the program uses none.
func directTables(withInt bool) *DriverContext {
	table := map[string]driverModel.AdsDataTypeTableEntry{"E_MODE": eModeEntry()}
	if withInt {
		table["INT"] = primitiveEntry("INT", 2)
	}
	return &DriverContext{dataTypeTable: table, symbolTable: map[string]driverModel.AdsSymbolTableEntry{}}
}

func integersOf(value apiValues.PlcValue) []int16 {
	var integers []int16
	for _, element := range value.GetList() {
		integers = append(integers, element.GetInt16())
	}
	return integers
}

func TestDirectAddress_aSelectionOrAStringIsReadAndWritten(t *testing.T) {
	for name, tables := range map[string]func() *DriverContext{
		"without tables":         func() *DriverContext { return nil },
		"with INT in the tables": func() *DriverContext { return directTables(true) },
		"with tables without it": func() *DriverContext { return directTables(false) },
	} {
		t.Run(name, func(t *testing.T) {
			device := deviceWithDirectValues()
			connection := connectionWithMemoryDevice(t, device, tables())

			single := executeRead(t, connection, "0x4040/0x80[0..3]:INT")
			require.Equal(t, apiModel.PlcResponseCode_OK, single.GetResponseCode("0x4040/0x80[0..3]:INT"))
			assert.Equal(t, []int16{10, 20, 30, 40}, integersOf(single.GetValue("0x4040/0x80[0..3]:INT")))

			several := executeRead(t, connection, "0x4040/0x80[1..2]:INT", "0x4040/0xa0[0..1]:STRING(5)", "0x4040/0x80[2]:INT")
			require.Equal(t, apiModel.PlcResponseCode_OK, several.GetResponseCode("0x4040/0x80[1..2]:INT"))
			assert.Equal(t, []int16{20, 30}, integersOf(several.GetValue("0x4040/0x80[1..2]:INT")))
			require.Equal(t, apiModel.PlcResponseCode_OK, several.GetResponseCode("0x4040/0xa0[0..1]:STRING(5)"))
			strings := several.GetValue("0x4040/0xa0[0..1]:STRING(5)").GetList()
			require.Len(t, strings, 2)
			assert.Equal(t, "ONE", strings[0].GetString())
			assert.Equal(t, "TWO", strings[1].GetString())
			// One index selects one element, which is a value and not a list of one, as a write
			// of the same address takes it.
			require.Equal(t, apiModel.PlcResponseCode_OK, several.GetResponseCode("0x4040/0x80[2]:INT"))
			element := several.GetValue("0x4040/0x80[2]:INT")
			assert.False(t, element.IsList())
			assert.Equal(t, int16(30), element.GetInt16())

			text := executeRead(t, connection, "0x4040/0xa6:STRING(5)")
			require.Equal(t, apiModel.PlcResponseCode_OK, text.GetResponseCode("0x4040/0xa6:STRING(5)"))
			assert.Equal(t, "TWO", text.GetValue("0x4040/0xa6:STRING(5)").GetString())

			write := executeWrite(t, connection, "0x4040/0x80[1..2]:INT", []int16{-2, -3})
			require.NoError(t, write.GetErr())
			require.Equal(t, apiModel.PlcResponseCode_OK, write.GetResponse().GetResponseCode("value"))
			assert.Equal(t, []byte{10, 0, 0xfe, 0xff, 0xfd, 0xff, 40, 0}, device.get(directInts, 8))

			write = executeWrite(t, connection, "0x4040/0x80[3]:INT", int16(44))
			require.NoError(t, write.GetErr())
			assert.Equal(t, []byte{44, 0}, device.get(directInts+6, 2))

			write = executeWrite(t, connection, "0x4040/0xa6:STRING(5)", "AB")
			require.NoError(t, write.GetErr())
			require.Equal(t, apiModel.PlcResponseCode_OK, write.GetResponse().GetResponseCode("value"))
			assert.Equal(t, []byte{'A', 'B', 0, 0, 0, 0}, device.get(directStrings+6, 6))
		})
	}
}

// An enum of the device's table, named by a direct address, is its base type's value: read,
// written and subscribed to. The address was refused as one of an unknown type.
func TestDirectAddress_anEnumOfTheTableIsReadWrittenAndSubscribedTo(t *testing.T) {
	device := deviceWithDirectValues()
	connection := connectionWithMemoryDevice(t, device, directTables(true))

	for _, address := range []string{"0x4040/0x82:E_MODE", "0x4040/0x82:e_mode"} {
		read := executeRead(t, connection, address)
		require.Equal(t, apiModel.PlcResponseCode_OK, read.GetResponseCode(address), address)
		assert.Equal(t, int16(20), read.GetValue(address).GetInt16(), address)
	}

	write := executeWrite(t, connection, "0x4040/0x82:E_MODE", int16(7))
	require.NoError(t, write.GetErr())
	require.Equal(t, apiModel.PlcResponseCode_OK, write.GetResponse().GetResponseCode("value"))
	assert.Equal(t, []byte{7, 0}, device.get(directInts+2, 2))

	result, values := subscribeTo(t, connection, "0x4040/0x82:E_MODE")
	require.NoError(t, result.GetErr())
	added := device.added()
	require.Len(t, added, 1)
	assert.Equal(t, uint32(0x82), added[0].GetIndexOffset())
	assert.Equal(t, uint32(2), added[0].GetLength())
	device.notify(t, connection, 1)
	notified := nextValue(values)
	require.NotNil(t, notified)
	assert.Equal(t, int16(7), notified.GetInt16())

	// A type the table does not have is refused when the address is used.
	request, err := connection.ReadRequestBuilder().AddTagAddress("value", "0x4040/0x82:E_NOPE").Build()
	require.NoError(t, err)
	refused := <-request.Execute(t.Context())
	require.Error(t, refused.GetErr())
	assert.Contains(t, refused.GetErr().Error(), "E_NOPE")
}
