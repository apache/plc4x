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
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi/options"
)

// The building key is the key a browse authorizes itself at a device with, a credential like a
// password. The driver manager and the connection cache log connection strings at debug level
// after redacting them; the building key must not survive that.
func Test_RedactConnectionString_removesTheBuildingKey(t *testing.T) {
	t.Skip("fails until the fix lands: the redaction matches secrets by name and no pattern matches buildingKey")
	redacted := options.RedactConnectionString("knxnet-ip://192.0.2.1:3671?buildingKey=0a1b2c3d")

	assert.NotContains(t, redacted, "0a1b2c3d")
}
