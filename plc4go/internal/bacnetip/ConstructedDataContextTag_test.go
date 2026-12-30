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

package bacnetip

import (
	"testing"

	"github.com/stretchr/testify/assert"

	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
)

// A property the parser has no type for (a proprietary property, for example) comes as
// BACnetConstructedDataUnspecified, whose elements constructedDataToPlcValue hands to elementsToPlcValue.
// They may be context tagged, as structured BACnet values are. elementsToPlcValue (ValueDecoder.go) reads only
// the application tag of an element, so a context-tagged element becomes PlcNULL, and the read
// (Reader.go decodeComplexAck) reports OK with a NULL for data the device did send.
func TestElementsToPlcValue_aContextTaggedElementIsNotReadAsNull(t *testing.T) {
	t.Skip("fails until the fix lands: elementsToPlcValue in internal/bacnetip/ValueDecoder.go reads a context-tagged element as NULL, and the read reports it as OK")
	element := readWriteModel.NewBACnetConstructedDataElement(
		readWriteModel.CreateBACnetTagHeaderBalanced(true, 0, 1), nil,
		readWriteModel.CreateBACnetContextTagUnsignedInteger(0, 42), nil)

	value := elementsToPlcValue([]readWriteModel.BACnetConstructedDataElement{element})

	assert.NotEqual(t, apiValues.NULL, value.GetPlcValueType(), "the context-tagged element was read as NULL")
}
