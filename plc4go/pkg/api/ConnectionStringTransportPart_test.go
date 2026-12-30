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

package plc4go

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A driver:transport connection string whose transport part does not parse: the second url.Parse declares a new
// connectionUrl in the if block, which is nil on the error, and the log line of the error path reads its Opaque.
func Test_plcDriverManger_GetConnectionWithAnUnparsableTransportPartIsAnError(t *testing.T) {
	t.Skip("fails until the fix lands: the error path of the transport part dereferences the nil URL it just failed to parse")
	driver := NewMockPlcDriver(t)
	driver.EXPECT().GetProtocolName().Return("test").Maybe()
	m := &plcDriverManger{drivers: map[string]PlcDriver{"test": driver}, log: zerolog.Nop()}

	require.NotPanics(t, func() {
		_, err := m.GetConnection(t.Context(), "test:tcp://[::1")
		assert.Error(t, err)
	})
}
