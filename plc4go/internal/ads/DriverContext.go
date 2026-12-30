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
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

type DriverContext struct {
	connectionId  string
	invokeId      uint32
	adsVersion    string
	deviceName    string
	isTwinCat2    bool
	symbolVersion uint8
	onlineVersion uint32
	// The tables are replaced as a whole when they are loaded again, never changed in place;
	// tablesMutex guards which ones are current.
	tablesMutex             sync.RWMutex
	dataTypeTable           map[string]driverModel.AdsDataTypeTableEntry
	symbolTable             map[string]driverModel.AdsSymbolTableEntry
	awaitSetupComplete      bool
	awaitDisconnectComplete bool
	// skipSymbolAndDataTypeTables is set when the connection was configured not to upload the
	// tables (load-symbol-and-data-type-tables=false). Only direct addresses can be used then.
	skipSymbolAndDataTypeTables bool
}

// lookupDataType resolves a type name against the uploaded data-type table.
//
// TwinCAT2 uploads only the complex types, so every primitive a symbol, a struct member or a
// direct address names is absent from the table and has to be synthesized instead. TwinCAT3
// uploads the primitives, and the device tells us which one it is, so the synthesis is reached
// only where it is needed rather than wherever a lookup happens to miss. Without the tables
// there is nothing to look up, and the primitive a direct address names is synthesized on
// either version.
func (d *DriverContext) lookupDataType(name string) (driverModel.AdsDataTypeTableEntry, bool) {
	d.tablesMutex.RLock()
	dataTypeTable := d.dataTypeTable
	d.tablesMutex.RUnlock()
	if entry, ok := dataTypeTable[name]; ok {
		return entry, true
	}
	if d.isTwinCat2 || d.skipSymbolAndDataTypeTables {
		if entry := SynthesizePrimitiveType(name); entry != nil {
			return entry, true
		}
	}
	return nil, false
}

// errSymbolTableNotLoaded is why a symbolic address is refused on a connection that did not
// upload the symbol table: the symbol may well exist, there is just nothing to look it up in.
var errSymbolTableNotLoaded = errors.New("the symbol table was not loaded " +
	"(load-symbol-and-data-type-tables=false), so only direct addresses can be used")

// checkSymbolTableLoaded refuses a symbolic address on a connection that did not upload the
// symbol table, with an error that says why rather than that the symbol does not exist.
func (d *DriverContext) checkSymbolTableLoaded() error {
	if !d.skipSymbolAndDataTypeTables {
		return nil
	}
	return errSymbolTableNotLoaded
}

// lookupSymbol resolves a symbol name against the uploaded symbol table.
//
// IEC 61131-3 identifiers are case insensitive, and a TwinCAT 2 device publishes every symbol
// name in upper case, so an address written the way the variable is declared ("MAIN.myBool")
// does not match the table verbatim. An exact match always wins, and the fallback is reached
// only on a device that reported itself as TwinCAT 2, so lookup on TwinCAT 3 is unchanged.
func (m *DriverContext) lookupSymbol(name string) (driverModel.AdsSymbolTableEntry, bool) {
	symbolTable := m.getSymbolTable()
	if entry, ok := symbolTable[name]; ok {
		return entry, true
	}
	if m.isTwinCat2 {
		for symbolName, entry := range symbolTable {
			if strings.EqualFold(symbolName, name) {
				return entry, true
			}
		}
	}
	return nil, false
}

// childByName finds a member of a struct by name, case insensitively for the same reason as
// lookupSymbol and under the same condition. Exact matches are preferred.
func (m *DriverContext) childByName(dataType driverModel.AdsDataTypeTableEntry, name string) (driverModel.AdsDataTypeTableEntry, bool) {
	for _, child := range dataType.GetChildren() {
		if child.GetMainName() == name {
			return child, true
		}
	}
	if m.isTwinCat2 {
		for _, child := range dataType.GetChildren() {
			if strings.EqualFold(child.GetMainName(), name) {
				return child, true
			}
		}
	}
	return nil, false
}

// setTables makes the given tables the current ones.
func (m *DriverContext) setTables(dataTypeTable map[string]driverModel.AdsDataTypeTableEntry, symbolTable map[string]driverModel.AdsSymbolTableEntry) {
	m.tablesMutex.Lock()
	defer m.tablesMutex.Unlock()
	m.dataTypeTable = dataTypeTable
	m.symbolTable = symbolTable
}

// getSymbolTable returns the current symbol table, which is never changed in place.
func (m *DriverContext) getSymbolTable() map[string]driverModel.AdsSymbolTableEntry {
	m.tablesMutex.RLock()
	defer m.tablesMutex.RUnlock()
	return m.symbolTable
}

func NewDriverContext(configuration model.Configuration) (*DriverContext, error) {
	return &DriverContext{
		invokeId:                    0,
		skipSymbolAndDataTypeTables: configuration.SkipSymbolAndDataTypeTables,
	}, nil
}

func (m *DriverContext) clear() {
	m.connectionId = ""
	m.invokeId = 0
	m.adsVersion = ""
	m.deviceName = ""
	m.isTwinCat2 = false
	m.symbolVersion = 0
	m.onlineVersion = 0
	m.setTables(map[string]driverModel.AdsDataTypeTableEntry{}, map[string]driverModel.AdsSymbolTableEntry{})
	// awaitSetupComplete/awaitDisconnectComplete and skipSymbolAndDataTypeTables are
	// configuration handed down from the driver, not session state - clearing must not reset
	// them.
}

func (m *DriverContext) getDirectTagForSymbolTag(symbolicPlcTag model.SymbolicPlcTag) (*model.DirectPlcTag, error) {
	address := symbolicPlcTag.SymbolicAddress
	if err := m.checkSymbolTableLoaded(); err != nil {
		return nil, errors.Wrapf(err, "can't resolve the symbolic address %s", address)
	}
	addressSegments := strings.Split(address, ".")
	var symbolName string
	var remainingSegments []string
	if len(addressSegments) == 1 {
		symbolName = addressSegments[0]
		remainingSegments = []string{}
	} else if len(addressSegments) > 1 {
		symbolName = addressSegments[0] + "." + addressSegments[1]
		remainingSegments = addressSegments[2:]
	} else {
		return nil, fmt.Errorf("can't resolve empty address")
	}

	symbolEntry, ok := m.lookupSymbol(symbolName)
	if !ok {
		return nil, fmt.Errorf("couldn't find symbol with name %s", symbolName)
	}
	dataTypeEntry, ok := m.lookupDataType(symbolEntry.GetDataTypeName())
	if !ok {
		return nil, fmt.Errorf("couldn't find data type with name %s for symbol %s", symbolEntry.GetDataTypeName(), symbolName)
	}
	return m.resolveDirectTag(remainingSegments, dataTypeEntry, symbolEntry.GetGroup(), symbolEntry.GetOffset())
}

func (m *DriverContext) resolveDirectTag(remainingSegments []string, currentDatatype driverModel.AdsDataTypeTableEntry, indexGroup uint32, indexOffset uint32) (*model.DirectPlcTag, error) {
	if len(remainingSegments) == 0 {
		return &model.DirectPlcTag{
			IndexGroup:   indexGroup,
			IndexOffset:  indexOffset,
			ValueType:    m.getDataTypeForDataTypeTableEntry(currentDatatype),
			StringLength: m.getStringLengthForDataTypeTableEntry(currentDatatype),
			DataType:     currentDatatype,
			ArrayInfo:    m.getArrayInfoForDataTypeTableEntry(currentDatatype),
		}, nil
	}

	currentSegment := remainingSegments[0]
	remainingSegments = remainingSegments[1:]
	if child, ok := m.childByName(currentDatatype, currentSegment); ok {
		childDataType, ok := m.lookupDataType(child.GetSecondaryName())
		if !ok {
			return nil, fmt.Errorf("couldn't find data type with name %s", child.GetSecondaryName())
		}
		return m.resolveDirectTag(remainingSegments, childDataType, indexGroup, indexOffset+child.GetOffset())
	}
	return nil, fmt.Errorf("couldn't find child with name %s in type %s", currentSegment, currentDatatype.GetSecondaryName())
}

func (m *DriverContext) getDataTypeForDataTypeTableEntry(entry driverModel.AdsDataTypeTableEntry) apiValues.PlcValueType {
	if len(entry.GetArrayInfo()) > 0 {
		return apiValues.List
	}
	// An alias of a struct is the struct, an enum is its base type.
	entry = m.underlyingType(entry)
	if len(entry.GetChildren()) > 0 || isEmptyStruct(entry) {
		return apiValues.Struct
	}
	plcValueType, _ := m.leafValueType(entry)
	return plcValueType
}

func (m *DriverContext) getStringLengthForDataTypeTableEntry(entry driverModel.AdsDataTypeTableEntry) int32 {
	if len(entry.GetArrayInfo()) > 0 {
		return 0
	}
	plcValueType, stringLength := m.leafValueType(entry)
	if plcValueType != apiValues.STRING && plcValueType != apiValues.WSTRING {
		return 0
	}
	return stringLength
}

func (m *DriverContext) getArrayInfoForDataTypeTableEntry(entry driverModel.AdsDataTypeTableEntry) []apiModel.ArrayInfo {
	var arrayInfos []apiModel.ArrayInfo
	for _, adsArrayInfo := range entry.GetArrayInfo() {
		arrayInfo := spiModel.DefaultArrayInfo{
			LowerBound: adsArrayInfo.GetLowerBound(),
			UpperBound: adsArrayInfo.GetUpperBound(),
			// The device declared this an array, which is what Range records; without it the shape
			// rule reads the dimension as a bare index and reports the array as a scalar. The
			// declared lower bound is also the base, so an address using the PLC's own indices
			// lines up with it.
			Base:  adsArrayInfo.GetLowerBound(),
			Range: true,
		}
		arrayInfos = append(arrayInfos, &arrayInfo)
	}
	return arrayInfos
}

func (m *DriverContext) getInvokeId() uint32 {
	// Calculate a new transaction identifier
	transactionIdentifier := atomic.AddUint32(&m.invokeId, 1)
	if transactionIdentifier > math.MaxUint8 {
		transactionIdentifier = 1
		atomic.StoreUint32(&m.invokeId, 1)
	}
	return transactionIdentifier
}
