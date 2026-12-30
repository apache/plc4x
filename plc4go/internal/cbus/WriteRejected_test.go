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
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// A write the interface answers with a failed confirmation (here '#', not transmitted) did not
// happen. Its result comes once that answer is there and says so, instead of OK.
func TestWriter_aWriteTheInterfaceDidNotTransmitIsNotReportedAsOk(t *testing.T) {
	t.Skip("fails until the fix lands: Write delivers its result before the answer arrives (with the map the answer later fills in) and records every matching answer, failed confirmations included, as OK")
	driver := NewDriver(testutils.EnrichOptionsWithOptionsForTesting(t)...).(*Driver)
	driver.SetAwaitSetupComplete(false)
	t.Cleanup(func() { assert.NoError(t, driver.Close()) })
	connection, ti := slotTestConnection(t, driver)
	ti.SetWriteInterceptor(func(ti *test.TransportInstance, data []byte) {
		if len(data) < 2 || data[len(data)-1] != '\r' {
			return
		}
		alpha := data[len(data)-2]
		go func() {
			time.Sleep(50 * time.Millisecond)
			ti.FillReadBuffer([]byte{alpha, '#', '\r', '\n'})
		}()
	})

	// The writer of the connection's WriteRequestBuilder gets no logger; this one logs into the test.
	writer := NewWriter(&connection.alphaGenerator, connection.messageCodec, connection.tm, options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
	request, err := spiModel.NewDefaultPlcWriteRequestBuilder(connection.GetPlcTagHandler(), connection.GetPlcValueHandler(), writer).
		AddTag("off", NewSALTag(nil, readWriteModel.ApplicationIdContainer_LIGHTING_38, readWriteModel.LightingCommandType_OFF.PLC4XEnumName(), 1), spiValues.NewPlcBYTE(1)).
		Build()
	require.NoError(t, err)
	select {
	case result := <-request.Execute(testutils.TestContext(t)):
		require.NoError(t, result.GetErr())
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("off"))
		assert.Contains(t, result.GetResponse().GetTagNames(), "off", "the result came before the answer")
		// The result holds the map the answer is still written into: once the answer is in, it says OK.
		time.Sleep(500 * time.Millisecond)
		assert.NotEqual(t, apiModel.PlcResponseCode_OK, result.GetResponse().GetResponseCode("off"), "the failed confirmation was recorded as OK")
	case <-time.After(5 * time.Second):
		t.Fatal("the write did not end")
	}
}
