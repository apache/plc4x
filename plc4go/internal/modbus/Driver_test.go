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

package modbus

import (
	"context"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// connectingDriver is what the three modbus drivers have in common for this test.
type connectingDriver interface {
	GetConnection(ctx context.Context, transportUrl url.URL, transports map[string]transports.Transport, driverOptions map[string][]string) (plc4go.PlcConnection, error)
}

// TestDriversHandTheTransportTheModbusPorts makes sure every modbus driver tells the transport the
// port a modbus device listens on, so a connection string without one works: 502 over TCP and over
// UDP, as plc4j's transport configurations and modbus.options say.
func TestDriversHandTheTransportTheModbusPorts(t *testing.T) {
	drivers := map[string]func(...options.WithOption) connectingDriver{
		"modbus-tcp":   func(o ...options.WithOption) connectingDriver { return NewModbusTcpDriver(o...) },
		"modbus-rtu":   func(o ...options.WithOption) connectingDriver { return NewModbusRtuDriver(o...) },
		"modbus-ascii": func(o ...options.WithOption) connectingDriver { return NewModbusAsciiDriver(o...) },
	}
	for code, newDriver := range drivers {
		t.Run(code, func(t *testing.T) {
			_options := testutils.EnrichOptionsWithOptionsForTesting(t)
			driver := newDriver(_options...)
			driverOptions := map[string][]string{}
			connection, err := driver.GetConnection(testutils.TestContext(t),
				url.URL{Scheme: "test", Host: "hurz"},
				map[string]transports.Transport{"test": test.NewTransport(_options...)},
				driverOptions)
			require.NoError(t, err)
			t.Cleanup(func() {
				assert.NoError(t, connection.Close())
			})
			assert.Equal(t, []string{"502"}, driverOptions["defaultTcpPort"])
			assert.Equal(t, []string{"502"}, driverOptions["defaultUdpPort"])
		})
	}
}
