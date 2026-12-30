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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
)

// A user-data message whose parameter announces no items but which carries a payload: the payload
// items take their function group, type and subfunction from the parameter's first item, which is
// not there. The generated parser indexed it anyway and panicked (index out of range); the codec's
// receive worker recovered that, and the TCP transport classified the recovered panic as fatal and
// closed the connection, on one frame. Parsing has to end in an error.
func TestTPKTPacketParse_userDataWithoutParameterItemsIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: the user-data payload parser indexes the first parameter item without checking there is one")
	frame := []byte{
		0x03, 0x00, 0x00, 0x17, // TPKT, 23 bytes
		0x02, 0xf0, 0x80, // COTP data, last data unit
		0x32, 0x07, 0x00, 0x00, // S7 user data
		0x00, 0x01, // TPDU reference
		0x00, 0x02, // parameter length
		0x00, 0x04, // payload length
		0x00, 0x00, // user-data parameter, no items
		0xff, 0x09, 0x00, 0x00, // a payload item
	}

	var err error
	assert.NotPanics(t, func() {
		_, err = readWriteModel.TPKTPacketParse(context.Background(), frame)
	})
	assert.Error(t, err)
}
