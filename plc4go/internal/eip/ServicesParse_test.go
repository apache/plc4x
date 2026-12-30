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

package eip

import (
	"context"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// A MultipleServiceRequest coming in from the device with a service count of 0 is malformed input;
// parsing it must end in an error, not in a division by zero.
func TestEipPacketParse_aMultipleServiceRequestWithNoServicesIsAnError(t *testing.T) {
	packet := readWriteModel.NewCipRRData(uint32(0x42), 0, []byte(DefaultSenderContext), 0, EmptyInterfaceHandle, 0,
		[]readWriteModel.TypeId{
			readWriteModel.NewNullAddressItem(),
			readWriteModel.NewUnConnectedDataItem(readWriteModel.NewMultipleServiceRequest(
				readWriteModel.NewServices([]uint16{}, []readWriteModel.CipService{}))),
		})
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.LittleEndian))
	require.NoError(t, packet.SerializeWithWriteBuffer(context.Background(), wb))
	data := wb.GetBytes()

	var parseErr error
	panicked := func() (panicked any) {
		defer func() { panicked = recover() }()
		rb := utils.NewReadBufferByteBased(data, utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))
		_, parseErr = readWriteModel.EipPacketParseWithBuffer[readWriteModel.EipPacket](context.Background(), rb, true)
		return nil
	}()

	require.Nil(t, panicked, "parsing panicked: %v", panicked)
	assert.Error(t, parseErr)
}
