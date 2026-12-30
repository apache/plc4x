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
	"context"
	"fmt"
	"runtime/debug"
	"strings"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/umas/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// maxTypeNestingDepth bounds how deeply the browser lists members of members, one level per
// member; structs a project nests stay well inside it. A struct which contains itself is cut off
// before that, see browseWalk.
const maxTypeNestingDepth = 16

// The members a browse query lists come from the type tables the device sends, where a struct may
// hold several members of the next struct type, level after level: without a bound the result grows
// exponentially with the depth even though no type contains itself. So listing a member costs its
// name plus browseCostPerMember (what a listed member takes besides its name, rounded up), plus
// browseCostPerDimension for every array dimension it reports (an array type may declare 255), and
// one query lists members for at most maxBrowseCost: about half a million members with short names,
// more than the largest projects declare in all their symbols together. The symbols themselves are
// always listed. These are the bounds the ADS browser uses.
const (
	browseCostPerMember    = 1024
	browseCostPerDimension = 64
	maxBrowseCost          = 512 << 20
)

// browseWalk is what one browse query keeps track of while it lists members.
type browseWalk struct {
	// left is what is left of the query's budget, and exhausted says that members were left out
	// because it ran out.
	left      int
	exhausted bool
	// expanding holds the struct types whose members are being listed on the way to the current
	// item: a struct among them contains itself, and is listed without its members again. Only the
	// path counts, the same type side by side in two members is ordinary.
	expanding map[uint16]bool
	// selfContaining says that a struct containing itself was cut off.
	selfContaining bool
}

// Browse lists the symbols of the PLC project. Ported from plc4j's UmasConnection.onBrowse, which
// hands out the whole symbol table for every query; here a query filters it by name, see
// TagHandler.ParseQuery.
func (c *Connection) Browse(ctx context.Context, browseRequest apiModel.PlcBrowseRequest) <-chan apiModel.PlcBrowseRequestResult {
	return c.BrowseWithInterceptor(ctx, browseRequest, func(apiModel.PlcBrowseItem) bool { return true })
}

func (c *Connection) BrowseWithInterceptor(ctx context.Context, browseRequest apiModel.PlcBrowseRequest, interceptor func(result apiModel.PlcBrowseItem) bool) <-chan apiModel.PlcBrowseRequestResult {
	result := make(chan apiModel.PlcBrowseRequestResult, 1)
	c.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(c.log, result, spiModel.NewDefaultPlcBrowseRequestResult(browseRequest, nil,
					errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		responseCodes := map[string]apiModel.PlcResponseCode{}
		results := map[string][]apiModel.PlcBrowseItem{}
		for _, queryName := range browseRequest.GetQueryNames() {
			code, items := c.browseQuery(ctx, interceptor, browseRequest.GetQuery(queryName))
			responseCodes[queryName] = code
			results[queryName] = items
		}
		utils.DeliverResult(c.log, result, spiModel.NewDefaultPlcBrowseRequestResult(browseRequest,
			spiModel.NewDefaultPlcBrowseResponse(browseRequest, results, responseCodes), nil))
	})
	return result
}

func (c *Connection) browseQuery(ctx context.Context, interceptor func(result apiModel.PlcBrowseItem) bool, query apiModel.PlcQuery) (apiModel.PlcResponseCode, []apiModel.PlcBrowseItem) {
	symbolQuery, ok := query.(SymbolQuery)
	if !ok {
		c.log.Warn().Type("query", query).Msg("Not a UMAS browse query")
		return apiModel.PlcResponseCode_INVALID_ADDRESS, nil
	}
	// The handshake normally downloads the dictionary; a browse on a connection whose download
	// failed retries it, the way plc4j's browse does.
	if err := c.ensureDataDictionary(ctx); err != nil {
		c.log.Error().Err(err).Msg("Can't browse without the data dictionary")
		return apiModel.PlcResponseCode_REMOTE_ERROR, nil
	}
	walk := &browseWalk{left: c.maxBrowseCost, expanding: map[uint16]bool{}}
	var items []apiModel.PlcBrowseItem
	for _, symbol := range c.session.symbols() {
		if !symbolQuery.Matches(strings.ToLower(symbol.GetValue())) {
			continue
		}
		// A symbol the interceptor drops has still cost the work of listing it, so its members stay
		// charged: the budget bounds the work as well as the result.
		item := c.buildBrowseItem(symbol.GetValue(), symbol.GetDataType(), 0, walk)
		if interceptor != nil && !interceptor(item) {
			continue
		}
		items = append(items, item)
	}
	if walk.exhausted {
		c.log.Warn().Str("query", query.GetQueryString()).Int("limitBytes", c.maxBrowseCost).
			Msg("The browse result lists only the first members: a query matching fewer symbols lists more of them")
	}
	if walk.selfContaining {
		c.log.Warn().Str("query", query.GetQueryString()).
			Msg("The data dictionary has a struct which contains itself: it is listed without its members where it does")
	}
	return apiModel.PlcResponseCode_OK, items
}

// buildBrowseItem describes one symbol (or one member of one), following its type into the array
// element type and struct members the dictionary knows about, at the given level of nesting and
// within what is left of the query's budget. Ported from plc4j's buildBrowseItem.
func (c *Connection) buildBrowseItem(name string, dataTypeId uint16, depth int, walk *browseWalk) apiModel.PlcBrowseItem {
	valueType := mapToPlcValueType(dataTypeId)
	var arrayInfo []apiModel.ArrayInfo
	children := map[string]apiModel.PlcBrowseItem{}

	if customType, known := c.session.customType(dataTypeId); known {
		if customType.isArray {
			// An array reports the type of its elements plus its bounds, so a caller sees
			// "array of DINT" rather than "unknown".
			valueType = c.resolveValueType(customType.elementTypeId, 0)
			arrayInfo = buildArrayInfo(customType.dimensions)
			children = c.buildStructChildren(customType.elementTypeId, depth, walk)
		} else {
			valueType = apiValues.Struct
			children = c.buildStructChildren(dataTypeId, depth, walk)
		}
	}

	return spiModel.NewDefaultPlcBrowseItem(
		NewTagWithType(name, valueType, arrayInfo),
		name,
		c.dataTypeName(dataTypeId),
		true, // every symbol of the dictionary is readable
		true, // and writable - plc4j says the same, the PLC is what refuses a write it doesn't like
		true, // subscribable, because subscriptions are emulated by polling the read path
		children,
		map[string]apiValues.PlcValue{},
	)
}

// resolveValueType is what a symbol of this type looks like to plc4x, following an array of arrays
// down to its element type. Ported from plc4j's resolveValueType.
func (c *Connection) resolveValueType(dataTypeId uint16, depth int) apiValues.PlcValueType {
	if depth >= maxTypeNestingDepth {
		return apiValues.RAW_BYTE_ARRAY
	}
	customType, known := c.session.customType(dataTypeId)
	if !known {
		return mapToPlcValueType(dataTypeId)
	}
	if !customType.isArray {
		return apiValues.Struct
	}
	return c.resolveValueType(customType.elementTypeId, depth+1)
}

// buildStructChildren describes the members of a struct type, for an item at the given level of
// nesting. A type which isn't a struct has none; so has a struct whose members are already being
// listed further up the path, and one nested too deeply. Members beyond the budget are left out.
func (c *Connection) buildStructChildren(dataTypeId uint16, depth int, walk *browseWalk) map[string]apiModel.PlcBrowseItem {
	children := map[string]apiModel.PlcBrowseItem{}
	if depth >= maxTypeNestingDepth {
		return children
	}
	customType, known := c.session.customType(dataTypeId)
	if !known || customType.isArray {
		return children
	}
	if walk.expanding[dataTypeId] {
		walk.selfContaining = true
		return children
	}
	walk.expanding[dataTypeId] = true
	defer delete(walk.expanding, dataTypeId)
	for _, field := range customType.fields {
		cost := browseCostPerMember + len(field.GetValue())
		if memberType, known := c.session.customType(field.GetDataType()); known && memberType.isArray {
			cost += browseCostPerDimension * len(memberType.dimensions)
		}
		if cost > walk.left {
			walk.exhausted = true
			break
		}
		walk.left -= cost
		children[field.GetValue()] = c.buildBrowseItem(field.GetValue(), field.GetDataType(), depth+1, walk)
	}
	return children
}

// buildArrayInfo turns the dimensions of an array type into what plc4x calls array info.
//
// The bounds are what the dictionary says, and both are inclusive, so GetSize counts them the
// same way plc4j does. They are marked as ranges because the device declared them as arrays -
// that is what tells a consumer to expect a list rather than a value - and the declared start
// index is also the base, so an address written with the PLC's own indices lines up with it.
func buildArrayInfo(dimensions []readWriteModel.UmasArrayDimension) []apiModel.ArrayInfo {
	if len(dimensions) == 0 {
		return nil
	}
	arrayInfo := make([]apiModel.ArrayInfo, 0, len(dimensions))
	for _, dimension := range dimensions {
		arrayInfo = append(arrayInfo, &spiModel.DefaultArrayInfo{
			LowerBound: dimension.GetStartIndex(),
			UpperBound: dimension.GetUpperBound(),
			Base:       dimension.GetStartIndex(),
			Range:      true,
		})
	}
	return arrayInfo
}

// dataTypeName is what to call this type in a browse result: the name the project gave it for a
// custom type, the UMAS type name for a primitive, and the raw id for a type id the dictionary has
// nothing to say about.
func (c *Connection) dataTypeName(dataTypeId uint16) string {
	if customType, known := c.session.customType(dataTypeId); known && customType.name != "" {
		return customType.name
	}
	if dataType, ok := resolveDataType(dataTypeId); ok {
		return dataType.String()
	}
	return fmt.Sprintf("UNKNOWN(%d)", dataTypeId)
}
