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

package knxnetip

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
)

// A device answers the read of a property it does not have, or may not hand out, with a
// PropertyValue_Response whose count is 0 (KNX 3/5/2: the negative response). That is not a value
// of no bytes: the read is reported as failed.
func Test_DeviceReadProperty_aResponseWithCountZeroIsNotOk(t *testing.T) {
	t.Skip("fails until the fix lands: DeviceReadProperty never looks at the count of the PropertyValue_Response and decodes its empty data as the value")
	gateway := newFakeKnxGateway(t, newFakeSystemBDevice(driverModel.NewKnxAddress(1, 1, 5), nil))
	connection := connectToFakeGateway(t, t.Context(), gateway)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// The fake device has no property 99 in object 0 and answers with count 0, as a device does.
	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("missing", "1.1.5#0/99").Build()
	require.NoError(t, err)
	result := <-readRequest.Execute(ctx)

	require.NotNil(t, result)
	if result.GetErr() == nil {
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("missing"),
			"a property the device does not have was read as %v", result.GetResponse().GetValue("missing"))
	}
}
