//go:build integration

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

// Package opcua_test contains end-to-end tests of the OPC UA driver against a real server: the
// Eclipse Milo test server plc4j's tests run (see the README). They are gated behind the
// `integration` build tag and the OPCUA_IT environment variable.
package opcua_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	"github.com/apache/plc4x/plc4go/pkg/api/drivers"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/pkg/api/transports"
)

const (
	envEnabled = "OPCUA_IT"      // master switch (must be set, e.g. OPCUA_IT=1)
	envServer  = "OPCUA_IT_HOST" // optional override of the server's host and port
)

func skipIfDisabled(t *testing.T) {
	t.Helper()
	if os.Getenv(envEnabled) == "" {
		t.Skip("OPCUA_IT not set; skipping. Start the Milo test server and set OPCUA_IT=1 (see the README).")
	}
}

func serverAddress() string {
	if address := os.Getenv(envServer); address != "" {
		return address
	}
	// The server advertises its endpoints as localhost:12686, and the driver only takes an endpoint
	// with the host, port and path it connected to.
	return "localhost:12686"
}

func connect(t *testing.T, ctx context.Context, parameters string) plc4go.PlcConnection {
	t.Helper()
	driverManager := plc4go.NewPlcDriverManager()
	drivers.RegisterOpcuaDriver(driverManager)
	transports.RegisterTcpTransport(driverManager)
	t.Cleanup(func() { assert.NoError(t, driverManager.Close()) })
	connectionString := "opcua:tcp://" + serverAddress() + "/milo"
	if parameters != "" {
		connectionString += "?" + parameters
	}
	connection, err := driverManager.GetConnection(ctx, connectionString)
	require.NoError(t, err, "connecting to %s", connectionString)
	require.True(t, connection.IsConnected())
	return connection
}

// connectErr connects to the main path and gives the connection or why it failed.
func connectErr(ctx context.Context, parameters string) (plc4go.PlcConnection, error) {
	driverManager := plc4go.NewPlcDriverManager()
	drivers.RegisterOpcuaDriver(driverManager)
	transports.RegisterTcpTransport(driverManager)
	defer func() { _ = driverManager.Close() }()
	connection, err := driverManager.GetConnection(ctx, "opcua:tcp://"+serverAddress()+"/milo?"+parameters)
	if err == nil {
		_ = connection.Close()
	}
	return connection, err
}

// Security policy None, anonymous: connect, read scalars of a few types, write them, read the
// written values back and close.
func TestOpcua_noneAnonymous_readWriteClose(t *testing.T) {
	skipIfDisabled(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	connection := connect(t, ctx, "")

	tags := map[string]string{
		"bool":   "ns=2;s=HelloWorld/ScalarTypes/Boolean;BOOL",
		"int16":  "ns=2;s=HelloWorld/ScalarTypes/Int16;INT",
		"int32":  "ns=2;s=HelloWorld/ScalarTypes/Int32;DINT",
		"uint32": "ns=2;s=HelloWorld/ScalarTypes/UInt32;UDINT",
		"float":  "ns=2;s=HelloWorld/ScalarTypes/Float;REAL",
		"double": "ns=2;s=HelloWorld/ScalarTypes/Double;LREAL",
		"string": "ns=2;s=HelloWorld/ScalarTypes/String;STRING",
	}
	readBuilder := connection.ReadRequestBuilder()
	for name, address := range tags {
		readBuilder.AddTagAddress(name, address)
	}
	readRequest, err := readBuilder.Build()
	require.NoError(t, err)
	readResult := <-readRequest.Execute(ctx)
	require.NoError(t, readResult.GetErr())
	for name := range tags {
		assert.Equal(t, apiModel.PlcResponseCode_OK, readResult.GetResponse().GetResponseCode(name), "read %s", name)
		t.Logf("read %s = %v", name, readResult.GetResponse().GetValue(name))
	}

	values := map[string]any{
		"bool":   true,
		"int16":  int16(-1234),
		"int32":  int32(-12345678),
		"uint32": uint32(305419896),
		"float":  float32(3.25),
		"double": 2.718281828459045,
		"string": "Hello PLC4X",
	}
	writeBuilder := connection.WriteRequestBuilder()
	for name, value := range values {
		writeBuilder.AddTagAddress(name, tags[name], value)
	}
	writeRequest, err := writeBuilder.Build()
	require.NoError(t, err)
	writeResult := <-writeRequest.Execute(ctx)
	require.NoError(t, writeResult.GetErr())
	for name := range values {
		assert.Equal(t, apiModel.PlcResponseCode_OK, writeResult.GetResponse().GetResponseCode(name), "write %s", name)
	}

	readResult = <-readRequest.Execute(ctx)
	require.NoError(t, readResult.GetErr())
	response := readResult.GetResponse()
	assert.Equal(t, true, response.GetValue("bool").GetBool())
	assert.Equal(t, int16(-1234), response.GetValue("int16").GetInt16())
	assert.Equal(t, int32(-12345678), response.GetValue("int32").GetInt32())
	assert.Equal(t, uint32(305419896), response.GetValue("uint32").GetUint32())
	assert.Equal(t, float32(3.25), response.GetValue("float").GetFloat32())
	assert.Equal(t, 2.718281828459045, response.GetValue("double").GetFloat64())
	assert.Equal(t, "Hello PLC4X", response.GetValue("string").GetString())

	require.NoError(t, connection.Close())
	assert.False(t, connection.IsConnected())
}
