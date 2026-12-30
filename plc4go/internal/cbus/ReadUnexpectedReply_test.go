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

package cbus

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// A read the interface confirms with a reply that is no encoded reply (here a power-up reply,
// "++") cannot be mapped. The read ends at once with a failure code; the unmapped reply must not
// panic in the codec and leave the read waiting for its timeout.
func TestReader_aConfirmationWithAPowerUpReplyEndsTheReadAsFailed(t *testing.T) {
	t.Skip("fails until the fix lands: readSync asserts the embedded reply to ReplyEncodedReply unchecked, panics in the codec's handler and the read waits for its timeout")
	driver := NewDriver(testutils.EnrichOptionsWithOptionsForTesting(t)...).(*Driver)
	driver.SetAwaitSetupComplete(false)
	t.Cleanup(func() { assert.NoError(t, driver.Close()) })
	connection, ti := slotTestConnection(t, driver)
	ti.SetWriteInterceptor(func(ti *test.TransportInstance, data []byte) {
		if isIdentifyRequest(data) {
			ti.FillReadBuffer([]byte{data[len(data)-2], '.', '+', '+', '\r', '\n'})
		}
	})

	start := time.Now()
	select {
	case result := <-identifyTypeRead(t, testutils.TestContext(t), connection):
		assert.Less(t, time.Since(start), 2*time.Second, "the read waited for its timeout")
		if result.GetErr() == nil {
			assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("type"))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not end")
	}
}
