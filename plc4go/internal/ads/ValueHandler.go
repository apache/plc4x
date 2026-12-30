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
	"reflect"
	"strconv"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

type ValueHandler struct {
	spiValues.DefaultValueHandler

	driverContext *DriverContext
	tagHandler    TagHandler
	// resolveSymbolicTag resolves a symbolic tag as a read or a write of it does: to the element,
	// range or member the address names. The connection sets it; a value handler made without
	// one cannot resolve a symbolic address.
	resolveSymbolicTag func(tag model.SymbolicPlcTag) (*model.DirectPlcTag, error)
}

func NewValueHandler(_options ...options.WithOption) ValueHandler {
	return ValueHandler{
		DefaultValueHandler: spiValues.NewDefaultValueHandler(_options...),
	}
}

func NewValueHandlerWithDriverContext(driverContext *DriverContext, tagHandler TagHandler, _options ...options.WithOption) ValueHandler {
	return ValueHandler{
		DefaultValueHandler: spiValues.NewDefaultValueHandler(_options...),
		driverContext:       driverContext,
		tagHandler:          tagHandler,
	}
}

func (t ValueHandler) NewPlcValue(tag apiModel.PlcTag, value any) (apiValues.PlcValue, error) {
	return t.parseType(tag, value)
}

func (t ValueHandler) parseType(tag apiModel.PlcTag, value any) (apiValues.PlcValue, error) {
	// Resolve the symbolic tag to a direct tag, that has all the important information.
	var directTag model.DirectPlcTag
	switch typedTag := tag.(type) {
	case model.SymbolicPlcTag:
		return t.parseSymbolic(typedTag, value)
	case *model.SymbolicPlcTag:
		return t.parseSymbolic(*typedTag, value)
	case model.DirectPlcTag:
		directTag = typedTag
	case *model.DirectPlcTag:
		directTag = *typedTag
	default:
		return nil, fmt.Errorf("unsupported tag type %T", tag)
	}

	if directTag.DataType == nil {
		typeName := directTag.ValueType.String()
		if (directTag.ValueType == apiValues.STRING || directTag.ValueType == apiValues.WSTRING) && directTag.StringLength > 0 {
			typeName = fmt.Sprintf("%s(%d)", typeName, directTag.StringLength)
		}
		if t.driverContext != nil {
			if dataType, ok := t.driverContext.lookupDataType(typeName); ok {
				directTag.DataType = dataType
			}
		}
		if directTag.DataType == nil {
			directTag.DataType = SynthesizePrimitiveType(typeName)
		}
		if directTag.DataType == nil {
			return nil, fmt.Errorf("no entry for data type %s in the data type table", typeName)
		}
	}

	// A direct address names the type of one element; its selection, if any, is the shape.
	var arrayInfo []readWriteModel.AdsDataTypeArrayInfo
	for _, dim := range directTag.GetArrayInfo() {
		arrayInfo = append(arrayInfo, readWriteModel.NewAdsDataTypeArrayInfo(uint32(dim.GetLowerBound()), dim.GetSize()))
	}
	if len(arrayInfo) > 0 {
		return t.adsParseElements(directTag.DataType, arrayInfo, value)
	}
	return t.AdsParseType(directTag.DataType, directTag.DataType.GetArrayInfo(), value)
}

// parseSymbolic makes the value to write to a symbolic address: one of the type the address
// resolves to, which is an element or a list of elements where the address selects some.
func (t ValueHandler) parseSymbolic(tag model.SymbolicPlcTag, value any) (apiValues.PlcValue, error) {
	if t.resolveSymbolicTag == nil {
		return nil, fmt.Errorf("couldn't resolve address %s without a connection", tag.SymbolicAddress)
	}
	directTag, err := t.resolveSymbolicTag(tag)
	if err != nil {
		return nil, errors.Wrapf(err, "couldn't resolve address %s to a valid tag on the PLC", tag.GetAddressString())
	}
	// A selection leaves the type of one element in DataType, and the shape it selected beside it.
	if directTag.SelectedSizeInBytes > 0 && len(directTag.SelectedArrayInfo) > 0 {
		return t.adsParseElements(directTag.DataType, directTag.SelectedArrayInfo, value)
	}
	return t.AdsParseType(directTag.DataType, directTag.DataType.GetArrayInfo(), value)
}

// AdsParseType makes a value of the given type: of an array type when arrayInfo is its shape, of
// any other type when it is empty.
func (t ValueHandler) AdsParseType(datatype readWriteModel.AdsDataTypeTableEntry, arrayInfo []readWriteModel.AdsDataTypeArrayInfo, value any) (apiValues.PlcValue, error) {
	if len(arrayInfo) > 0 {
		// The elements are of the type the array names, not of the array type itself.
		itemType, err := t.driverContext.arrayItemType(datatype)
		if err != nil {
			return nil, err
		}
		return t.adsParseElements(itemType, arrayInfo, value)
	}
	// An enum, alias or subrange is made as the type it names: a struct alias as the struct.
	datatype = t.driverContext.underlyingType(datatype)
	if len(datatype.GetArrayInfo()) > 0 {
		return t.AdsParseType(datatype, datatype.GetArrayInfo(), value)
	}
	if datatype.GetNumChildren() > 0 {
		return t.AdsParseStructType(datatype, value)
	}
	return t.AdsParseSimpleType(datatype, value)
}

// AdsParseListType makes a list of elements of an array type, in the given shape.
func (t ValueHandler) AdsParseListType(dataType readWriteModel.AdsDataTypeTableEntry, arrayInfo []readWriteModel.AdsDataTypeArrayInfo, value any) (apiValues.PlcValue, error) {
	return t.AdsParseType(dataType, arrayInfo, value)
}

// adsParseElements makes a list of the given shape whose innermost values are each one element of
// itemType - itself a list where itemType is an array type, as a read decodes it.
func (t ValueHandler) adsParseElements(itemType readWriteModel.AdsDataTypeTableEntry, arrayInfo []readWriteModel.AdsDataTypeArrayInfo, value any) (apiValues.PlcValue, error) {
	curValues, err := listItems(value)
	if err != nil {
		return nil, err
	}
	curArrayInfo := arrayInfo[0]
	restArrayInfo := arrayInfo[1:]

	// Check that the current slice has enough values.
	if len(curValues) != int(curArrayInfo.GetNumElements()) {
		return nil, errors.New("number of actual values " + strconv.Itoa(len(curValues)) +
			" doesn't match tag size " + strconv.Itoa(int(curArrayInfo.GetNumElements())))
	}

	// Actually convert the current array info level.
	plcValues := make([]apiValues.PlcValue, 0, len(curValues))
	for _, curValue := range curValues {
		var plcValue apiValues.PlcValue
		if len(restArrayInfo) > 0 {
			plcValue, err = t.adsParseElements(itemType, restArrayInfo, curValue)
		} else {
			plcValue, err = t.AdsParseType(itemType, itemType.GetArrayInfo(), curValue)
		}
		if err != nil {
			return nil, errors.New("error parsing PlcValue: " + err.Error())
		}
		plcValues = append(plcValues, plcValue)
	}

	return spiValues.NewPlcList(plcValues), nil
}

// listItems are the items of a list given as a slice or as a list value.
func listItems(value any) ([]any, error) {
	if plcValue, ok := value.(apiValues.PlcValue); ok {
		if !plcValue.IsList() {
			return nil, errors.Errorf("expecting a list, not a %s", plcValue.GetPlcValueType())
		}
		var items []any
		for _, item := range plcValue.GetList() {
			items = append(items, item)
		}
		return items, nil
	}
	s := reflect.ValueOf(value)
	if s.Kind() != reflect.Slice {
		return nil, errors.New("couldn't cast value to []any")
	}
	items := make([]any, s.Len())
	for i := 0; i < s.Len(); i++ {
		items[i] = s.Index(i).Interface()
	}
	return items, nil
}

func (t ValueHandler) AdsParseStructType(dataType readWriteModel.AdsDataTypeTableEntry, value any) (apiValues.PlcValue, error) {
	// Unfortunately it seems impossible to cast map[string]apiValues.PlcValue to map[string]any
	if plcStruct, ok := value.(spiValues.PlcStruct); ok {
		parsedValues := map[string]apiValues.PlcValue{}
		childValues := plcStruct.GetStruct()

		for _, childTypeEntry := range dataType.GetChildren() {
			childName := childTypeEntry.GetMainName()
			childType, ok := t.driverContext.lookupDataType(childTypeEntry.GetSecondaryName())
			if !ok {
				return nil, fmt.Errorf("couldn't find data type named %s for property %s",
					childTypeEntry.GetSecondaryName(), childName)
			}
			childArrayInfo := childType.GetArrayInfo()
			childValue, ok := childValues[childTypeEntry.GetMainName()]
			if !ok {
				return nil, fmt.Errorf("missing child value named %s", childName)
			}
			parsedChildValue, err := t.AdsParseType(childType, childArrayInfo, childValue)
			if err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("error parsing child %s", childName))
			}
			parsedValues[childName] = parsedChildValue
		}

		return spiValues.NewPlcStruct(parsedValues), nil
	} else if simpleMap, ok := value.(map[string]any); ok {
		parsedValues := map[string]apiValues.PlcValue{}

		for _, childTypeEntry := range dataType.GetChildren() {
			childName := childTypeEntry.GetMainName()
			childType, ok := t.driverContext.lookupDataType(childTypeEntry.GetSecondaryName())
			if !ok {
				return nil, fmt.Errorf("couldn't find data type named %s for property %s",
					childTypeEntry.GetSecondaryName(), childName)
			}
			childArrayInfo := childType.GetArrayInfo()
			childValue, ok := simpleMap[childTypeEntry.GetMainName()]
			if !ok {
				return nil, fmt.Errorf("missing child value named %s", childName)
			}
			parsedChildValue, err := t.AdsParseType(childType, childArrayInfo, childValue)
			if err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("error parsing child %s", childName))
			}
			parsedValues[childName] = parsedChildValue
		}

		return spiValues.NewPlcStruct(parsedValues), nil
	}

	return nil, errors.Errorf("expecting a struct of type %s", dataType.GetMainName())
}

func (t ValueHandler) AdsParseSimpleType(dataType readWriteModel.AdsDataTypeTableEntry, value any) (apiValues.PlcValue, error) {
	// Get the PlcValue type for this ads-datatype.
	var plcValueType apiValues.PlcValueType
	if t.driverContext != nil {
		plcValueType = t.driverContext.getDataTypeForDataTypeTableEntry(dataType)
	} else {
		var ok bool
		if plcValueType, ok = apiValues.PlcValueTypeByName(dataType.GetMainName()); !ok {
			plcValueType = apiValues.NULL
		}
	}
	return t.NewPlcValueFromType(plcValueType, value)
}
