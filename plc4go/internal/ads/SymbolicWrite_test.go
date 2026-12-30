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
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// A write of a symbolic address takes the value a read of it returns. The value to write was built
// for the array type itself rather than for its elements, and for the whole array rather than for
// the element or range the address selected: a write of MAIN.arr, of MAIN.arr[1] or of
// MAIN.arr[1..2] was refused before anything was sent.
func TestWrite_aSymbolicArrayOrASelectionOfIt(t *testing.T) {
	for _, test := range []struct {
		name    string
		tables  func(t *testing.T) *DriverContext
		address string
		value   any
		// where the value lands, and the bytes it is written as
		offset uint32
		bytes  []byte
	}{
		{
			name: "an element", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr[1]", value: int32(-2),
			offset: 104, bytes: []byte{0xfe, 0xff, 0xff, 0xff},
		},
		{
			name: "a range", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr[1..2]", value: []int32{6, 7},
			offset: 104, bytes: []byte{6, 0, 0, 0, 7, 0, 0, 0},
		},
		{
			name: "the whole array", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr", value: []int32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
			offset: 136, bytes: []byte{9, 0, 0, 0},
		},
		{
			name: "the whole array, as a read returns it", tables: func(*testing.T) *DriverContext { return arraySymbolTables() },
			address: "MAIN.arr", value: spiValues.NewPlcList([]apiValues.PlcValue{
				spiValues.NewPlcDINT(0), spiValues.NewPlcDINT(1), spiValues.NewPlcDINT(2), spiValues.NewPlcDINT(3),
				spiValues.NewPlcDINT(4), spiValues.NewPlcDINT(5), spiValues.NewPlcDINT(6), spiValues.NewPlcDINT(7),
				spiValues.NewPlcDINT(8), spiValues.NewPlcDINT(-9),
			}),
			offset: 136, bytes: []byte{0xf7, 0xff, 0xff, 0xff},
		},
		{
			name: "an element of a TwinCAT 2 global", tables: func(t *testing.T) *DriverContext {
				return connectionWithTwinCat2Tables(t).driverContext
			},
			address: ".CURRENTPASSWORDS[1]", value: "XYZ",
			offset: 0x116 + 21, bytes: []byte{'X', 'Y', 'Z', 0},
		},
		{
			name: "a range of a TwinCAT 2 global", tables: func(t *testing.T) *DriverContext {
				return connectionWithTwinCat2Tables(t).driverContext
			},
			address: ".CURRENTPASSWORDS[1..2]", value: []string{"AB", "CD"},
			offset: 0x116 + 21, bytes: append(append([]byte{'A', 'B'}, make([]byte, 19)...), 'C', 'D', 0),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			device := &memoryDevice{}
			connection := connectionWithMemoryDevice(t, device, test.tables(t))

			result := executeWrite(t, connection, test.address, test.value)

			require.NoError(t, result.GetErr())
			require.Equal(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("value"))
			assert.Equal(t, test.bytes, device.get(test.offset, uint32(len(test.bytes))))

			read := executeRead(t, connection, test.address)
			require.Equal(t, apiModel.PlcResponseCode_OK, read.GetResponseCode(test.address))
			rewritten := executeWrite(t, connection, test.address, read.GetValue(test.address))
			require.NoError(t, rewritten.GetErr(), "what a read returns is written back")
			assert.Equal(t, test.bytes, device.get(test.offset, uint32(len(test.bytes))))
		})
	}
}
