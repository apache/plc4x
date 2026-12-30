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

package opcua

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
)

// A DataValue can carry a value and a status at once. With a Bad status the value is not the node's value (a
// server answers BadSensorFailure next to the last or a default value); readResponse looks at the status only
// when no value is specified, so the read reports OK with that value.
func TestReadResponse_aValueWithABadStatusIsNotOk(t *testing.T) {
	t.Skip("fails until the fix lands: readResponse ignores the status code of a DataValue that also carries a value")
	value := readWriteModel.NewVariantInt32(false, false, nil, nil, nil, []int32{42})
	status := readWriteModel.NewStatusCode(uint32(readWriteModel.OpcuaStatusCode_BadSensorFailure))
	dataValue := readWriteModel.NewDataValue(false, false, false, false, true, true, value, status, nil, nil, nil, nil)

	_, responseCodes, _ := readResponse(zerolog.Nop(), nil, []string{"sensor"}, []readWriteModel.DataValue{dataValue})
	assert.NotEqual(t, apiModel.PlcResponseCode_OK, responseCodes["sensor"])
}
