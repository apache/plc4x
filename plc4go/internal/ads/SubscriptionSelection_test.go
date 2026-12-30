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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
)

// A subscription watches what a read of the same address reads, and delivers what that read
// returns. It resolved a symbolic address without its selection, so MAIN.arr[1] watched the whole
// array from its start and delivered all ten elements, and a direct address with a selection
// watched and delivered its first element only.

// nextValue is the next value notified, or nil after a while.
func nextValue(values <-chan apiValues.PlcValue) apiValues.PlcValue {
	select {
	case value := <-values:
		return value
	case <-time.After(3 * time.Second):
		return nil
	}
}

// arraySymbolTables are the tables of connectionWithArraySymbol, MAIN.arr as ARRAY [0..9] OF
// DINT at 0x4020/100, with INT as a TwinCAT 3 device uploads it.
func arraySymbolTables() *DriverContext {
	tables := connectionWithArraySymbol().driverContext
	tables.dataTypeTable["INT"] = primitiveEntry("INT", 2)
	return tables
}

func TestSubscribe_aSelectionIsWatchedAndDeliveredAsItIsRead(t *testing.T) {
	for _, test := range []struct {
		name    string
		tables  func(t *testing.T) *DriverContext
		address string
		// where the notification watches, and what a read of the same address returns
		offset, length uint32
		check          func(t *testing.T, value apiValues.PlcValue)
	}{
		{
			name: "an element", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr[1]", offset: 104, length: 4,
			check: func(t *testing.T, value apiValues.PlcValue) {
				assert.False(t, value.IsList())
				assert.Equal(t, int32(11), value.GetInt32())
			},
		},
		{
			name: "a range", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr[1..2]", offset: 104, length: 8,
			check: func(t *testing.T, value apiValues.PlcValue) {
				require.True(t, value.IsList())
				require.Len(t, value.GetList(), 2)
				assert.Equal(t, int32(11), value.GetList()[0].GetInt32())
				assert.Equal(t, int32(12), value.GetList()[1].GetInt32())
			},
		},
		{
			name: "the whole array", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr", offset: 100, length: 40,
			check: func(t *testing.T, value apiValues.PlcValue) {
				require.True(t, value.IsList())
				require.Len(t, value.GetList(), 10)
				assert.Equal(t, int32(19), value.GetList()[9].GetInt32())
			},
		},
		{
			name: "an element of a TwinCAT 2 global", tables: func(t *testing.T) *DriverContext {
				return connectionWithTwinCat2Tables(t).driverContext
			},
			address: ".CURRENTPASSWORDS[1]", offset: 0x116 + 21, length: 21,
			check: func(t *testing.T, value apiValues.PlcValue) {
				assert.False(t, value.IsList())
				assert.Equal(t, "TWO", value.GetString())
			},
		},
		{
			name: "a range of a TwinCAT 2 global", tables: func(t *testing.T) *DriverContext {
				return connectionWithTwinCat2Tables(t).driverContext
			},
			address: ".CURRENTPASSWORDS[1..2]", offset: 0x116 + 21, length: 42,
			check: func(t *testing.T, value apiValues.PlcValue) {
				require.True(t, value.IsList())
				require.Len(t, value.GetList(), 2)
				assert.Equal(t, "TWO", value.GetList()[0].GetString())
				assert.Equal(t, "THREE", value.GetList()[1].GetString())
			},
		},
		{
			name: "a direct address with a selection", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "0x4040/0x200[0..3]:INT", offset: 0x200, length: 8,
			check: func(t *testing.T, value apiValues.PlcValue) {
				require.True(t, value.IsList())
				require.Len(t, value.GetList(), 4)
				for i, element := range value.GetList() {
					assert.Equal(t, int16(10*(i+1)), element.GetInt16())
				}
			},
		},
		{
			name: "a direct address with a selection, without tables", tables: func(*testing.T) *DriverContext { return nil },
			address: "0x4040/0x200[1..2]:INT", offset: 0x202, length: 4,
			check: func(t *testing.T, value apiValues.PlcValue) {
				require.True(t, value.IsList())
				require.Len(t, value.GetList(), 2)
				assert.Equal(t, int16(20), value.GetList()[0].GetInt16())
				assert.Equal(t, int16(30), value.GetList()[1].GetInt16())
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			device := &memoryDevice{}
			for i := uint32(0); i < 10; i++ {
				device.put(100+4*i, byte(10+i), 0, 0, 0) // MAIN.arr[i] = 10 + i
			}
			for i := uint32(0); i < 4; i++ {
				device.put(0x200+2*i, byte(10*(i+1)), 0) // INTs 10, 20, 30, 40
			}
			for i, password := range []string{"ONE", "TWO", "THREE"} {
				device.put(0x116+21*uint32(i), []byte(password)...)
			}
			connection := connectionWithMemoryDevice(t, device, test.tables(t))

			result, values := subscribeTo(t, connection, test.address)

			require.NoError(t, result.GetErr())
			require.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"))
			added := device.added()
			require.Len(t, added, 1)
			assert.Equal(t, test.offset, added[0].GetIndexOffset(), "where the notification watches")
			assert.Equal(t, test.length, added[0].GetLength(), "how many bytes it watches")

			device.notify(t, connection, 1)
			notified := nextValue(values)
			require.NotNil(t, notified, "the notification is delivered")
			test.check(t, notified)

			read := executeRead(t, connection, test.address)
			require.Equal(t, apiModel.PlcResponseCode_OK, read.GetResponseCode(test.address))
			assert.Equal(t, read.GetValue(test.address).String(), notified.String(), "as a read returns it")
		})
	}
}

// With load-symbol-and-data-type-tables=false a symbolic subscription is refused at once, as a
// read of the same address is, and nothing is sent: nothing would say what type its value has.
func TestSubscribe_aSymbolicAddressWithoutTablesIsRefusedWithoutARequest(t *testing.T) {
	device := &memoryDevice{}
	connection := connectionWithMemoryDevice(t, device, nil)

	result, _ := subscribeTo(t, connection, "MAIN.arr[1]")

	require.ErrorIs(t, result.GetErr(), errSymbolTableNotLoaded)
	assert.Empty(t, device.added(), "no notification is asked for")
}
