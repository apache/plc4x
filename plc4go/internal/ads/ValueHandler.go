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
		if t.driverContext == nil {
			return nil, fmt.Errorf("couldn't resolve address %s without a driver context", typedTag.SymbolicAddress)
		}
		directTagPointer, err := t.driverContext.getDirectTagForSymbolTag(typedTag)
		if err != nil {
			return nil, fmt.Errorf("couldn't resolve address %s to a valid tag on the PLC", typedTag.SymbolicAddress)
		}
		directTag = *directTagPointer
	case *model.SymbolicPlcTag:
		if t.driverContext == nil {
			return nil, fmt.Errorf("couldn't resolve address %s without a driver context", typedTag.SymbolicAddress)
		}
		directTagPointer, err := t.driverContext.getDirectTagForSymbolTag(*typedTag)
		if err != nil {
			return nil, fmt.Errorf("couldn't resolve address %s to a valid tag on the PLC", typedTag.SymbolicAddress)
		}
		directTag = *directTagPointer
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

	arrayInfo := directTag.DataType.GetArrayInfo()
	if len(arrayInfo) == 0 && len(directTag.GetArrayInfo()) > 0 {
		for _, dim := range directTag.GetArrayInfo() {
			arrayInfo = append(arrayInfo, readWriteModel.NewAdsDataTypeArrayInfo(uint32(dim.GetLowerBound()), dim.GetSize()))
		}
	}

	return t.AdsParseType(directTag.DataType, arrayInfo, value)
}

func (t ValueHandler) AdsParseType(datatype readWriteModel.AdsDataTypeTableEntry, arrayInfo []readWriteModel.AdsDataTypeArrayInfo, value any) (apiValues.PlcValue, error) {
	// Do the normal resolution.
	if (arrayInfo != nil) && (len(arrayInfo) > 0) {
		return t.AdsParseListType(datatype, arrayInfo, value)
	} else if datatype.GetNumChildren() > 0 {
		return t.AdsParseStructType(datatype, value)
	}
	return t.AdsParseSimpleType(datatype, value)
}

func (t ValueHandler) AdsParseListType(dataType readWriteModel.AdsDataTypeTableEntry, arrayInfo []readWriteModel.AdsDataTypeArrayInfo, value any) (apiValues.PlcValue, error) {
	// We've reached the end of the recursion.
	if len(arrayInfo) == 0 {
		return t.AdsParseType(dataType, arrayInfo, value)
	}

	s := reflect.ValueOf(value)
	if s.Kind() != reflect.Slice {
		return nil, errors.New("couldn't cast value to []any")
	}
	curValues := make([]any, s.Len())
	for i := 0; i < s.Len(); i++ {
		curValues[i] = s.Index(i).Interface()
	}

	curArrayInfo := arrayInfo[0]
	restArrayInfo := arrayInfo[1:]

	// Check that the current slice has enough values.
	if len(curValues) != int(curArrayInfo.GetNumElements()) {
		return nil, errors.New("number of actual values " + strconv.Itoa(len(curValues)) +
			" doesn't match tag size " + strconv.Itoa(int(curArrayInfo.GetNumElements())))
	}

	// Actually convert the current array info level.
	var plcValues []apiValues.PlcValue
	for i := uint32(0); i < curArrayInfo.GetNumElements(); i++ {
		curValue := curValues[i]
		plcValue, err := t.AdsParseListType(dataType, restArrayInfo, curValue)
		if err != nil {
			return nil, errors.New("error parsing PlcValue: " + err.Error())
		}
		plcValues = append(plcValues, plcValue)
	}

	return spiValues.NewPlcList(plcValues), nil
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

	return nil, nil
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
