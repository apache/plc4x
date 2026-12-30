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

package umas

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/umas/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// countBrowseItems counts the items of a browse result, members included.
func countBrowseItems(items []apiModel.PlcBrowseItem) int {
	count := 0
	for _, item := range items {
		count++
		count += countBrowseItems(childrenOf(item))
	}
	return count
}

// nameBytes adds up the names of a browse result, members included.
func nameBytes(items []apiModel.PlcBrowseItem) int {
	total := 0
	for _, item := range items {
		total += len(item.GetName())
		total += nameBytes(childrenOf(item))
	}
	return total
}

func childrenOf(item apiModel.PlcBrowseItem) []apiModel.PlcBrowseItem {
	children := make([]apiModel.PlcBrowseItem, 0, len(item.GetChildren()))
	for _, child := range item.GetChildren() {
		children = append(children, child)
	}
	return children
}

// withTypeChain gives the connection one symbol of a struct type with fanOut members of the next
// struct type, levels types deep, the last of which holds DINTs: no type contains itself, yet the
// symbol has fanOut + fanOut^2 + ... + fanOut^levels members.
func withTypeChain(connection *Connection, levels int, fanOut int, memberName func(int) string) {
	firstTypeId := customTypeIdBase + 100
	for level := range levels {
		memberType := firstTypeId + uint16(level) + 1
		if level == levels-1 {
			memberType = typeIdDint
		}
		var members []readWriteModel.UmasUDTDefinition
		for i := range fanOut {
			members = append(members, readWriteModel.NewUmasUDTDefinition(memberType, 0, 0, 0, memberName(i)))
		}
		connection.session.setStructType(firstTypeId+uint16(level), fmt.Sprintf("ST_%d", level), members)
	}
	connection.session.setSymbols([]readWriteModel.UmasUnlocatedVariableReference{
		readWriteModel.NewUmasUnlocatedVariableReference(firstTypeId, 2, 0, 0, 0, "g_x"),
	})
}

func shortMemberName(i int) string { return fmt.Sprintf("m%d", i) }

// browseBoundedly runs a browse query on the connection and fails the test if it does not finish in
// time, so that a browse building an exponential result fails rather than hangs.
func browseBoundedly(t *testing.T, connection *Connection, pattern string) []apiModel.PlcBrowseItem {
	t.Helper()
	query, err := NewTagHandler().ParseQuery(pattern)
	require.NoError(t, err)
	var items []apiModel.PlcBrowseItem
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, items = connection.browseQuery(testutils.TestContext(t), nil, query)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the browse did not finish")
	}
	return items
}

// A type table that fans out lists members up to the budget of the query instead of building every
// path through it. The budget is cut down here so the test stays small; the default holds about
// half a million members.
func TestBrowser_TypeTableFanningOutIsBounded(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	// Four members of the next type, eight types deep: 87380 members.
	withTypeChain(connection, 8, 4, shortMemberName)
	const listable = 100
	connection.maxBrowseCost = listable * (browseCostPerMember + len("m0"))

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1, "the symbol itself is always listed")
	assert.Equal(t, "g_x", items[0].GetName())
	count := countBrowseItems(items)
	assert.LessOrEqual(t, count, 1+listable)
	assert.Greater(t, count, 1, "members are listed until the budget runs out")
}

// Within the budget every member is listed, however the members are spread over the levels.
func TestBrowser_MembersWithinTheBudgetAreAllListed(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	withTypeChain(connection, 8, 4, shortMemberName)

	items := browseBoundedly(t, connection, "g_x")
	require.Len(t, items, 1)
	assert.Equal(t, 1+87380, countBrowseItems(items))
}

// Every listed member costs its name too, so long names use up the budget with fewer members.
func TestBrowser_LongMemberNamesCountAgainstTheBudget(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	withTypeChain(connection, 4, 8, func(i int) string { return fmt.Sprintf("%d%s", i, strings.Repeat("m", 4095)) })
	connection.maxBrowseCost = 64 * (browseCostPerMember + 4096)

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	assert.LessOrEqual(t, nameBytes(items)-len("g_x"), connection.maxBrowseCost)
	assert.LessOrEqual(t, countBrowseItems(items), 1+64)
}

// A struct that contains itself is listed once on its path, without its members the second time,
// rather than over and over until the nesting limit: with several members of itself that would be
// exponential too.
func TestBrowser_StructContainingItselfIsNotExpandedAgain(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	recursive := customTypeIdBase + 9
	connection.session.setStructType(recursive, "RECURSIVE", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(recursive, 0, 0, 0, "left"),
		readWriteModel.NewUmasUDTDefinition(recursive, 0, 0, 0, "right"),
		readWriteModel.NewUmasUDTDefinition(typeIdDint, 0, 0, 0, "value"),
	})
	connection.session.setSymbols([]readWriteModel.UmasUnlocatedVariableReference{
		readWriteModel.NewUmasUnlocatedVariableReference(recursive, 2, 0, 0, 0, "g_tree"),
	})

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	children := items[0].GetChildren()
	require.Len(t, children, 3)
	assert.Equal(t, 0, len(children["left"].GetChildren()))
	assert.Equal(t, 0, len(children["right"].GetChildren()))
	assert.Equal(t, 4, countBrowseItems(items))
}

// The same goes for structs that contain each other, also through an array.
func TestBrowser_StructsContainingEachOtherAreNotExpandedAgain(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	first, second, arrayOfFirst := customTypeIdBase+9, customTypeIdBase+10, customTypeIdBase+11
	connection.session.setStructType(first, "FIRST", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(second, 0, 0, 0, "second"),
	})
	connection.session.setStructType(second, "SECOND", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(arrayOfFirst, 0, 0, 0, "firsts"),
	})
	connection.session.setArrayType(arrayOfFirst, "FIRSTS", first, []readWriteModel.UmasArrayDimension{
		readWriteModel.NewUmasArrayDimension(0, 3),
	})
	connection.session.setSymbols([]readWriteModel.UmasUnlocatedVariableReference{
		readWriteModel.NewUmasUnlocatedVariableReference(first, 2, 0, 0, 0, "g_first"),
	})

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	secondItem := items[0].GetChildren()["second"]
	require.NotNil(t, secondItem)
	firsts := secondItem.GetChildren()["firsts"]
	require.NotNil(t, firsts)
	assert.Equal(t, 0, len(firsts.GetChildren()), "the element type is already being listed further up")
	assert.Equal(t, 3, countBrowseItems(items))
}

// A type that two members use side by side is not one that contains itself: both list its members.
func TestBrowser_TypeUsedTwiceSideBySideIsListedTwice(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	inner, outer := customTypeIdBase+9, customTypeIdBase+10
	connection.session.setStructType(inner, "INNER", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(typeIdDint, 0, 0, 0, "value"),
	})
	connection.session.setStructType(outer, "OUTER", []readWriteModel.UmasUDTDefinition{
		readWriteModel.NewUmasUDTDefinition(inner, 0, 0, 0, "a"),
		readWriteModel.NewUmasUDTDefinition(inner, 4, 0, 0, "b"),
	})
	connection.session.setSymbols([]readWriteModel.UmasUnlocatedVariableReference{
		readWriteModel.NewUmasUnlocatedVariableReference(outer, 2, 0, 0, 0, "g_outer"),
	})

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	assert.Len(t, items[0].GetChildren()["a"].GetChildren(), 1)
	assert.Len(t, items[0].GetChildren()["b"].GetChildren(), 1)
}

// Every level of nesting counts once against the nesting limit, so structs nested as deep as the
// limit are listed to the bottom.
func TestBrowser_ListsStructsNestedToTheLimit(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	withTypeChain(connection, maxTypeNestingDepth, 1, shortMemberName)

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	assert.Equal(t, 1+maxTypeNestingDepth, countBrowseItems(items))
}

// A symbol the interceptor drops has cost the work of listing its members all the same: every
// symbol of a query draws on the one budget, whether it is kept or not.
func TestBrowser_DroppedSymbolsStillDrawOnTheBudget(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	withTypeChain(connection, 8, 4, shortMemberName)
	firstTypeId := customTypeIdBase + 100
	var symbols []readWriteModel.UmasUnlocatedVariableReference
	for i := range 50 {
		symbols = append(symbols, readWriteModel.NewUmasUnlocatedVariableReference(firstTypeId, 2, 0, 0, 0, fmt.Sprintf("g_%02d", i)))
	}
	connection.session.setSymbols(symbols)
	const listable = 100
	connection.maxBrowseCost = listable * (browseCostPerMember + len("m0"))

	query, err := NewTagHandler().ParseQuery("*")
	require.NoError(t, err)
	built := 0
	_, items := connection.browseQuery(testutils.TestContext(t), func(item apiModel.PlcBrowseItem) bool {
		built += countBrowseItems([]apiModel.PlcBrowseItem{item}) - 1
		return false
	}, query)
	assert.Empty(t, items)
	assert.LessOrEqual(t, built, listable)
}

// Every array dimension a member reports costs too: an array type may declare 255 of them.
func TestBrowser_ArrayDimensionsCountAgainstTheBudget(t *testing.T) {
	connection, _ := newConnectedConnection(t)
	arrayType, structType := customTypeIdBase+9, customTypeIdBase+10
	dimensions := make([]readWriteModel.UmasArrayDimension, 255)
	for i := range dimensions {
		dimensions[i] = readWriteModel.NewUmasArrayDimension(0, 1)
	}
	connection.session.setArrayType(arrayType, "WIDE", typeIdDint, dimensions)
	var members []readWriteModel.UmasUDTDefinition
	for i := range 50 {
		members = append(members, readWriteModel.NewUmasUDTDefinition(arrayType, 0, 0, 0, fmt.Sprintf("m%02d", i)))
	}
	connection.session.setStructType(structType, "HOLDER", members)
	connection.session.setSymbols([]readWriteModel.UmasUnlocatedVariableReference{
		readWriteModel.NewUmasUnlocatedVariableReference(structType, 2, 0, 0, 0, "g_holder"),
	})
	connection.maxBrowseCost = 10 * (browseCostPerMember + len("m00") + 255*browseCostPerDimension)

	items := browseBoundedly(t, connection, "*")
	require.Len(t, items, 1)
	children := items[0].GetChildren()
	assert.Equal(t, 10, len(children))
	for _, child := range children {
		assert.Len(t, child.GetTag().GetArrayInfo(), 255)
	}
}
