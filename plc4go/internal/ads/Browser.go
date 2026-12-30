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
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

func (m *Connection) BrowseRequestBuilder() apiModel.PlcBrowseRequestBuilder {
	return spiModel.NewDefaultPlcBrowseRequestBuilder(m.GetPlcTagHandler(), m)
}

func (m *Connection) Browse(ctx context.Context, browseRequest apiModel.PlcBrowseRequest) <-chan apiModel.PlcBrowseRequestResult {
	return m.BrowseWithInterceptor(ctx, browseRequest, func(result apiModel.PlcBrowseItem) bool {
		return true
	})
}

func (m *Connection) BrowseWithInterceptor(ctx context.Context, browseRequest apiModel.PlcBrowseRequest, interceptor func(result apiModel.PlcBrowseItem) bool) <-chan apiModel.PlcBrowseRequestResult {
	result := make(chan apiModel.PlcBrowseRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcBrowseRequestResult(browseRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		responseCodes := map[string]apiModel.PlcResponseCode{}
		results := map[string][]apiModel.PlcBrowseItem{}
		for _, queryName := range browseRequest.GetQueryNames() {
			query := browseRequest.GetQuery(queryName)
			responseCodes[queryName], results[queryName] = m.BrowseQuery(ctx, interceptor, queryName, query)
		}
		browseResponse := spiModel.NewDefaultPlcBrowseResponse(browseRequest, results, responseCodes)
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcBrowseRequestResult(browseRequest, browseResponse, nil))
	})
	return result
}

func (m *Connection) BrowseQuery(_ context.Context, interceptor func(result apiModel.PlcBrowseItem) bool, _ string, query apiModel.PlcQuery) (apiModel.PlcResponseCode, []apiModel.PlcBrowseItem) {
	if m.driverContext.skipSymbolAndDataTypeTables {
		// Browsing lists the symbol table, which was not loaded. Saying so is clearer than an
		// empty result, which would look like a device without any symbols.
		m.log.Warn().Msg("Cannot browse: the symbol table was not loaded (load-symbol-and-data-type-tables=false)")
		return apiModel.PlcResponseCode_UNSUPPORTED, nil
	}
	switch query := query.(type) {
	case SymbolicPlcQuery:
		return m.executeSymbolicAddressQuery(query, interceptor)
	default:
		return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
	}
}

func (m *Connection) executeSymbolicAddressQuery(query SymbolicPlcQuery, interceptor func(result apiModel.PlcBrowseItem) bool) (apiModel.PlcResponseCode, []apiModel.PlcBrowseItem) {
	// Process the data type and symbol tables to produce the response.
	tags := m.filterSymbols(query.GetSymbolicAddressPattern())
	if interceptor == nil {
		return apiModel.PlcResponseCode_OK, tags
	}
	var accepted []apiModel.PlcBrowseItem
	for _, tag := range tags {
		if interceptor(tag) {
			accepted = append(accepted, tag)
		}
	}
	return apiModel.PlcResponseCode_OK, accepted
}

// filterSymbols answers a browse query from the symbol and data type tables.
//
// An empty query, or one with a '*' (any run of characters) or a '?' (exactly one), selects the
// symbols whose names match it, case insensitively; "*" lists them all, which is what plc4j's
// browse returns. Any other query is the address of one symbol or of one member of a symbol, and
// selects that. Either way each result carries its members, recursively, as children.
func (m *Connection) filterSymbols(filterExpression string) []apiModel.PlcBrowseItem {
	budget := &browseBudget{left: maxBrowseCost}
	defer func() {
		if budget.exhausted {
			m.log.Warn().Str("query", filterExpression).Int("limitBytes", maxBrowseCost).
				Msg("The browse result lists only the first members: browse a symbol or a member to list the rest")
		}
	}()
	if filterExpression == "" || strings.ContainsAny(filterExpression, "*?") {
		return m.matchSymbols(filterExpression, budget)
	}
	addressSegments := strings.Split(filterExpression, ".")

	// The symbol name consists of the first two segments of the address
	// Some addresses only have one segment, so in that case we'll simply use that.
	symbolName := addressSegments[0]
	remainingSegments := addressSegments[1:]
	if len(addressSegments) > 1 {
		symbolName = symbolName + "." + remainingSegments[0]
		remainingSegments = remainingSegments[1:]
	}

	symbol, ok := m.driverContext.lookupSymbol(symbolName)
	if !ok {
		// Couldn't find the base symbol
		return nil
	}
	dataType, ok := m.driverContext.lookupDataType(symbol.GetDataTypeName())
	if !ok {
		m.log.Debug().Str("symbol", symbol.GetName()).Str("dataType", symbol.GetDataTypeName()).Msg("Couldn't find the data type of the symbol")
		return nil
	}
	// Report the names the device uses, whatever spelling the query had.
	address := symbol.GetName()
	typeName := symbol.GetDataTypeName()
	offset := symbol.GetOffset()
	comment := symbol.GetComment()
	for _, segment := range remainingSegments {
		child, ok := m.driverContext.childByName(dataType, segment)
		if !ok {
			// Couldn't find a member with this name.
			return nil
		}
		childDataType, ok := m.driverContext.lookupDataType(child.GetSecondaryName())
		if !ok {
			m.log.Debug().Str("member", child.GetMainName()).Str("dataType", child.GetSecondaryName()).Msg("Couldn't find the data type of the member")
			return nil
		}
		address = address + "." + child.GetMainName()
		offset += child.GetOffset()
		comment = child.GetComment()
		typeName = child.GetSecondaryName()
		dataType = childDataType
	}
	return []apiModel.PlcBrowseItem{
		m.browseItem(address, address, typeName, dataType, symbol.GetGroup(), offset, !symbol.GetFlagReadOnly(), comment, 0, budget),
	}
}

// matchSymbols lists the symbols whose names match a pattern, in name order.
func (m *Connection) matchSymbols(pattern string, budget *browseBudget) []apiModel.PlcBrowseItem {
	if pattern == "" {
		pattern = "*"
	}
	var expression strings.Builder
	expression.WriteString("(?i)^")
	for _, patternRune := range pattern {
		switch patternRune {
		case '*':
			expression.WriteString(".*")
		case '?':
			expression.WriteString(".")
		default:
			expression.WriteString(regexp.QuoteMeta(string(patternRune)))
		}
	}
	expression.WriteString("$")
	matcher, err := regexp.Compile(expression.String())
	if err != nil {
		m.log.Debug().Err(err).Str("query", pattern).Msg("Couldn't compile the browse query")
		return nil
	}
	var symbols []driverModel.AdsSymbolTableEntry
	for name, symbol := range m.driverContext.getSymbolTable() {
		if matcher.MatchString(name) {
			symbols = append(symbols, symbol)
		}
	}
	slices.SortFunc(symbols, func(a, b driverModel.AdsSymbolTableEntry) int {
		return strings.Compare(a.GetName(), b.GetName())
	})
	var items []apiModel.PlcBrowseItem
	for _, symbol := range symbols {
		dataType, ok := m.driverContext.lookupDataType(symbol.GetDataTypeName())
		if !ok {
			m.log.Debug().Str("symbol", symbol.GetName()).Str("dataType", symbol.GetDataTypeName()).Msg("Couldn't find the data type of the symbol")
			continue
		}
		items = append(items, m.browseItem(symbol.GetName(), symbol.GetName(), symbol.GetDataTypeName(), dataType, symbol.GetGroup(),
			symbol.GetOffset(), !symbol.GetFlagReadOnly(), symbol.GetComment(), 0, budget))
	}
	return items
}

// The members a browse query lists come from the data type table the device uploads, where a type
// may hold several members of the next type, level after level: without a bound the result grows
// exponentially with the depth even though no type contains itself, and each member's address
// repeats the names above it, which may be 64 KiB each. So listing a member costs its address plus
// browseCostPerMember (a listed member takes about 860 bytes besides its address), and one query
// lists members for at most maxBrowseCost: about half a million members with short names, more than
// the largest programs declare in all their symbols together. The symbols themselves are always
// listed.
const (
	browseCostPerMember = 1024
	maxBrowseCost       = 512 << 20
)

// browseBudget is what is left of a browse query's cost, and whether it ran out.
type browseBudget struct {
	left      int
	exhausted bool
}

// browseItem describes a symbol or a member at the given address, under the type name the device
// declared it with, and with the members of a struct as children. The options are the ones
// plc4j's browse returns: the comment, and where the value is kept (index group, index offset
// and size in bytes), so it can also be read by direct address.
//
// The members of an array's elements are not listed: they are only addressed through an element,
// and the data type name says what the elements are. Members beyond the budget are left out.
func (m *Connection) browseItem(address string, name string, typeName string, dataType driverModel.AdsDataTypeTableEntry, indexGroup uint32, indexOffset uint32, writable bool, comment string, depth uint16, budget *browseBudget) apiModel.PlcBrowseItem {
	var arrayInfo []apiModel.ArrayInfo
	for _, ai := range dataType.GetArrayInfo() {
		arrayInfo = append(arrayInfo, &spiModel.DefaultArrayInfo{
			LowerBound: ai.GetLowerBound(),
			UpperBound: ai.GetUpperBound(),
			// The device declared this an array, which is what Range records; without it the shape
			// rule reads the dimension as a bare index and reports the array as a scalar. The
			// declared lower bound is also the base, so an address using the PLC's own indices
			// lines up with it.
			Base:  ai.GetLowerBound(),
			Range: true,
		})
	}
	children := map[string]apiModel.PlcBrowseItem{}
	if len(arrayInfo) == 0 && depth < m.browseDepth() {
		for _, child := range dataType.GetChildren() {
			childDataType, ok := m.driverContext.lookupDataType(child.GetSecondaryName())
			if !ok {
				m.log.Debug().Str("member", child.GetMainName()).Str("dataType", child.GetSecondaryName()).Msg("Couldn't find the data type of the member")
				continue
			}
			childAddress := address + "." + child.GetMainName()
			cost := browseCostPerMember + len(childAddress)
			if cost > budget.left {
				budget.exhausted = true
				break
			}
			budget.left -= cost
			children[child.GetMainName()] = m.browseItem(childAddress, child.GetMainName(), child.GetSecondaryName(), childDataType,
				indexGroup, indexOffset+child.GetOffset(), writable, child.GetComment(), depth+1, budget)
		}
	}
	options := map[string]apiValues.PlcValue{
		"comment":       spiValues.NewPlcSTRING(comment),
		"group-id":      spiValues.NewPlcUDINT(indexGroup),
		"offset":        spiValues.NewPlcUDINT(indexOffset),
		"size-in-bytes": spiValues.NewPlcUDINT(dataType.GetSize()),
	}
	return spiModel.NewDefaultPlcBrowseItem(
		model.SymbolicPlcTag{
			PlcTag:          model.PlcTag{ArrayInfo: arrayInfo},
			SymbolicAddress: address,
		},
		name,
		typeName,
		true,
		writable,
		true,
		children,
		options,
	)
}

// browseDepth is how deep browsing follows nested structs: as deep as the data type table is
// parsed, so a type the table holds is also browsed in full.
func (m *Connection) browseDepth() uint16 {
	if m.maxDataTypeTableDepth == 0 {
		return defaultMaxDataTypeTableDepth
	}
	return m.maxDataTypeTableDepth
}
