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
	"runtime/debug"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

func (m *Connection) WriteRequestBuilder() apiModel.PlcWriteRequestBuilder {
	return spiModel.NewDefaultPlcWriteRequestBuilder(m.GetPlcTagHandler(), m.GetPlcValueHandler(), m)
}

func (m *Connection) Write(ctx context.Context, writeRequest apiModel.PlcWriteRequest) <-chan apiModel.PlcWriteRequestResult {
	m.log.Trace().Msg("Writing")
	result := make(chan apiModel.PlcWriteRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		if len(writeRequest.GetTagNames()) <= 1 {
			m.singleWrite(ctx, writeRequest, result)
		} else {
			m.multiWrite(ctx, writeRequest, result)
		}
	})
	return result
}

func (m *Connection) singleWrite(ctx context.Context, writeRequest apiModel.PlcWriteRequest, result chan apiModel.PlcWriteRequestResult) {
	if len(writeRequest.GetTagNames()) != 1 {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.New("this part of the ads driver only supports single-item requests")))
		m.log.Debug().Int("nTags", len(writeRequest.GetTagNames())).Msg("this part of the ads driver only supports single-item requests. Got nTags tags")
		return
	}

	// Here we can be sure that we're only handling a single request.
	tagName := writeRequest.GetTagNames()[0]
	tag := writeRequest.GetTag(tagName)
	directAdsTag, err := m.directTagFor(ctx, tag)
	if err != nil {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "invalid tag item type")))
		m.log.Debug().Type("tag", tag).Msg("Invalid tag item type")
		return
	}

	// Get the value from the request and serialize it to a byte array
	value := writeRequest.GetValue(tagName)
	io := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	err = m.serializeTagValue(directAdsTag, value, io)
	if err != nil {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "error serializing plc value")))
		return
	}
	data := io.GetBytes()

	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		response, err := m.ExecuteAdsWriteRequest(ctx, directAdsTag.IndexGroup, directAdsTag.IndexOffset, data)
		if err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "got error executing the write request")))
			return
		}

		responseCodes := map[string]apiModel.PlcResponseCode{}
		if response.GetErrorCode() != 0x00000000 || response.GetResult() != driverModel.ReturnCode_OK {
			responseCodes[tagName] = apiModel.PlcResponseCode_REMOTE_ERROR
		} else {
			responseCodes[tagName] = apiModel.PlcResponseCode_OK
		}
		// Return the response to the caller.
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, spiModel.NewDefaultPlcWriteResponse(writeRequest, responseCodes), nil))
	})
}

func (m *Connection) multiWrite(ctx context.Context, writeRequest apiModel.PlcWriteRequest, result chan apiModel.PlcWriteRequestResult) {
	// Calculate the size of all tags together.
	// Calculate the expected size of the response data.
	expectedResponseDataSize := uint32(0)
	directAdsTags := map[string]*model.DirectPlcTag{}
	requestItems := make([]driverModel.AdsMultiRequestItem, 0)
	io := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	for _, tagName := range writeRequest.GetTagNames() {
		tag := writeRequest.GetTag(tagName)
		directAdsTag, err := m.directTagFor(ctx, tag)
		if err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "invalid tag item type")))
			m.log.Debug().Type("tag", tag).Msg("Invalid tag item type")
			return
		}

		directAdsTags[tagName] = directAdsTag

		// Serialize the plc value
		err = m.serializeTagValue(directAdsTag, writeRequest.GetValue(tagName), io)
		if err != nil {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "error serializing plc value")))
			return
		}

		// How many bytes this tag transfers - the whole of what its type declares, or just the
		// part the address selected out of it, which the resolved tag knows.
		size := directAdsTag.TransferSizeInBytes()

		// Status code + payload size
		expectedResponseDataSize += 4

		requestItems = append(requestItems, driverModel.NewAdsMultiRequestItemWrite(
			directAdsTag.IndexGroup, directAdsTag.IndexOffset, size))
	}

	response, err := m.ExecuteAdsReadWriteRequest(ctx,
		uint32(driverModel.ReservedIndexGroups_ADSIGRP_MULTIPLE_WRITE), uint32(len(directAdsTags)),
		expectedResponseDataSize, requestItems, io.GetBytes())
	if err != nil {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, errors.Wrap(err, "error executing multi-item write request")))
		return
	}

	if response.GetResult() != driverModel.ReturnCode_OK {
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, nil, fmt.Errorf("got return result %s from remote", response.GetResult().String())))
		return
	}

	rb := utils.NewReadBufferByteBased(response.GetData(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))

	// Read in the response codes first.
	responseCodes := map[string]apiModel.PlcResponseCode{}
	for _, tagName := range writeRequest.GetTagNames() {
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

	// Return the response to the caller.
	utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcWriteRequestResult(writeRequest, spiModel.NewDefaultPlcWriteResponse(writeRequest, responseCodes), nil))
}

// fitsInAFrame fails when what was encoded so far, and more bytes after it, would not fit in one
// AMS/TCP frame. The sizes and offsets the encoder pads by come from the device's data type table;
// checking them against the frame keeps what is encoded to the size of a value that can be sent.
func fitsInAFrame(wb utils.WriteBufferByteBased, more uint64) error {
	if uint64(wb.GetPos())+more > maxAmsTCPFrameSize {
		return errors.Errorf("the value takes more than the %d bytes a frame holds", maxAmsTCPFrameSize)
	}
	return nil
}

// serializeTagValue encodes the value of a write to a resolved tag: a value of the tag's type, or,
// where its address selected elements - which leaves the type of one element as the tag's type - a
// list of those elements, in the shape the address gives them, as a read of it decodes them.
func (m *Connection) serializeTagValue(tag *model.DirectPlcTag, plcValue apiValues.PlcValue, wb utils.WriteBufferByteBased) error {
	if tag.SelectedSizeInBytes > 0 {
		if shape := tag.GetArrayInfo(); len(shape) > 0 {
			return m.serializeElements(tag.DataType, shape, plcValue, wb)
		}
		return m.serializePlcValue(tag.DataType, declaredShape(tag.DataType), plcValue, wb)
	}
	return m.serializePlcValue(tag.DataType, tag.GetArrayInfo(), plcValue, wb)
}

// declaredShape is the shape a data type table entry declares: none for anything but an array.
func declaredShape(dataType driverModel.AdsDataTypeTableEntry) []apiModel.ArrayInfo {
	var shape []apiModel.ArrayInfo
	for _, adsArrayInfo := range dataType.GetArrayInfo() {
		shape = append(shape, &spiModel.DefaultArrayInfo{
			LowerBound: adsArrayInfo.GetLowerBound(),
			UpperBound: adsArrayInfo.GetUpperBound(),
		})
	}
	return shape
}

func (m *Connection) serializePlcValue(dataType driverModel.AdsDataTypeTableEntry, arrayInfo []apiModel.ArrayInfo, plcValue apiValues.PlcValue, wb utils.WriteBufferByteBased) error {
	ctx := context.TODO()
	if len(arrayInfo) > 0 {
		// This is an Array/List type, of elements of the type it names.
		arrayItemType, err := m.arrayItemTypeFor(dataType)
		if err != nil {
			return err
		}
		return m.serializeElements(arrayItemType, arrayInfo, plcValue, wb)
	}
	if plcValue == nil {
		return errors.Errorf("no value to write as %s", dataType.GetMainName())
	}
	// An enum, alias or subrange is encoded as the type it names: a struct alias as the struct.
	dataType = m.driverContext.underlyingType(dataType)
	if len(dataType.GetArrayInfo()) > 0 {
		// An array: an element of an array that is itself one, or what an alias names.
		return m.serializePlcValue(dataType, declaredShape(dataType), plcValue, wb)
	} else if len(dataType.GetChildren()) > 0 {
		// Do some initial checks
		if !plcValue.IsStruct() {
			return fmt.Errorf("expecting a plc value of type struct")
		}
		plcValues := plcValue.GetStruct()
		// A member that has no place in the struct's memory, such as a property, is not written,
		// as it is not read.
		storedMembers := 0
		for _, child := range dataType.GetChildren() {
			if child.GetOffset() != notStoredInTheStruct {
				storedMembers++
			}
		}
		if len(plcValues) != storedMembers {
			return fmt.Errorf("expecting exactly %d children in struct, but got %d",
				storedMembers, len(plcValues))
		}

		// This is a Struct type.
		startPos := uint32(wb.GetPos())
		curPos := uint32(0)
		for _, child := range dataType.GetChildren() {
			childName := child.GetMainName()
			if child.GetOffset() == notStoredInTheStruct {
				continue
			}
			// The member has to lie within the struct; its offset is what the padding before it
			// is counted from. A BIT member's offset is counted in bits.
			if child.GetFlagBitValues() {
				if child.GetOffset()/8 >= dataType.GetSize() {
					return errors.Errorf("member %s lies outside the %d bytes of %s", childName, dataType.GetSize(), dataType.GetMainName())
				}
			} else if uint64(child.GetOffset())+uint64(child.GetSize()) > uint64(dataType.GetSize()) {
				return errors.Errorf("member %s lies outside the %d bytes of %s", childName, dataType.GetSize(), dataType.GetMainName())
			}
			childDataType, ok := m.driverContext.lookupDataType(child.GetSecondaryName())
			if !ok {
				return fmt.Errorf("couldn't find data type named %s for property %s of type %s", child.GetSecondaryName(), childName, dataType.GetSecondaryName())
			}
			if child.GetOffset() > curPos {
				padding := uint64(child.GetOffset() - curPos)
				if err := fitsInAFrame(wb, padding); err != nil {
					return err
				}
				if err := wb.WriteByteArray("padding", make([]byte, padding)); err != nil {
					return errors.Wrapf(err, "error padding to member %s of %s", childName, dataType.GetMainName())
				}
			}
			err := m.serializePlcValue(childDataType, declaredShape(childDataType), plcValues[childName], wb)
			if err != nil {
				return errors.Wrap(err, fmt.Sprintf("error parsing propery %s of type %s", childName, dataType.GetSecondaryName()))
			}
			if err := fitsInAFrame(wb, 0); err != nil {
				return err
			}
			curPos = uint32(wb.GetPos()) - startPos
		}
		return nil
	} else {
		// This is a primitive type.
		valueType, stringLength := m.getPlcValueForAdsDataTypeTableEntry(dataType)
		if valueType == apiValues.NULL {
			return errors.New(fmt.Sprintf("error converting %s into plc4x plc-value type", dataType.GetSecondaryName()))
		}
		adsValueType, ok := apiValues.PlcValueTypeByName(valueType.String())
		if !ok {
			return errors.New(fmt.Sprintf("error converting plc4x plc-value type %s into ads plc-value type", valueType.String()))
		}
		// A string is padded to its declared length, terminator included, which is checked
		// before the padding is written.
		switch valueType {
		case apiValues.STRING:
			if err := fitsInAFrame(wb, uint64(stringLength)+1); err != nil {
				return err
			}
		case apiValues.WSTRING:
			if err := fitsInAFrame(wb, 2*(uint64(stringLength)+1)); err != nil {
				return err
			}
		}
		return serializeDataItem(ctx, wb, plcValue, adsValueType, stringLength)
	}
}

// serializeElements encodes a list of the given shape whose innermost values are each one element
// of itemType, encoded whole: a list itself where itemType is an array type, as the decoder reads
// it.
func (m *Connection) serializeElements(itemType driverModel.AdsDataTypeTableEntry, arrayInfo []apiModel.ArrayInfo, plcValue apiValues.PlcValue, wb utils.WriteBufferByteBased) error {
	curArrayInfo := arrayInfo[0]
	// Do some initial checks
	if plcValue == nil || !plcValue.IsList() {
		return fmt.Errorf("expecting a plc value of type list")
	}
	plcValues := plcValue.GetList()
	if uint32(len(plcValues)) != curArrayInfo.GetSize() {
		return fmt.Errorf("expecting exactly %d items in the list, but got %d", curArrayInfo.GetSize(), len(plcValues))
	}
	restArrayInfo := arrayInfo[1:]
	for _, plcValue := range plcValues {
		var err error
		if len(restArrayInfo) > 0 {
			// The next dimension of the same array.
			err = m.serializeElements(itemType, restArrayInfo, plcValue, wb)
		} else {
			err = m.serializePlcValue(itemType, declaredShape(itemType), plcValue, wb)
		}
		if err != nil {
			return errors.Wrap(err, "error encoding list item")
		}
		if err := fitsInAFrame(wb, 0); err != nil {
			return err
		}
	}
	return nil
}

// serializeDataItem encodes a single value as the given ADS type. The encoder takes the value
// through the getter of that type - GetInt16 for an INT - which panics for a value of another
// kind, such as a list; that is an error of the value the caller handed in.
func serializeDataItem(ctx context.Context, wb utils.WriteBufferByteBased, plcValue apiValues.PlcValue, adsValueType apiValues.PlcValueType, stringLength int32) (err error) {
	if plcValue.IsList() || plcValue.IsStruct() {
		return errors.Errorf("a %s can't be written as %s", plcValue.GetPlcValueType(), adsValueType)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.Errorf("a %s can't be written as %s: %v", plcValue.GetPlcValueType(), adsValueType, recovered)
		}
	}()
	return driverModel.DataItemSerializeWithWriteBuffer(ctx, wb, plcValue, adsValueType, stringLength)
}
