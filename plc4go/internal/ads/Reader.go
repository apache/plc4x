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
	"encoding/binary"
	"fmt"
	"math"
	"runtime/debug"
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

func (m *Connection) ReadRequestBuilder() apiModel.PlcReadRequestBuilder {
	return spiModel.NewDefaultPlcReadRequestBuilder(m.GetPlcTagHandler(), m)
}

func (m *Connection) Read(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
	m.log.Trace().Msg("Reading")
	result := make(chan apiModel.PlcReadRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		if len(readRequest.GetTagNames()) <= 1 {
			m.singleRead(ctx, readRequest, result)
		} else {
			m.multiRead(ctx, readRequest, result)
		}
	})
	return result
}

func (m *Connection) singleRead(ctx context.Context, readRequest apiModel.PlcReadRequest, result chan apiModel.PlcReadRequestResult) {
	if len(readRequest.GetTagNames()) != 1 {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.New("this part of the ads driver only supports single-item requests")))
		m.log.Debug().Int("nTags", len(readRequest.GetTagNames())).Msg("this part of the ads driver only supports single-item requests. Got nTags tags")
		return
	}

	// Here we can be sure that we're only handling a single request.
	tagName := readRequest.GetTagNames()[0]
	tag := readRequest.GetTag(tagName)
	directAdsTag, err := m.directTagFor(ctx, tag)
	if err != nil {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.Wrap(err, "invalid tag item type")))
		m.log.Debug().Type("tag", tag).Msg("Invalid tag item type")
		return
	}

	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		response, err := m.ExecuteAdsReadRequest(ctx, directAdsTag.IndexGroup, directAdsTag.IndexOffset, directAdsTag.TransferSizeInBytes())
		if err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
				readRequest,
				nil,
				errors.Wrap(err, "got error executing the read request"),
			))
			return
		}

		if response.GetErrorCode() != 0x00000000 {
			// TODO: Handle this ...
		}

		rb := utils.NewReadBufferByteBased(response.GetData(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
		responseCodes := map[string]apiModel.PlcResponseCode{}
		plcValues := map[string]apiValues.PlcValue{}
		for _, tagName := range readRequest.GetTagNames() {
			m.log.Debug().Str("tagName", tagName).Msg("get a tag from request with name")
			// Try to parse the value
			plcValue, err := m.parsePlcValue(directAdsTag.DataType, directAdsTag.DecodeArrayInfo(), rb)
			if err != nil {
				m.log.Error().Err(err).Msg("Error parsing plc value")
				responseCodes[tagName] = apiModel.PlcResponseCode_INTERNAL_ERROR
			} else {
				plcValues[tagName] = plcValue
				responseCodes[tagName] = apiModel.PlcResponseCode_OK
			}
		}
		// Return the response to the caller.
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
			readRequest,
			spiModel.NewDefaultPlcReadResponse(readRequest, responseCodes, plcValues),
			nil,
		))
	})
}

func (m *Connection) multiRead(ctx context.Context, readRequest apiModel.PlcReadRequest, result chan apiModel.PlcReadRequestResult) {
	tagNames, directAdsTags, unresolved := m.resolveMultiReadTags(ctx, readRequest)
	if len(tagNames) == 0 {
		// Nothing to ask the device for: every tag already has its answer.
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
			readRequest,
			spiModel.NewDefaultPlcReadResponse(readRequest, unresolved, map[string]apiValues.PlcValue{}),
			nil,
		))
		return
	}

	// Calculate the expected size of the response data: a status code and the payload per tag.
	expectedResponseDataSize := uint32(0)
	requestItems := make([]driverModel.AdsMultiRequestItem, 0, len(tagNames))
	for _, tagName := range tagNames {
		directAdsTag := directAdsTags[tagName]
		// How many bytes this tag transfers, which the resolved tag knows: the whole of what its
		// type declares, or just the part the address selected out of it. Reading it from the
		// request tag's own selection instead double-counted a symbolic selection, whose declared
		// type is already the whole array.
		size := directAdsTag.TransferSizeInBytes()
		expectedResponseDataSize += 4 + size
		requestItems = append(requestItems, driverModel.NewAdsMultiRequestItemRead(directAdsTag.IndexGroup, directAdsTag.IndexOffset, size))
	}

	response, err := m.ExecuteAdsReadWriteRequest(ctx, uint32(driverModel.ReservedIndexGroups_ADSIGRP_MULTIPLE_READ), uint32(len(tagNames)), expectedResponseDataSize, requestItems, nil)
	if err != nil {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
			readRequest,
			nil,
			errors.Wrap(err, "error executing multi-item read request"),
		))
		return
	}

	responseCodes, plcValues := m.decodeMultiReadResponse(tagNames, directAdsTags, response.GetData())
	for tagName, code := range unresolved {
		responseCodes[tagName] = code
	}

	// Return the response to the caller.
	utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
		readRequest,
		spiModel.NewDefaultPlcReadResponse(readRequest, responseCodes, plcValues),
		nil,
	))
}

// resolveMultiReadTags resolves the tags of a multi-item read. A tag that does not resolve - a
// symbol the device's table does not have, say one a new program removed or renamed - gets
// INVALID_ADDRESS in unresolved and is left out of the request, instead of failing the whole read:
// the other tags are still read. tagNames keeps the request order of the tags that resolved.
func (m *Connection) resolveMultiReadTags(ctx context.Context, readRequest apiModel.PlcReadRequest) ([]string, map[string]*model.DirectPlcTag, map[string]apiModel.PlcResponseCode) {
	var tagNames []string
	directAdsTags := map[string]*model.DirectPlcTag{}
	unresolved := map[string]apiModel.PlcResponseCode{}
	for _, tagName := range readRequest.GetTagNames() {
		directAdsTag, err := m.directTagFor(ctx, readRequest.GetTag(tagName))
		if err != nil {
			m.log.Debug().Err(err).Str("tagName", tagName).Msg("tag not resolved, it is answered with INVALID_ADDRESS")
			unresolved[tagName] = apiModel.PlcResponseCode_INVALID_ADDRESS
			continue
		}
		tagNames = append(tagNames, tagName)
		directAdsTags[tagName] = directAdsTag
	}
	return tagNames, directAdsTags, unresolved
}

// decodeMultiReadResponse splits the answer to a sum read (ADSIGRP_MULTIPLE_READ): a return code
// per item, then the data of every item, in the order they were asked for. An item keeps a slot of
// the size it asked for even when it failed - TwinCAT 2 and 3 fill it with zeros - so the next item
// always starts that many bytes further on: after a failed item, after one that could not be
// decoded, and after a value that took fewer bytes than its slot.
func (m *Connection) decodeMultiReadResponse(tagNames []string, directAdsTags map[string]*model.DirectPlcTag, data []byte) (map[string]apiModel.PlcResponseCode, map[string]apiValues.PlcValue) {
	rb := utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))

	// Read in the response codes first.
	responseCodes := map[string]apiModel.PlcResponseCode{}
	plcValues := map[string]apiValues.PlcValue{}
	for _, tagName := range tagNames {
		returnCodeValue, err := rb.ReadUint32("returnCode", 32)
		if err != nil {
			responseCodes[tagName] = apiModel.PlcResponseCode_INTERNAL_ERROR
		} else if returnCodeValue != 0x00000000 {
			// TODO: Correctly handle this.
			responseCodes[tagName] = apiModel.PlcResponseCode_REMOTE_ERROR
		} else {
			responseCodes[tagName] = apiModel.PlcResponseCode_OK
		}
	}

	// Parse the plc values of the items that were ok, each from its own slot.
	for _, tagName := range tagNames {
		directAdsTag := directAdsTags[tagName]
		nextSlot := rb.GetPos() + directAdsTag.TransferSizeInBytes()
		if responseCodes[tagName] == apiModel.PlcResponseCode_OK {
			m.log.Debug().Str("tagName", tagName).Msg("get a tag from request with name")
			plcValue, err := m.parsePlcValue(directAdsTag.DataType, directAdsTag.DecodeArrayInfo(), rb)
			if err != nil {
				m.log.Error().Err(err).Msg("Error parsing plc value")
				responseCodes[tagName] = apiModel.PlcResponseCode_INTERNAL_ERROR
			} else {
				plcValues[tagName] = plcValue
			}
		}
		rb.Reset(nextSlot) // whatever this item did, the next one starts after its slot
	}
	return responseCodes, plcValues
}

// arrayItemTypeFor is the type of one element of a shape being decoded or encoded.
//
// A declared array names its element type in its own name ("ARRAY [0..9] OF DINT"), and that is
// where the shape usually comes from. A shape can also come from the address instead - a
// selection out of a location whose type is already the element type, as every direct array tag
// is ("0x4020/0[0..3]:DINT" resolves to DINT). Such a type names no element type because it *is*
// the element type, which is what the fallback says.
func (m *Connection) arrayItemTypeFor(dataType driverModel.AdsDataTypeTableEntry) (driverModel.AdsDataTypeTableEntry, error) {
	name := dataType.GetSecondaryName()
	// TwinCAT3 writes the whole declaration into the secondary name, so the element type is what
	// follows " OF ". TwinCAT2 puts the declaration in the main name and leaves the element type
	// alone in the secondary one, so there is nothing to strip.
	itemTypeName := name
	if separator := strings.Index(name, " OF "); separator >= 0 {
		itemTypeName = name[separator+4:]
	}
	// The element of an ARRAY [..] OF STRING(n) is one of the primitives TwinCAT2 leaves out of
	// the table, so the lookup has to be the one that synthesizes those.
	if itemType, ok := m.driverContext.lookupDataType(itemTypeName); ok {
		return itemType, nil
	}
	// Nothing named an element type, which is the address-derived shape the doc comment
	// describes: the type is already the element type.
	if !strings.Contains(name, " OF ") {
		return dataType, nil
	}
	return nil, fmt.Errorf("couldn't resolve array item type %s", itemTypeName)
}

func (m *Connection) parsePlcValue(dataType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased) (apiValues.PlcValue, error) {
	ctx := context.TODO()
	// Decode the data according to the information from the request
	// Based on the AdsDataTypeTableEntry in tag.DataType() parse the data
	if len(arrayInfo) > 0 {
		// This is an Array/List type.
		curArrayInfo := arrayInfo[0]
		arrayItemType, err := m.arrayItemTypeFor(dataType)
		if err != nil {
			return nil, err
		}
		var plcValues []apiValues.PlcValue
		for i := uint32(0); i < curArrayInfo.GetNumElements(); i++ {
			restArrayInfo := arrayInfo[1:]
			plcValue, err := m.parsePlcValue(arrayItemType, restArrayInfo, rb)
			if err != nil {
				return nil, errors.Wrap(err, "error decoding list item")
			}
			plcValues = append(plcValues, plcValue)
		}
		return spiValues.NewPlcList(plcValues), nil
	}
	// An enum, alias or subrange is decoded as the type it names: a struct alias as the struct.
	dataType = m.driverContext.underlyingType(dataType)
	if len(dataType.GetChildren()) > 0 || isEmptyStruct(dataType) {
		return m.parseStruct(dataType, rb)
	}
	// This is a primitive type.
	valueType, stringLength := m.getPlcValueForAdsDataTypeTableEntry(dataType)
	if valueType == apiValues.NULL {
		return nil, errors.Errorf("error converting %s into plc4x plc-value type", dataType.GetMainName())
	}
	adsValueType, ok := apiValues.PlcValueTypeByName(valueType.String())
	if !ok {
		return nil, errors.Errorf("error converting plc4x plc-value type %s into ads plc-value type", valueType.String())
	}
	return driverModel.DataItemParseWithBuffer(ctx, rb, adsValueType, stringLength)
}

// notStoredInTheStruct is the offset of a member that has no place in the struct's memory, such as
// a property; there is nothing to read for it.
const notStoredInTheStruct = math.MaxUint32

// parseStruct decodes a struct, each member from its own offset. Members do not have to follow
// one another: the members of a UNION all start at offset 0, and a member that is a bit
// (ST_Bits.Bit_3 : BIT) has its offset counted in bits. Afterwards the buffer stands at the end of
// the struct, padding included, which is where the next element of an array of them begins.
func (m *Connection) parseStruct(dataType driverModel.AdsDataTypeTableEntry, rb utils.ReadBufferByteBased) (apiValues.PlcValue, error) {
	plcValues := map[string]apiValues.PlcValue{}
	var memberOrder []string
	startPos := rb.GetPos()
	end := startPos + dataType.GetSize()
	for _, child := range dataType.GetChildren() {
		childName := child.GetMainName()
		if child.GetOffset() == notStoredInTheStruct {
			continue
		}
		if child.GetFlagBitValues() {
			byteOffset, bit := child.GetOffset()/8, child.GetOffset()%8
			rb.Reset(startPos + byteOffset)
			containing, err := rb.ReadByte("")
			if err != nil {
				return nil, errors.Wrapf(err, "error parsing bit %s of type %s", childName, dataType.GetMainName())
			}
			plcValues[childName] = spiValues.NewPlcBOOL(containing&(1<<bit) != 0)
			memberOrder = append(memberOrder, childName)
			end = max(end, startPos+byteOffset+1)
			continue
		}
		childDataType, ok := m.driverContext.lookupDataType(child.GetSecondaryName())
		if !ok {
			return nil, errors.Errorf("couldn't find data type named %s for property %s of type %s", child.GetSecondaryName(), childName, dataType.GetMainName())
		}
		rb.Reset(startPos + child.GetOffset())
		childValue, err := m.parsePlcValue(childDataType, childDataType.GetArrayInfo(), rb)
		if err != nil {
			return nil, errors.Wrapf(err, "error parsing property %s of type %s", childName, dataType.GetMainName())
		}
		plcValues[childName] = childValue
		memberOrder = append(memberOrder, childName)
		end = max(end, rb.GetPos())
	}
	rb.Reset(end)
	// Keep the struct's declaration order (the order of the children in the data type
	// table), like the Java driver does with its LinkedHashMap-based PlcStruct.
	return spiValues.NewPlcStructOrdered(plcValues, memberOrder), nil
}
