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
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// url.Parse quotes the whole connection string in its error. GetConnection logs that error at ERROR level and
// returns it wrapped, so a connection string with a typo hands its password to the log and to the caller's
// error handling, past the redaction every other log line of GetConnection gets.
func Test_plcDriverManger_GetConnectionKeepsCredentialsOutOfAParseError(t *testing.T) {
	t.Skip("fails until the fix lands: the url.Parse error carrying the whole connection string is logged and returned as is")
	var logged bytes.Buffer
	m := &plcDriverManger{log: zerolog.New(&logged)}

	_, err := m.GetConnection(t.Context(), "test://bob:hunter2@host:502/%zz?password=hunter2")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
	assert.NotContains(t, logged.String(), "hunter2")
}
