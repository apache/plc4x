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
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
)

func TestParseFromOptions_controllerType(t *testing.T) {
	t.Run("default is ANY", func(t *testing.T) {
		configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
		require.NoError(t, err)
		assert.Equal(t, readWriteModel.ControllerType_ANY, configuration.controllerType)
	})
	t.Run("explicit type is parsed", func(t *testing.T) {
		configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
			"controller-type": {"S7_1200"},
		})
		require.NoError(t, err)
		assert.Equal(t, readWriteModel.ControllerType_S7_1200, configuration.controllerType)
	})
	t.Run("LOGO is distinct from S7_200", func(t *testing.T) {
		logoConfiguration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
			"controller-type": {"LOGO"},
		})
		require.NoError(t, err)
		s7200Configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
			"controller-type": {"S7_200"},
		})
		require.NoError(t, err)
		assert.NotEqual(t, logoConfiguration.controllerType, s7200Configuration.controllerType)
	})
	t.Run("unknown type errors", func(t *testing.T) {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
			"controller-type": {"S7_9000"},
		})
		assert.Error(t, err)
	})
}

func TestNewDriverContext_logoPduSizeOverride(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"controller-type": {"LOGO"},
	})
	require.NoError(t, err)
	driverContext, err := NewDriverContext(configuration)
	require.NoError(t, err)
	// LOGO devices only support small PDUs; the default of 1024 gets clamped to 480,
	// which then snaps to the nearest COTP TPDU size minus header overhead.
	assert.LessOrEqual(t, driverContext.PduSize, uint16(496))
	assert.Equal(t, readWriteModel.ControllerType_LOGO, driverContext.ControllerType)
}

// ControllerType of s7.options is a string type of the options; the driver maps it to the protocol's
// ControllerType. Every declared value has to map, and the mspec must have no value the options lack.
func TestEveryDeclaredControllerTypeIsKnown(t *testing.T) {
	for _, value := range ControllerTypeValues {
		_, ok := readWriteModel.ControllerTypeByName(string(value))
		assert.True(t, ok, "controller-type %s has no ControllerType", value)
	}
	assert.Len(t, readWriteModel.ControllerTypeValues, len(ControllerTypeValues))
}

func TestTheDefaultsAreTheDeclaredOnes(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, Configuration{
		localRack: 1, localSlot: 1, remoteRack: 0, remoteSlot: 0,
		localDeviceGroup:  readWriteModel.DeviceGroup_OTHERS,
		remoteDeviceGroup: readWriteModel.DeviceGroup_PG_OR_PC,
		pduSize:           1024, maxAmqCaller: 8, maxAmqCallee: 8,
		controllerType: readWriteModel.ControllerType_ANY,
		readTimeout:    10 * time.Second,
	}, configuration)
	assert.Equal(t, "tcp", S7DefaultTransport)
	assert.Equal(t, map[string][]string{"defaultTcpPort": {"102"}}, S7DefaultPortOptions())
}

func TestParseFromOptions_values(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"cotp.local-rack": {"2"}, "cotp.local-slot": {"3"}, "cotp.remote-rack": {"0"}, "cotp.remote-slot": {"-1"},
		"pdu-size": {"480"}, "max-amq-caller": {"2"}, "max-amq-callee": {"65535"},
	})
	require.NoError(t, err)
	assert.Equal(t, int32(2), configuration.localRack)
	assert.Equal(t, int32(3), configuration.localSlot)
	assert.Equal(t, int32(-1), configuration.remoteSlot)
	assert.Equal(t, uint16(480), configuration.pduSize)
	assert.Equal(t, uint16(2), configuration.maxAmqCaller)
	assert.Equal(t, uint16(65535), configuration.maxAmqCallee)

	for name, value := range map[string]string{
		"pdu-size": "65536", "max-amq-caller": "-1", "cotp.remote-slot": "x", "cotp.local-rack": "2147483648",
		"controller-type": "s7_1200",
	} {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{name: {value}})
		assert.Error(t, err, "%s=%s", name, value)
	}
}

// DeviceGroup of s7.options is a string type of the options; the driver maps it to the protocol's
// DeviceGroup. Every declared value has to map, and the mspec must have no value the options lack.
func TestEveryDeclaredDeviceGroupIsKnown(t *testing.T) {
	for _, value := range DeviceGroupValues {
		_, ok := readWriteModel.DeviceGroupByName(string(value))
		assert.True(t, ok, "device group %s has no DeviceGroup", value)
	}
	assert.Len(t, readWriteModel.DeviceGroupValues, len(DeviceGroupValues))
}

// The device groups go into the TSAPs, as plc4j's cotp transport configuration encodes them: the
// defaults give the TSAPs plc4go always used (0x0311 calling, 0x0100 called), and plc4j's
// S7CotpTransportConfigurationTest has the same 0x0223 for rack 2, slot 3 and OS.
func TestTheDeviceGroupsAreEncodedIntoTheTsaps(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)
	driverContext, err := NewDriverContext(configuration)
	require.NoError(t, err)
	assert.Equal(t, uint16(0x0311), driverContext.CallingTsapId)
	assert.Equal(t, uint16(0x0100), driverContext.CalledTsapId)

	configuration, err = ParseFromOptions(zerolog.Nop(), map[string][]string{
		"cotp.local-rack": {"2"}, "cotp.local-slot": {"3"}, "cotp.local-device-group": {"OS"},
		"cotp.remote-slot": {"1"}, "cotp.remote-device-group": {"OTHERS"},
	})
	require.NoError(t, err)
	driverContext, err = NewDriverContext(configuration)
	require.NoError(t, err)
	assert.Equal(t, uint16(0x0223), driverContext.CallingTsapId)
	assert.Equal(t, uint16(0x0301), driverContext.CalledTsapId)

	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"cotp.local-device-group": {"os"}})
	assert.Error(t, err, "the value is written as the specification lists it, as plc4j's Enum.valueOf wants it")
}

func TestParseFromOptions_readTimeout(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"read-timeout-ms": {"250"}})
	require.NoError(t, err)
	assert.Equal(t, 250*time.Millisecond, configuration.readTimeout)
	driverContext, err := NewDriverContext(configuration)
	require.NoError(t, err)
	assert.Equal(t, 250*time.Millisecond, driverContext.ReadTimeout)

	for _, value := range []string{"0", "-1", "x"} {
		_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{"read-timeout-ms": {value}})
		assert.Error(t, err, "read-timeout-ms=%s", value)
	}
}

func TestWithReadTimeout(t *testing.T) {
	t.Run("a context without a deadline gets the read timeout", func(t *testing.T) {
		ctx, cancel := withReadTimeout(context.Background(), time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.WithinDuration(t, time.Now().Add(time.Minute), deadline, 5*time.Second)
	})
	t.Run("the deadline of the caller is kept", func(t *testing.T) {
		callerCtx, callerCancel := context.WithTimeout(context.Background(), time.Hour)
		defer callerCancel()
		callerDeadline, _ := callerCtx.Deadline()
		ctx, cancel := withReadTimeout(callerCtx, time.Minute)
		defer cancel()
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.Equal(t, callerDeadline, deadline)
	})
	t.Run("no read timeout sets no deadline", func(t *testing.T) {
		ctx, cancel := withReadTimeout(context.Background(), 0)
		defer cancel()
		_, ok := ctx.Deadline()
		assert.False(t, ok)
	})
}
