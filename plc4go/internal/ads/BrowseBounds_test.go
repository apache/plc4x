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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// countBrowseItems counts the items of a browse result, members included.
func countBrowseItems(items []apiModel.PlcBrowseItem) int {
	count := 0
	for _, item := range items {
		count++
		children := make([]apiModel.PlcBrowseItem, 0, len(item.GetChildren()))
		for _, child := range item.GetChildren() {
			children = append(children, child)
		}
		count += countBrowseItems(children)
	}
	return count
}

// connectionWithFanOut is a connection with one symbol whose type has eight members of the next
// type, twenty types deep: no type contains itself, yet listing every member of the symbol means
// 8^20 items.
func connectionWithFanOut() *Connection {
	entries := []driverModel.AdsDataTypeTableEntry{primitiveEntry("BYTE", 1)}
	const levels, fanOut = 20, 8
	for level := range levels {
		next := fmt.Sprintf("ST_%d", level+1)
		if level == levels-1 {
			next = "BYTE"
		}
		var members []driverModel.AdsDataTypeTableEntry
		for i := range fanOut {
			members = append(members, memberEntry(fmt.Sprintf("m%d", i), next, 0, 1))
		}
		entries = append(entries, structEntry(fmt.Sprintf("ST_%d", level), 1, members...))
	}
	connection := connectionWithTypes(entries...)
	connection.driverContext.symbolTable = map[string]driverModel.AdsSymbolTableEntry{
		"MAIN.x": driverModel.NewAdsSymbolTableEntryBuilder().
			WithGroup(0x4020).WithSize(1).WithName("MAIN.x").WithDataTypeName("ST_0").MustBuild(),
	}
	return connection
}

// Browsing a type table that fans out lists members up to a bound instead of building an
// exponential result.
func TestBrowse_typeTableFanningOut(t *testing.T) {
	connection := connectionWithFanOut()
	for _, query := range []string{"*", "MAIN.x", "MAIN.x.m3"} {
		t.Run(query, func(t *testing.T) {
			var items []apiModel.PlcBrowseItem
			boundedly(t, 30*time.Second, func() {
				items = connection.filterSymbols(query)
			})
			require.Len(t, items, 1)
			count := countBrowseItems(items)
			assert.LessOrEqual(t, count, maxBrowseCost/browseCostPerMember+1)
		})
	}
}

// Within the bound every member is listed.
func TestBrowse_membersWithinTheBoundAreAllListed(t *testing.T) {
	connection := connectionWithFanOut()
	// Six levels of eight members are 8+64+...+8^6 = 299592 members, which the bound holds.
	connection.maxDataTypeTableDepth = 6
	items := connection.filterSymbols("MAIN.x")
	require.Len(t, items, 1)
	assert.Equal(t, 1+299592, countBrowseItems(items))
}

// addressBytes adds up the addresses of a browse result, members included.
func addressBytes(items []apiModel.PlcBrowseItem) int {
	total := 0
	for _, item := range items {
		total += len(item.GetTag().GetAddressString())
		children := make([]apiModel.PlcBrowseItem, 0, len(item.GetChildren()))
		for _, child := range item.GetChildren() {
			children = append(children, child)
		}
		total += addressBytes(children)
	}
	return total
}

// Each member's address repeats the names above it, so long member names make every member
// expensive: the bound counts the addresses, not only the members.
func TestBrowse_longMemberNames(t *testing.T) {
	const fanOut = 8
	var members []driverModel.AdsDataTypeTableEntry
	for i := range fanOut {
		members = append(members, memberEntry(fmt.Sprintf("%d%s", i, strings.Repeat("m", 4095)), "ST_Self", 0, 1))
	}
	connection := connectionWithTypes(structEntry("ST_Self", 1, members...))
	connection.driverContext.symbolTable = map[string]driverModel.AdsSymbolTableEntry{
		"MAIN.x": driverModel.NewAdsSymbolTableEntryBuilder().
			WithGroup(0x4020).WithSize(1).WithName("MAIN.x").WithDataTypeName("ST_Self").MustBuild(),
	}
	var items []apiModel.PlcBrowseItem
	boundedly(t, 30*time.Second, func() {
		items = connection.filterSymbols("MAIN.x")
	})
	require.Len(t, items, 1)
	assert.LessOrEqual(t, addressBytes(items), maxBrowseCost)
}
