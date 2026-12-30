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
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

// The interface answers the read of the installation MMI with block 0 but never sends the blocks at 88 and 176.
// getInstalledUnitAddressBytes (Browser.go) bounds the subscribe, the read and the unsubscribe by 2 s each, but
// waits for the missing blocks only on the caller's context, so a browse with a context without deadline never
// returns.
func TestBrowser_getInstalledUnitAddressBytes_missingMMIBlocksEndTheWait(t *testing.T) {
	t.Skip("fails until the fix lands: getInstalledUnitAddressBytes in internal/cbus/Browser.go waits for missing MMI blocks only on the caller's context")
	synctest.Test(t, func(t *testing.T) {
		subscriber := newFakeMMISubscriber()
		reader := &fakeMMIReader{
			readFn: func(_ context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, spiModel.NewDefaultPlcReadResponse(readRequest,
					map[string]apiModel.PlcResponseCode{"installationMMI": apiModel.PlcResponseCode_OK},
					map[string]apiValues.PlcValue{"installationMMI": mmiBlockValue(0, map[int]readWriteModel.GAVState{3: readWriteModel.GAVState_ON})},
				), nil)
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() {
			_, err := browser.getInstalledUnitAddressBytes(ctx)
			done <- err
		}()

		select {
		case <-done:
		case <-time.After(time.Minute):
			cancel()
			<-done
			t.Fatal("getInstalledUnitAddressBytes still waits for the missing MMI blocks after a minute")
		}
	})
}
