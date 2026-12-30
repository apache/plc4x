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
	"time"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

type Configuration struct {
	localRack  int32
	localSlot  int32
	remoteRack int32
	remoteSlot int32
	// localDeviceGroup and remoteDeviceGroup are encoded into the calling and the called TSAP.
	localDeviceGroup  readWriteModel.DeviceGroup
	remoteDeviceGroup readWriteModel.DeviceGroup
	pduSize           uint16
	maxAmqCaller      uint16
	maxAmqCallee      uint16
	controllerType    readWriteModel.ControllerType
	// readTimeout bounds how long a single request waits for its response.
	readTimeout time.Duration
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in s7.options and read
// by the generated ParseS7Options (s7_options.go). What is left here is what the specification
// cannot say: the mapping of the controller type and the device groups to the protocol's own enums.
//
// The rack and slot names carry the "cotp." prefix because that is the spelling PLC4J declares (its
// cotp transport configuration reads them under the transport's prefix) and the one every s7
// example in the documentation uses. The unprefixed names are reported as unknown.
func ParseFromOptions(localLog zerolog.Logger, options map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(localLog, options)
	defer reader.ReportUnknown("s7")

	parsed, err := ParseS7Options(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed)
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed S7Options) (Configuration, error) {
	controllerType, ok := readWriteModel.ControllerTypeByName(string(parsed.ControllerType))
	if !ok {
		// Unreachable as long as s7.options and the mspec's ControllerType agree, which
		// TestEveryDeclaredControllerTypeIsKnown checks.
		return Configuration{}, errors.Errorf("Unknown controller type %s", parsed.ControllerType)
	}
	// Unreachable failures as long as s7.options and the mspec's DeviceGroup agree, which
	// TestEveryDeclaredDeviceGroupIsKnown checks.
	localDeviceGroup, ok := readWriteModel.DeviceGroupByName(string(parsed.CotpLocalDeviceGroup))
	if !ok {
		return Configuration{}, errors.Errorf("Unknown device group %s", parsed.CotpLocalDeviceGroup)
	}
	remoteDeviceGroup, ok := readWriteModel.DeviceGroupByName(string(parsed.CotpRemoteDeviceGroup))
	if !ok {
		return Configuration{}, errors.Errorf("Unknown device group %s", parsed.CotpRemoteDeviceGroup)
	}
	return Configuration{
		localRack:         parsed.CotpLocalRack,
		localSlot:         parsed.CotpLocalSlot,
		remoteRack:        parsed.CotpRemoteRack,
		remoteSlot:        parsed.CotpRemoteSlot,
		localDeviceGroup:  localDeviceGroup,
		remoteDeviceGroup: remoteDeviceGroup,
		pduSize:           parsed.PduSize,
		maxAmqCaller:      parsed.MaxAmqCaller,
		maxAmqCallee:      parsed.MaxAmqCallee,
		controllerType:    controllerType,
		readTimeout:       parsed.ReadTimeout,
	}, nil
}

// withReadTimeout bounds a single request by read-timeout-ms. The codec turns the deadline of the
// context it is handed into the lifetime of its expectation (spi/default.defaultCodec.expect), so a
// deadline is all it takes to time a request out; a caller who brought a deadline of their own keeps
// it, as in the modbus driver. The returned cancel function has to be called once a result has been
// delivered: it releases the timer and tells the codec to drop the expectation if one is still
// registered.
func withReadTimeout(ctx context.Context, readTimeout time.Duration) (context.Context, context.CancelFunc) {
	if readTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, readTimeout)
}
