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

package bacnetip

import (
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration captures driver-level options parsed from the connection URL, declared in
// bacnetip.options under kebab-case names (max-apdu-length-accepted for MaxApduLengthAccepted).
//
//go:generate go tool plc4xGenerator -type=Configuration
type Configuration struct {
	// MaxApduLengthAccepted is the largest APDU we will accept from peers, in octets.
	// Default 1476 (the largest fragment that fits a standard Ethernet MTU). Used to
	// derive MaxApduLengthAccepted enum constants at runtime.
	MaxApduLengthAccepted uint16

	// SegmentationSupported declares this driver's segmentation capabilities. One of
	// "segmented-both", "segmented-transmit", "segmented-receive", "no-segmentation".
	SegmentationSupported string

	// MaxSegmentsAccepted is the largest number of APDU segments we will accept in a
	// segmented response. Default 16.
	MaxSegmentsAccepted uint8

	// ApduTimeout is how long each attempt of a confirmed request that is not sent
	// in segments waits for its answer (read, write, SubscribeCOV).
	ApduTimeout time.Duration

	// ApduRetries is how often a confirmed request (or a segment of a segmented
	// request) is sent again when the device does not answer or acknowledge it.
	ApduRetries uint8

	// CovLifetimeSeconds is the default SubscribeCOV lifetime (and refresh interval will
	// be lifetime/2). 0 means "indefinite" per BACnet spec.
	CovLifetimeSeconds uint32

	// DiscoveryTimeoutSeconds bounds the WhoIs broadcast wait time. Replaces the older
	// hardcoded 60-second wait inherited from the alpha discoverer.
	DiscoveryTimeoutSeconds uint32

	// RemoteNetwork is the BACnet network number of this connection's target device
	// when it sits behind a BACnet router (ASHRAE 135 clause 6). The connection's
	// transport host is then the ROUTER's IP; every outgoing NPDU carries a
	// destination specifier (DNET=RemoteNetwork, DADR=RemoteAddress, hop count 255)
	// so the router forwards it onto that network, and replies arrive with the
	// device's source specifier mirrored back. 0 (default) means the target is on
	// the local segment and NPDUs stay specifier-free.
	RemoteNetwork uint16

	// RemoteAddress is the target device's MAC address on RemoteNetwork, required
	// when RemoteNetwork is set. For BACnet/IP-to-BACnet/IP routing use
	// "<ip>:<port>" (encoded as the 6-byte B/IP DADR); for other datalinks a hex
	// string ("0x0C") supplies the raw MAC octets.
	RemoteAddress string

	// PeerMaxApduLengthAccepted is the target device's MaxApduLengthAccepted in
	// octets, as the device declared it in its I-Am. When a confirmed request's
	// APDU would exceed this, the driver sends it as a segmented request
	// (ASHRAE 135 clause 5.4) — provided PeerSegmentationSupported allows it.
	// 0 (default) means unknown: requests are never segmented and an oversized
	// request fails fast instead of provoking an abort from the device.
	PeerMaxApduLengthAccepted uint16

	// PeerSegmentationSupported is the target device's segmentation capability
	// from its I-Am: "segmented-both", "segmented-transmit", "segmented-receive"
	// or "no-segmentation". Segmented requests are only sent when the peer can
	// RECEIVE segments ("segmented-both"/"segmented-receive"). Empty (default)
	// means unknown and is treated as "no-segmentation".
	PeerSegmentationSupported string
}

// ParseFromOptions reads the connection options out of a parsed connection string and reports the ones
// nothing read.
//
// What the options are called, their types, ranges and defaults is declared in bacnetip.options and read by
// the generated ParseBacnetIpOptions (bacnetip_options.go); only the names and values written there are taken.
func ParseFromOptions(log zerolog.Logger, optionsMap map[string][]string) (Configuration, error) {
	parsed, err := parseOptions(log, optionsMap, true)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// ParseFromOptionsQuietly is ParseFromOptions without the report of options nothing read.
//
// This driver parses the same options twice: the driver reads them early to refuse a bad one and to give the
// discoverer its timeout, and the connection reads them again when it is built.
// Reporting from both printed every warning twice, so one bad option told the operator about itself twice -
// which reads like two problems. The connection's parse is the one that reports, being the one whose result
// the connection actually uses.
func ParseFromOptionsQuietly(log zerolog.Logger, optionsMap map[string][]string) (Configuration, error) {
	parsed, err := parseOptions(log, optionsMap, false)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// parseOptions reads the declared options, with or without the report of options nothing read.
func parseOptions(log zerolog.Logger, optionsMap map[string][]string, report bool) (BacnetIpOptions, error) {
	if !report {
		log = zerolog.Nop()
	}
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(log, optionsMap)
	// The connection reads traceEnabled.
	reader.Ignore("traceEnabled")
	if report {
		defer reader.ReportUnknown("bacnet-ip")
	}
	parsed, err := ParseBacnetIpOptions(reader)
	if err != nil {
		// The generated parser stops at the value it refuses; the declared options after it were not
		// read, and reporting them as not known on top of the refusal would be wrong. An option plc4go
		// does not have is still reported.
		for _, declaration := range BacnetIpOptionsDeclarations {
			if declaration.NotHere == "" {
				reader.Ignore(declaration.Name)
			}
		}
		return BacnetIpOptions{}, err
	}
	return parsed, nil
}

// configurationFrom turns the declared options into the configuration a connection works with.
func configurationFrom(parsed BacnetIpOptions) Configuration {
	return Configuration{
		MaxApduLengthAccepted:     parsed.MaxApduLengthAccepted,
		SegmentationSupported:     parsed.SegmentationSupported,
		MaxSegmentsAccepted:       parsed.MaxSegmentsAccepted,
		ApduTimeout:               parsed.ApduTimeout,
		ApduRetries:               parsed.ApduRetries,
		CovLifetimeSeconds:        parsed.CovLifetimeSeconds,
		DiscoveryTimeoutSeconds:   parsed.DiscoveryTimeoutSeconds,
		RemoteNetwork:             parsed.RemoteNetwork,
		RemoteAddress:             parsed.RemoteAddress,
		PeerMaxApduLengthAccepted: parsed.PeerMaxApduLengthAccepted,
		PeerSegmentationSupported: parsed.PeerSegmentationSupported,
	}
}

// createDefaultConfiguration is the configuration of a connection string that sets no option.
func createDefaultConfiguration() Configuration {
	return configurationFrom(DefaultBacnetIpOptions())
}
