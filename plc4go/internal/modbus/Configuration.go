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
	"time"

	"github.com/rs/zerolog"

	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration is what a modbus connection string can say about the connection as a whole. Ported
// from plc4j's ModbusTcpConfiguration, which the RTU and ASCII configurations repeat.
type Configuration struct {
	// unitIdentifier is the unit identifier (slave id) a tag that doesn't name one of its own is
	// addressed at. On RS485 several modbus devices share one line and are told apart by it.
	unitIdentifier uint8
	// defaultPayloadByteOrder is the byte order a tag that doesn't name one of its own is read and
	// written with.
	defaultPayloadByteOrder ByteOrder
	// pingAddress is the address Ping reads to find out whether the device is still there.
	pingAddress string
	// requestTimeout bounds how long a single request waits for its response.
	requestTimeout time.Duration
	// maxCoilsPerRequest is the widest run of coils or discrete inputs the read optimizer merges
	// into one request.
	maxCoilsPerRequest uint16
	// maxRegistersPerRequest is the widest run of registers the read optimizer merges into one
	// request. It applies to all three register areas; the extended registers are cut down further
	// where FC 0x14's framing demands it (see maxPerRequestFor).
	maxRegistersPerRequest uint16
	// singleCoilWrite sends a write of exactly one coil as FC 0x05 (write single coil) instead of
	// FC 0x0F (write multiple coils), for devices that implement only the former. A write of
	// several coils is FC 0x0F either way. Off by default, as in plc4j.
	singleCoilWrite bool
	// flavor is the framing this connection speaks. It is not something the connection string can
	// say - each driver speaks exactly one flavor and sets it on the configuration it hands to the
	// connection. The zero value is flavorTcp, so a configuration nobody told otherwise behaves
	// exactly as it did before the RTU flavor got a framing of its own.
	flavor modbusFlavor
}

// withFlavor returns a copy of the configuration that speaks the given flavor.
func (c Configuration) withFlavor(flavor modbusFlavor) Configuration {
	c.flavor = flavor
	return c
}

// adus is the factory that builds and reads the ADUs of the configured flavor.
func (c Configuration) adus() aduFactory {
	return c.flavor.adus()
}

// DefaultConfiguration is a connection without any options set.
func DefaultConfiguration() Configuration {
	configuration, err := configurationFrom(zerolog.Nop(), DefaultModbusTcpOptions())
	if err != nil {
		// The defaults come from modbus.options, and TestTheDefaultsAreValid holds them to being valid here.
		panic(err)
	}
	return configuration
}

// ParseFromOptions reads the connection options out of a parsed connection string.
//
// What the options are called, their types, ranges and defaults is declared in modbus.options and
// read by the generated ParseModbusTcpOptions (modbus_options.go). The three modbus drivers declare
// the same options there (TestTheThreeDriversDeclareTheSameOptions), so the modbus-tcp ones stand
// for all three. What is left here is what the specification cannot say.
func ParseFromOptions(localLog zerolog.Logger, connectionOptions map[string][]string) (Configuration, error) {
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	//
	// One name for one concept: "default-unit-identifier", the same as plc4j. This driver also
	// accepted "unit-identifier", which plc4j never declared - so one connection string set the
	// unit here and was ignored there. Worse, "unit-identifier" *is* the name UMAS uses, where it
	// means something subtly different: modbus has a per-tag override ({unit-id: 3}), so this is
	// a default, while UMAS has none, so its is absolute. Supplying the old name is reported.
	reader := spiOptions.NewOptionReader(localLog, connectionOptions)
	defer reader.ReportUnknown("modbus")

	parsed, err := ParseModbusTcpOptions(reader)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(localLog, parsed)
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(localLog zerolog.Logger, parsed ModbusTcpOptions) (Configuration, error) {
	byteOrder, ok := ByteOrderByName(string(parsed.DefaultPayloadByteOrder))
	if !ok {
		// Unreachable as long as modbus.options and ByteOrder agree, which
		// TestEveryDeclaredByteOrderIsKnown checks.
		return Configuration{}, errors.Errorf("default-payload-byte-order %s has no byte order", parsed.DefaultPayloadByteOrder)
	}

	// The ping address has to be a tag this driver can read, which only the tag handler knows.
	if _, err := NewTagHandler().ParseTag(parsed.PingAddress); err != nil {
		return Configuration{}, errors.Wrapf(err, "Error parsing ping-address %s", parsed.PingAddress)
	}

	defaults := DefaultModbusTcpOptions()
	return Configuration{
		unitIdentifier:          parsed.DefaultUnitIdentifier,
		defaultPayloadByteOrder: byteOrder,
		pingAddress:             parsed.PingAddress,
		requestTimeout:          parsed.RequestTimeout,
		// The two ceilings the read optimizer merges within. plc4j declares them on all three modbus
		// configurations and the website documents them, so a connection string that sets them is one
		// users have been told to write.
		maxCoilsPerRequest: clampPerRequest(localLog, "max-coils-per-request",
			parsed.MaxCoilsPerRequest, defaults.MaxCoilsPerRequest, maxCoilQuantity),
		maxRegistersPerRequest: clampPerRequest(localLog, "max-registers-per-request",
			parsed.MaxRegistersPerRequest, defaults.MaxRegistersPerRequest, maxRegisterQuantity),
		singleCoilWrite: parsed.SingleCoilWrite,
	}, nil
}

// clampPerRequest pins one of the two per-request ceilings to something usable. The generated parse
// has already refused what is not a number from 0 to 65535 (modbus.options declares that range).
//
// Clamp rather than reject. plc4j declares these as plain ints with no validation at all
// (ModbusTcpConfiguration and its RTU/ASCII siblings), so a connection string that opens a
// connection there must open one here too -- refusing it would make the option LESS portable
// than it was when plc4go ignored it entirely, which is the opposite of the point. modbus.options
// declares this as an "in plc4go" deviation.
//
// Zero would mean "no tag may ever be read" and the ceiling is what one request can physically
// carry, so both ends are pinned to something usable and the reason is logged.
func clampPerRequest(localLog zerolog.Logger, name string, value uint16, defaultValue uint16, ceiling uint16) uint16 {
	if value == 0 {
		localLog.Warn().Str("option", name).Uint16("value", value).Uint16("using", defaultValue).
			Msg("a per-request ceiling of zero would read nothing, so the default is used")
		return defaultValue
	}
	if value > ceiling {
		localLog.Warn().Str("option", name).Uint16("value", value).Uint16("using", ceiling).
			Msg("a per-request ceiling beyond what one modbus request can carry is clamped")
		return ceiling
	}
	return value
}

// withRequestTimeout bounds a single request. The codec turns the deadline of the context it is
// handed into the lifetime of its expectation (spi/default.defaultCodec.expect), so a deadline is
// all it takes to time a request out; a caller who brought a deadline of their own keeps it.
// The returned cancel function has to be called once a result has been delivered - it releases the
// timer and tells the codec to drop the expectation if one is still registered.
func withRequestTimeout(ctx context.Context, requestTimeout time.Duration) (context.Context, context.CancelFunc) {
	if requestTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, requestTimeout)
}
