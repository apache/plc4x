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

package s7

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/options"
)

// Every item of a cyclic push carries a return code of its own, like the items of a read
// response. The subscriber dropped it and decoded the item's bytes whatever the code said: an item
// the PLC reported as not readable came out as an OK value when it still carried bytes, and as an
// internal error instead of the PLC's code when it carried none. A read of the same tag reports the
// PLC's code (decodeResponseCode).
func TestSubscriber_cyclicPushReportsTheReturnCodeOfAnItem(t *testing.T) {
	t.Skip("fails until the fix lands: the return code of a cyclic push item is not looked at")
	tests := []struct {
		name string
		data []byte
	}{
		{name: "with bytes", data: []byte{0x00, 0x04}},
		{name: "without bytes"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			subscriber := NewSubscriber(&Connection{}, options.WithCustomLogger(zerolog.Nop()))
			tag, err := NewTagHandler().ParseTag("%DB1.DBW0:INT")
			require.NoError(t, err)
			const jobId = 3
			handle := NewSubscriptionHandle(subscriber, "value", tag, subscriptionKindCyclic)
			handle.jobId = jobId
			subscriber.cyclicMutex.Lock()
			subscriber.cyclicHandlesByJob[jobId] = []*SubscriptionHandle{handle}
			subscriber.cyclicMutex.Unlock()
			events := make(chan apiModel.PlcSubscriptionEvent, 1)
			subscriber.Register(func(event apiModel.PlcSubscriptionEvent) { events <- event },
				[]apiModel.PlcSubscriptionHandle{handle})

			push := readWriteModel.NewS7MessageUserData(
				0,
				readWriteModel.NewS7ParameterUserData([]readWriteModel.S7ParameterUserDataItem{
					readWriteModel.NewS7ParameterUserDataItemCPUFunctions(
						0x12, 0x00, 0x02, 0x01, jobId,
						new(uint8(0)), new(uint8(1)), nil,
					),
				}),
				readWriteModel.NewS7PayloadUserData([]readWriteModel.S7PayloadUserDataItem{
					readWriteModel.NewS7PayloadUserDataItemCyclicServicesPush(
						readWriteModel.DataTransportErrorCode_OK, readWriteModel.DataTransportSize_OCTET_STRING, uint16(4+len(testCase.data)),
						1,
						[]readWriteModel.AssociatedValueType{
							readWriteModel.NewAssociatedValueType(readWriteModel.DataTransportErrorCode_ACCESS_DENIED,
								readWriteModel.DataTransportSize_BYTE_WORD_DWORD, uint16(len(testCase.data)), testCase.data),
						},
					),
				}),
			)
			require.True(t, subscriber.handleUserDataPush(push))

			select {
			case event := <-events:
				assert.Equal(t, decodeResponseCode(readWriteModel.DataTransportErrorCode_ACCESS_DENIED), event.GetResponseCode("value"))
			default:
				t.Fatal("the consumer got no event")
			}
		})
	}
}
