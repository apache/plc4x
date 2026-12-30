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
	"strconv"
	"strings"

	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// Resolving the type of a value from its data type table entry.
//
// The main name of an entry is the type's own name. For a primitive that is all there is to know
// ("INT", "STRING(80)"), but most of the types a program declares are named after something
// else: an enum (E_Mode, based on INT), an alias (T_MaxString = STRING(255), HRESULT = DINT,
// a struct alias), a subrange ("INT (-4095..4095)"). Their main name is not a type plc4x knows;
// the type they stand for is in the secondary name, possibly through more than one step. Pointers
// and references name their target in the secondary name too, but what is stored is an address.
//
// The order below follows what the entry itself says, most specific first:
//
//  1. a pointer or reference is an unsigned integer of the entry's size,
//  2. a main name that is a primitive is that primitive (so TIME stays TIME, not UDINT),
//  3. otherwise the secondary name is followed to the type it names,
//  4. and when nothing names a type plc4x knows, the entry's numeric ADS type id decides.
//
// A function block or interface without members is stored as a pointer-sized value, and a struct
// without members as nothing at all.

// underlyingType follows an entry that only names another type - an enum, an alias or a subrange -
// to that type, so a struct alias is decoded as the struct and an enum as its base type. Anything
// that carries its own layout (members, array dimensions), a pointer, and a primitive are returned
// as they are. A name that does not resolve, or a chain that comes back to itself, ends the walk
// at the last entry that was found.
func (m *DriverContext) underlyingType(entry driverModel.AdsDataTypeTableEntry) driverModel.AdsDataTypeTableEntry {
	visited := map[string]bool{entry.GetMainName(): true}
	for {
		if len(entry.GetArrayInfo()) > 0 || len(entry.GetChildren()) > 0 || isPointerType(entry) {
			return entry
		}
		if _, _, ok := primitiveValueType(entry.GetMainName()); ok {
			return entry
		}
		next := entry.GetSecondaryName()
		if next == "" || visited[next] {
			return entry
		}
		visited[next] = true
		if m == nil {
			return entry
		}
		target, ok := m.lookupDataType(next)
		if !ok {
			return entry
		}
		entry = target
	}
}

// leafValueType is the plc4x value type of an entry that is read as a single value, with the
// length of a STRING or WSTRING (-1 for every other type). Structs and arrays have none: they are
// NULL here, as is an entry nothing below can make sense of.
func (m *DriverContext) leafValueType(entry driverModel.AdsDataTypeTableEntry) (apiValues.PlcValueType, int32) {
	entry = m.underlyingType(entry)
	if len(entry.GetArrayInfo()) > 0 || len(entry.GetChildren()) > 0 {
		return apiValues.NULL, -1
	}
	if isPointerType(entry) {
		return unsignedOfSize(entry.GetSize())
	}
	if valueType, stringLength, ok := primitiveValueType(entry.GetMainName()); ok {
		return valueType, stringLength
	}
	if valueType, stringLength, ok := valueTypeForAdsTypeId(entry); ok {
		return valueType, stringLength
	}
	return apiValues.NULL, -1
}

// isEmptyStruct says whether an entry is a struct without members, which occupies no bytes and is
// read as an empty struct.
func isEmptyStruct(entry driverModel.AdsDataTypeTableEntry) bool {
	return entry.GetDataType() == driverModel.AdsDatatypeId_ADST_BIGTYPE &&
		len(entry.GetChildren()) == 0 && len(entry.GetArrayInfo()) == 0 && entry.GetSize() == 0
}

// isPointerType says whether what an entry stores is an address: a POINTER TO, a REFERENCE TO,
// an interface, or one of the pointer-sized types TwinCAT declares for them.
func isPointerType(entry driverModel.AdsDataTypeTableEntry) bool {
	if len(entry.GetChildren()) > 0 || len(entry.GetArrayInfo()) > 0 {
		return false
	}
	if entry.GetFlagReferenceTo() || entry.GetFlagPlcPointerType() {
		return true
	}
	name := entry.GetMainName()
	if strings.HasPrefix(name, "POINTER TO ") || strings.HasPrefix(name, "REFERENCE TO ") {
		return true
	}
	switch name {
	case "PVOID", "UXINT", "XINT", "XWORD":
		return true
	}
	return false
}

// unsignedOfSize is the unsigned integer that holds an address of the given size: four bytes on a
// 32-bit runtime, eight on a 64-bit one.
func unsignedOfSize(size uint32) (apiValues.PlcValueType, int32) {
	switch size {
	case 4:
		return apiValues.UDINT, -1
	case 8:
		return apiValues.ULINT, -1
	}
	return apiValues.NULL, -1
}

// maxStringLength is the longest STRING(n) or WSTRING(n) a type name or a type's size may declare.
// A value is read and written whole, within one AMS/TCP frame, so a longer string can be neither;
// a WSTRING of this length fills a frame. Its length in bits, which the generated code computes as
// an int32, stays far below the overflow.
const maxStringLength = maxAmsTCPFrameSize/2 - 1

// primitiveValueType is the value type a primitive type name stands for, with the length of a
// STRING(n) or WSTRING(n). TwinCAT 2 spells some of them differently ("INT16", "DT"), which
// primitiveInfo translates. Names plc4x uses for its own containers are not primitives.
func primitiveValueType(name string) (apiValues.PlcValueType, int32, bool) {
	for _, prefix := range []string{"STRING(", "WSTRING("} {
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ")") {
			length, err := strconv.ParseInt(name[len(prefix):len(name)-1], 10, 32)
			if err != nil || length < 0 || length > maxStringLength {
				return apiValues.NULL, -1, false
			}
			if prefix == "STRING(" {
				return apiValues.STRING, int32(length), true
			}
			return apiValues.WSTRING, int32(length), true
		}
	}
	if iecName, _, ok := primitiveInfo(name); ok {
		name = iecName
	}
	valueType, ok := apiValues.PlcValueTypeByName(name)
	if !ok {
		return apiValues.NULL, -1, false
	}
	switch valueType {
	case apiValues.NULL, apiValues.Struct, apiValues.List, apiValues.RAW_BYTE_ARRAY:
		return apiValues.NULL, -1, false
	}
	return valueType, -1, true
}

// valueTypeForAdsTypeId is the value type of an entry from its numeric ADS type id, the last
// resort when no name in the entry is a type plc4x knows. The id says how the value is encoded,
// not what it means, so it is only consulted after the names. A function block or interface
// without members (ADST_BIGTYPE, no children) is stored as a pointer.
func valueTypeForAdsTypeId(entry driverModel.AdsDataTypeTableEntry) (apiValues.PlcValueType, int32, bool) {
	switch entry.GetDataType() {
	case driverModel.AdsDatatypeId_ADST_BIT:
		return apiValues.BOOL, -1, true
	case driverModel.AdsDatatypeId_ADST_INT8:
		return apiValues.SINT, -1, true
	case driverModel.AdsDatatypeId_ADST_UINT8:
		return apiValues.USINT, -1, true
	case driverModel.AdsDatatypeId_ADST_INT16:
		return apiValues.INT, -1, true
	case driverModel.AdsDatatypeId_ADST_UINT16:
		return apiValues.UINT, -1, true
	case driverModel.AdsDatatypeId_ADST_INT32:
		return apiValues.DINT, -1, true
	case driverModel.AdsDatatypeId_ADST_UINT32:
		return apiValues.UDINT, -1, true
	case driverModel.AdsDatatypeId_ADST_INT64:
		return apiValues.LINT, -1, true
	case driverModel.AdsDatatypeId_ADST_UINT64:
		return apiValues.ULINT, -1, true
	case driverModel.AdsDatatypeId_ADST_REAL32:
		return apiValues.REAL, -1, true
	case driverModel.AdsDatatypeId_ADST_REAL64:
		return apiValues.LREAL, -1, true
	case driverModel.AdsDatatypeId_ADST_STRING:
		// The size holds the terminating zero.
		if entry.GetSize() == 0 || entry.GetSize()-1 > maxStringLength {
			return apiValues.NULL, -1, false
		}
		return apiValues.STRING, int32(entry.GetSize() - 1), true
	case driverModel.AdsDatatypeId_ADST_WSTRING:
		if entry.GetSize() < 2 || entry.GetSize()/2-1 > maxStringLength {
			return apiValues.NULL, -1, false
		}
		return apiValues.WSTRING, int32(entry.GetSize()/2 - 1), true
	case driverModel.AdsDatatypeId_ADST_BIGTYPE:
		if len(entry.GetChildren()) == 0 && len(entry.GetArrayInfo()) == 0 {
			valueType, stringLength := unsignedOfSize(entry.GetSize())
			return valueType, stringLength, valueType != apiValues.NULL
		}
	}
	return apiValues.NULL, -1, false
}

// arrayItemType is the type of one element of a shape being decoded or encoded.
//
// A declared array names its element type in its own name ("ARRAY [0..9] OF DINT"), and that is
// where the shape usually comes from. A shape can also come from the address instead - a
// selection out of a location whose type is already the element type, as every direct array tag
// is ("0x4020/0[0..3]:DINT" resolves to DINT). Such a type names no element type because it *is*
// the element type, which is what the fallback says.
func (m *DriverContext) arrayItemType(dataType driverModel.AdsDataTypeTableEntry) (driverModel.AdsDataTypeTableEntry, error) {
	name := dataType.GetSecondaryName()
	// TwinCAT3 writes the whole declaration into the secondary name, so the element type is what
	// follows " OF ". TwinCAT2 puts the declaration in the main name and leaves the element type
	// alone in the secondary one, so there is nothing to strip.
	itemTypeName := name
	if separator := strings.Index(name, " OF "); separator >= 0 {
		itemTypeName = name[separator+4:]
	}
	// The element of an ARRAY [..] OF STRING(n) is one of the primitives TwinCAT2 leaves out of
	// the table, so the lookup has to be the one that synthesizes those. A value handler made
	// without a connection has no tables to look in.
	if m != nil {
		if itemType, ok := m.lookupDataType(itemTypeName); ok {
			return itemType, nil
		}
	}
	// Nothing named an element type, which is the address-derived shape the doc comment
	// describes: the type is already the element type.
	if !strings.Contains(name, " OF ") {
		return dataType, nil
	}
	return nil, fmt.Errorf("couldn't resolve array item type %s", itemTypeName)
}
