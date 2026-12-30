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

	"github.com/stretchr/testify/assert"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

// A monitored SAL whose optional parts are missing - the SAL data, or on a long form that names a
// bridge the reply network - ends the frame early; the parser leaves them nil. Handing such a SAL
// to the subscribers must not panic: the panic ends the SAL handler goroutine for good, after
// which the monitored SAL channel fills and blocks the receive worker of the connection.
func TestSubscriber_handleMonitoredSAL_aSalWithoutItsOptionalPartsDoesNotPanic(t *testing.T) {
	t.Skip("fails until the fix lands: offerSAL dereferences the SAL data and the reply network without checking that the frame carried them")
	for name, sal := range map[string]readWriteModel.MonitoredSAL{
		"short form without SAL data": readWriteModel.NewMonitoredSALShortFormBasicMode(
			0, 0, nil, nil, nil, readWriteModel.ApplicationIdContainer_LIGHTING_38, nil),
		"long form to a bridge without reply network": readWriteModel.NewMonitoredSALLongFormSmartMode(
			0x05, 0x01, nil, readWriteModel.NewBridgeAddress(1), readWriteModel.ApplicationIdContainer_LIGHTING_38, nil, nil, nil),
	} {
		t.Run(name, func(t *testing.T) {
			handle := NewSubscriptionHandle(nil, "sal", NewSALMonitorTag(nil, nil, 1), apiModel.SubscriptionEvent, 0)
			registration := spiModel.NewDefaultPlcConsumerRegistration(nil, nil, handle).(*spiModel.DefaultPlcConsumerRegistration)
			subscriber := &Subscriber{consumers: map[*spiModel.DefaultPlcConsumerRegistration]apiModel.PlcSubscriptionEventConsumer{
				registration: func(apiModel.PlcSubscriptionEvent) {},
			}}

			assert.NotPanics(t, func() { subscriber.handleMonitoredSAL(sal) })
		})
	}
}
