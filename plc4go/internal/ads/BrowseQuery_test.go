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

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

// strings.Split always returns at least one element for a non-empty query, so the guard that
// joins the second address segment has to test for more than one segment. Testing for more than
// zero made it index an empty slice, and a query with no dot in it - "*" above all - took the
// browse goroutine down with "index out of range [0] with length 0".
func TestFilterSymbols_queryWithoutADotDoesNotPanic(t *testing.T) {
	connection := connectionWithArraySymbol()

	for _, query := range []string{"*", "**", "MAIN", "nosuchsymbol"} {
		t.Run(query, func(t *testing.T) {
			assert.NotPanics(t, func() { connection.filterSymbols(query) })
		})
	}
	// "*" and "**" are patterns now and list the one symbol; the other two name no symbol.
	assert.Len(t, connection.filterSymbols("*"), 1)
	assert.Len(t, connection.filterSymbols("**"), 1)
	assert.Nil(t, connection.filterSymbols("MAIN"))
	assert.Nil(t, connection.filterSymbols("nosuchsymbol"))
}

// A dotted query keeps working exactly as before: the symbol is still assembled from the first
// two segments.
func TestFilterSymbols_dottedQueryStillResolves(t *testing.T) {
	connection := connectionWithArraySymbol()

	assert.NotPanics(t, func() { connection.filterSymbols("MAIN.arr") })
	assert.Nil(t, connection.filterSymbols("MAIN.nosuchsymbol"))
}

func browseNames(items []apiModel.PlcBrowseItem) []string {
	var names []string
	for _, item := range items {
		names = append(names, item.GetName())
	}
	return names
}

// dataTypeNameOf is the type name a browse result reports. The PlcBrowseItem interface has no
// getter for it; the driver's results are DefaultPlcBrowseItems.
func dataTypeNameOf(item apiModel.PlcBrowseItem) string {
	if defaultItem, ok := item.(*spiModel.DefaultPlcBrowseItem); ok {
		return defaultItem.DataTypeName
	}
	return ""
}

func browseOption(t *testing.T, item apiModel.PlcBrowseItem, name string) apiValues.PlcValue {
	t.Helper()
	option, ok := item.GetOptions()[name]
	require.True(t, ok, "option %s", name)
	return option
}

// "*" lists every symbol, the way plc4j's browse does, in name order, each with the type the
// device declared it with and where it is kept.
func TestBrowse_starListsEverySymbol(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	items := connection.filterSymbols("*")

	require.Len(t, items, 26)
	names := browseNames(items)
	assert.IsIncreasing(t, names)
	assert.Contains(t, names, ".ISAYAC")
	assert.Contains(t, names, "MAIN.TN_SAYAC")
	for _, item := range items {
		if item.GetName() != ".ISAYAC" {
			continue
		}
		assert.Equal(t, "INT16", dataTypeNameOf(item))
		assert.Equal(t, ".ISAYAC", item.GetTag().(model.SymbolicPlcTag).SymbolicAddress)
		assert.True(t, item.IsReadable())
		assert.Equal(t, uint32(0x4040), browseOption(t, item, "group-id").GetUint32())
		assert.Equal(t, uint32(0x3e), browseOption(t, item, "offset").GetUint32())
		assert.Equal(t, uint32(2), browseOption(t, item, "size-in-bytes").GetUint32())
	}
}

// A pattern selects by name, case insensitively; an empty query is the same as "*".
func TestBrowse_patternsSelectByName(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	assert.Equal(t, []string{".INDEX7001", ".INDEX7002", ".INDEX7003", ".INDEX7004", ".INDEX7005",
		".INDEX7006", ".INDEX7007", ".INDEX7008", ".INDEX7009"}, browseNames(connection.filterSymbols(".index700?")))
	assert.Equal(t, []string{"MAIN.TN_SAYAC"}, browseNames(connection.filterSymbols("main.*")))
	assert.Len(t, connection.filterSymbols(""), 26)
	assert.Empty(t, connection.filterSymbols("NOSUCH*"))
}

// A symbol named in full comes back on its own, with the members of its function block as
// children. On TwinCAT 2 those members are typed with primitives the data type table doesn't
// hold; they are listed all the same.
func TestBrowse_aSymbolComesWithItsMembers(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	items := connection.filterSymbols("Main.Tn_Sayac")

	require.Len(t, items, 1)
	timer := items[0]
	assert.Equal(t, "MAIN.TN_SAYAC", timer.GetName())
	assert.Equal(t, "TON", dataTypeNameOf(timer))
	children := timer.GetChildren()
	for _, member := range []struct {
		name     string
		typeName string
		offset   uint32
	}{
		{"Q", "BOOL", 0x10},
		{"PT", "TIME", 0x0c},
		{"ET", "TIME", 0x14},
	} {
		child, ok := children[member.name]
		require.True(t, ok, "member %s", member.name)
		assert.Equal(t, member.name, child.GetName())
		assert.Equal(t, member.typeName, dataTypeNameOf(child))
		assert.Equal(t, "MAIN.TN_SAYAC."+member.name, child.GetTag().(model.SymbolicPlcTag).SymbolicAddress)
		assert.Equal(t, uint32(0x4040), browseOption(t, child, "group-id").GetUint32())
		assert.Equal(t, member.offset, browseOption(t, child, "offset").GetUint32())
		assert.Empty(t, child.GetChildren())
	}
}

// A member named in full comes back on its own, under the names the device uses.
func TestBrowse_aMemberComesOnItsOwn(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	items := connection.filterSymbols("main.tn_sayac.q")

	require.Len(t, items, 1)
	assert.Equal(t, "MAIN.TN_SAYAC.Q", items[0].GetName())
	assert.Equal(t, "BOOL", dataTypeNameOf(items[0]))
	assert.Equal(t, uint32(0x10), browseOption(t, items[0], "offset").GetUint32())
	assert.Nil(t, connection.filterSymbols("MAIN.TN_SAYAC.NOSUCHMEMBER"))
}

// An array reports its declared bounds, and its elements' type in the type name.
func TestBrowse_anArrayReportsItsBounds(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	items := connection.filterSymbols(".CURRENTPASSWORDS")

	require.Len(t, items, 1)
	assert.Equal(t, "ARRAY [0..7] OF STRING(20)", dataTypeNameOf(items[0]))
	arrayInfo := items[0].GetTag().(model.SymbolicPlcTag).ArrayInfo
	require.Len(t, arrayInfo, 1)
	assert.Equal(t, uint32(0), arrayInfo[0].GetLowerBound())
	assert.Equal(t, uint32(7), arrayInfo[0].GetUpperBound())
	assert.Empty(t, items[0].GetChildren())
}

// The interceptor decides which results are kept.
func TestBrowse_theInterceptorFilters(t *testing.T) {
	connection := connectionWithTwinCat2Tables(t)

	code, items := connection.BrowseQuery(t.Context(), func(item apiModel.PlcBrowseItem) bool {
		return dataTypeNameOf(item) == "TON"
	}, "timers", symbolicPlcQuery{query: "*"})

	assert.Equal(t, apiModel.PlcResponseCode_OK, code)
	assert.Equal(t, []string{"MAIN.TN_SAYAC"}, browseNames(items))
}
