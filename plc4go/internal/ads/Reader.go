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

		responseCodes := map[string]apiModel.PlcResponseCode{}
		plcValues := map[string]apiValues.PlcValue{}
		if response.GetErrorCode() != 0x00000000 || response.GetResult() != driverModel.ReturnCode_OK {
			for _, tagName := range readRequest.GetTagNames() {
				responseCodes[tagName] = apiModel.PlcResponseCode_REMOTE_ERROR
			}
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
				readRequest,
				spiModel.NewDefaultPlcReadResponse(readRequest, responseCodes, plcValues),
				nil,
			))
			return
		}

		rb := utils.NewReadBufferByteBased(response.GetData(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
		for _, tagName := range readRequest.GetTagNames() {
			m.log.Debug().Str("tagName", tagName).Msg("get a tag from request with name")
			// Try to parse the value
			plcValue, err := m.parseTagValue(directAdsTag, rb, uint64(directAdsTag.TransferSizeInBytes()))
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
	if response.GetErrorCode() != 0x00000000 || response.GetResult() != driverModel.ReturnCode_OK {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcReadRequestResult(
			readRequest,
			nil,
			fmt.Errorf("got return result %s (error code %#x) from remote", response.GetResult().String(), response.GetErrorCode()),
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
			plcValue, err := m.parseTagValue(directAdsTag, rb, uint64(directAdsTag.TransferSizeInBytes()))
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

// arrayItemTypeFor is the type of one element of a shape being decoded or encoded; see
// DriverContext.arrayItemType.
func (m *Connection) arrayItemTypeFor(dataType driverModel.AdsDataTypeTableEntry) (driverModel.AdsDataTypeTableEntry, error) {
	return m.driverContext.arrayItemType(dataType)
}

// The data type table is uploaded from the device, and decoding follows the names in it: a struct
// member names its type, an array its element type. Nothing about the table's shape keeps those
// names from leading back to a struct already being decoded, from nesting without end, or from
// describing far more than the data holds - members that overlap, as those of a UNION do, are each
// read from the same bytes, and an element that occupies no bytes takes none. The bounds below
// make every such table end in an error instead of a stack overflow or an allocation without end.
const (
	// maxDecodeDepth is how deeply a value may nest, counting each struct and each array dimension
	// on the way to it. It is the bound the read buffers put on nested messages: far beyond the
	// handful of levels real programs nest their types, and far below what overflows a stack.
	maxDecodeDepth = utils.DefaultMaxReadBufferDepth
	// decodeBudgetPerByte bounds the memory one decode may take, as the costs below estimate it, at
	// that many bytes per byte of data. Real data stays within it: a byte array costs about 130
	// per byte, a struct of BIT members about 1170, a UNION of a DWORD and its 32 bits about 1330
	// - and measured, that UNION is also what takes the most memory per byte, about 1.4 KiB.
	decodeBudgetPerByte = 3072
	// decodeBudgetWithoutData is the part of the budget that does not depend on the data, for the
	// small values read out of little data.
	decodeBudgetWithoutData = 64 * 1024
	// costPerValue, costPerStruct and costPerByteRead estimate what a decoded value takes: a
	// value and its place in the list or struct holding it, the maps of a struct, and the copy of
	// every byte a value is read from - including bytes another, overlapping member read before.
	// Passing over a member that is not stored in the struct costs a value, so that a struct of
	// nothing else does not make the decoder loop for free.
	costPerValue    = 128
	costPerStruct   = 512
	costPerByteRead = 2
	// valuesReadingNothing is how many values one decode may produce that read no bytes at all:
	// structs without members, arrays without elements, and what is made of only those. They take
	// memory without data to account it against; a program declares a few of them, not more.
	valuesReadingNothing = 1024
	// maxWrappedLevels is how many levels of nesting an error names on its way out; deeper levels
	// pass it on as it is, so its text does not grow with the square of the depth.
	maxWrappedLevels = 32
)

// valueDecoding is what one decode keeps track of on its way through the data type table.
type valueDecoding struct {
	// expanding holds the names of the structs being decoded on the way to the current value: a
	// struct that is among them contains itself.
	expanding map[string]bool
	depth     int
	// budget is what is left of the memory this decode may take, as the costs estimate it.
	budget uint64
	// bytesRead counts the bytes values were read from, a byte as often as it was read.
	bytesRead uint64
	// readingNothingLeft is how many more values may read nothing at all.
	readingNothingLeft int
}

// account charges a decoded value's cost. A value that read no bytes - nothing inside it did -
// is not charged against the budget, which grows with the data, but against the few such values
// a decode may have.
func (d *valueDecoding) account(cost uint64, readNothing bool) error {
	if readNothing {
		if d.readingNothingLeft == 0 {
			return errors.Errorf("the data type table describes more than %d values that occupy no bytes", valuesReadingNothing)
		}
		d.readingNothingLeft--
		return nil
	}
	if cost > d.budget {
		return errors.New("the data type table describes more values than the data holds")
	}
	d.budget -= cost
	return nil
}

// read records that n bytes were read, and charges for them.
func (d *valueDecoding) read(n uint64) error {
	d.bytesRead += n
	return d.account(n*costPerByteRead, false)
}

// wrap adds context to an error on its way out, for as many levels as maxWrappedLevels allows.
func (d *valueDecoding) wrap(err error, format string, args ...any) error {
	if d.depth > maxWrappedLevels {
		return err
	}
	return errors.Wrapf(err, format, args...)
}

// parsePlcValue decodes a value of the given type, with the given array dimensions, from where the
// buffer stands, out of the rest of the buffer.
func (m *Connection) parsePlcValue(dataType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased) (apiValues.PlcValue, error) {
	return m.parsePlcValueOfSize(dataType, arrayInfo, rb, math.MaxUint64)
}

// parsePlcValueOfSize decodes a value as parsePlcValue does, out of at most size bytes of the
// buffer: one item's slot in an answer that holds several.
func (m *Connection) parsePlcValueOfSize(dataType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased, size uint64) (apiValues.PlcValue, error) {
	return m.decodeValue(newValueDecoding(rb, size), dataType, arrayInfo, rb)
}

// parseTagValue decodes the value of a resolved tag from where the buffer stands, out of at most
// size bytes of it. That is a value of the tag's type, or, where its address selected elements -
// which leaves the type of one element as the tag's type - a list of those elements.
func (m *Connection) parseTagValue(tag *model.DirectPlcTag, rb utils.ReadBufferByteBased, size uint64) (apiValues.PlcValue, error) {
	decoding := newValueDecoding(rb, size)
	if tag.SelectedSizeInBytes > 0 && len(tag.SelectedArrayInfo) > 0 {
		return m.decodeCounted(decoding, tag.DataType, func() (apiValues.PlcValue, uint64, error) {
			return m.decodeElements(decoding, tag.DataType, tag.SelectedArrayInfo, rb)
		})
	}
	return m.decodeValue(decoding, tag.DataType, tag.DataType.GetArrayInfo(), rb)
}

// newValueDecoding starts a decode of at most size bytes from where the buffer stands.
func newValueDecoding(rb utils.ReadBufferByteBased, size uint64) *valueDecoding {
	remaining := rb.GetTotalBytes() - min(uint64(rb.GetPos()), rb.GetTotalBytes())
	return &valueDecoding{
		expanding: map[string]bool{},
		// At most a frame's worth of data, so this does not overflow.
		budget:             min(remaining, size)*decodeBudgetPerByte + decodeBudgetWithoutData,
		readingNothingLeft: valuesReadingNothing,
	}
}

// decodeValue decodes one value and charges what it cost.
func (m *Connection) decodeValue(decoding *valueDecoding, dataType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased) (apiValues.PlcValue, error) {
	return m.decodeCounted(decoding, dataType, func() (apiValues.PlcValue, uint64, error) {
		return m.decodeValueOf(decoding, dataType, arrayInfo, rb)
	})
}

// decodeCounted runs decode as one level of nesting, of a value of the given type, and charges
// what the value cost.
func (m *Connection) decodeCounted(decoding *valueDecoding, dataType driverModel.AdsDataTypeTableEntry, decode func() (apiValues.PlcValue, uint64, error)) (apiValues.PlcValue, error) {
	if decoding.depth >= maxDecodeDepth {
		return nil, errors.Errorf("the data type table nests %s deeper than %d levels", dataType.GetMainName(), maxDecodeDepth)
	}
	decoding.depth++
	defer func() { decoding.depth-- }()
	bytesReadBefore := decoding.bytesRead
	value, cost, err := decode()
	if err != nil {
		return nil, err
	}
	if err := decoding.account(cost, decoding.bytesRead == bytesReadBefore); err != nil {
		return nil, err
	}
	return value, nil
}

// decodeValueOf decodes one value, and says what it cost besides what its parts were charged.
func (m *Connection) decodeValueOf(decoding *valueDecoding, dataType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased) (apiValues.PlcValue, uint64, error) {
	ctx := context.TODO()
	// Decode the data according to the information from the request
	// Based on the AdsDataTypeTableEntry in tag.DataType() parse the data
	if len(arrayInfo) > 0 {
		// This is an Array/List type, of elements of the type it names.
		arrayItemType, err := m.arrayItemTypeFor(dataType)
		if err != nil {
			return nil, 0, err
		}
		return m.decodeElements(decoding, arrayItemType, arrayInfo, rb)
	}
	// An enum, alias or subrange is decoded as the type it names: a struct alias as the struct.
	dataType = m.driverContext.underlyingType(dataType)
	if len(dataType.GetArrayInfo()) > 0 {
		// An array: an element of an array that is itself one, or what an alias names.
		return m.decodeValueOf(decoding, dataType, dataType.GetArrayInfo(), rb)
	}
	if len(dataType.GetChildren()) > 0 || isEmptyStruct(dataType) {
		name := dataType.GetMainName()
		if decoding.expanding[name] {
			return nil, 0, errors.Errorf("the data type table describes %s as one that contains itself", name)
		}
		decoding.expanding[name] = true
		defer delete(decoding.expanding, name)
		value, err := m.parseStruct(decoding, dataType, rb)
		return value, costPerStruct, err
	}
	// This is a primitive type.
	valueType, stringLength := m.getPlcValueForAdsDataTypeTableEntry(dataType)
	if valueType == apiValues.NULL {
		return nil, 0, errors.Errorf("error converting %s into plc4x plc-value type", dataType.GetMainName())
	}
	adsValueType, ok := apiValues.PlcValueTypeByName(valueType.String())
	if !ok {
		return nil, 0, errors.Errorf("error converting plc4x plc-value type %s into ads plc-value type", valueType.String())
	}
	startPos := rb.GetPos()
	value, err := driverModel.DataItemParseWithBuffer(ctx, rb, adsValueType, stringLength)
	if err != nil {
		return nil, 0, err
	}
	if err := decoding.read(uint64(rb.GetPos() - startPos)); err != nil {
		return nil, 0, err
	}
	return value, costPerValue, nil
}

// decodeElements decodes a list of the given shape whose innermost values are each one element of
// itemType, decoded whole: a list itself where itemType is an array type.
func (m *Connection) decodeElements(decoding *valueDecoding, itemType driverModel.AdsDataTypeTableEntry, arrayInfo []driverModel.AdsDataTypeArrayInfo, rb utils.ReadBufferByteBased) (apiValues.PlcValue, uint64, error) {
	curArrayInfo := arrayInfo[0]
	restArrayInfo := arrayInfo[1:]
	// Every element is charged at least a value's cost or counts as one that reads nothing,
	// so an array with more elements than both have left cannot be decoded; saying so up
	// front spares the loop.
	if uint64(curArrayInfo.GetNumElements()) > decoding.budget/costPerValue+uint64(decoding.readingNothingLeft) {
		return nil, 0, errors.Errorf("the data type table describes %d elements of %s, more than the data holds",
			curArrayInfo.GetNumElements(), itemType.GetMainName())
	}
	// The list grows with the elements actually decoded, from a capacity the count is not
	// trusted with.
	plcValues := make([]apiValues.PlcValue, 0, min(curArrayInfo.GetNumElements(), 1024))
	for i := uint32(0); i < curArrayInfo.GetNumElements(); i++ {
		var plcValue apiValues.PlcValue
		var err error
		if len(restArrayInfo) > 0 {
			// The next dimension of the same array.
			plcValue, err = m.decodeCounted(decoding, itemType, func() (apiValues.PlcValue, uint64, error) {
				return m.decodeElements(decoding, itemType, restArrayInfo, rb)
			})
		} else {
			plcValue, err = m.decodeValue(decoding, itemType, itemType.GetArrayInfo(), rb)
		}
		if err != nil {
			return nil, 0, decoding.wrap(err, "error decoding list item")
		}
		plcValues = append(plcValues, plcValue)
	}
	return spiValues.NewPlcList(plcValues), costPerValue, nil
}

// notStoredInTheStruct is the offset of a member that has no place in the struct's memory, such as
// a property; there is nothing to read for it.
const notStoredInTheStruct = math.MaxUint32

// parseStruct decodes a struct, each member from its own offset. Members do not have to follow
// one another: the members of a UNION all start at offset 0, and a member that is a bit
// (ST_Bits.Bit_3 : BIT) has its offset counted in bits. Afterwards the buffer stands at the end of
// the struct, padding included, which is where the next element of an array of them begins.
func (m *Connection) parseStruct(decoding *valueDecoding, dataType driverModel.AdsDataTypeTableEntry, rb utils.ReadBufferByteBased) (apiValues.PlcValue, error) {
	plcValues := map[string]apiValues.PlcValue{}
	var memberOrder []string
	startPos := rb.GetPos()
	end := startPos + dataType.GetSize()
	for _, child := range dataType.GetChildren() {
		childName := child.GetMainName()
		if child.GetOffset() == notStoredInTheStruct {
			if err := decoding.account(costPerValue, false); err != nil {
				return nil, err
			}
			continue
		}
		if child.GetFlagBitValues() {
			byteOffset, bit := child.GetOffset()/8, child.GetOffset()%8
			rb.Reset(startPos + byteOffset)
			containing, err := rb.ReadByte("")
			if err != nil {
				return nil, errors.Wrapf(err, "error parsing bit %s of type %s", childName, dataType.GetMainName())
			}
			if err := decoding.read(1); err != nil {
				return nil, err
			}
			if err := decoding.account(costPerValue, false); err != nil {
				return nil, err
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
		childValue, err := m.decodeValue(decoding, childDataType, childDataType.GetArrayInfo(), rb)
		if err != nil {
			return nil, decoding.wrap(err, "error parsing property %s of type %s", childName, dataType.GetMainName())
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
