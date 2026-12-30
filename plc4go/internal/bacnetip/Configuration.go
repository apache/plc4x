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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

// Configuration captures driver-level options parsed from the connection URL, declared in
// bacnetip.options under kebab-case names (local-device-id for LocalDeviceId).
//
//go:generate go tool plc4xGenerator -type=Configuration
type Configuration struct {
	// LocalDeviceId is the BACnet device-instance number this driver claims when issuing
	// IAm and identifying itself in confirmed-request initiators. Range 0..4194303.
	LocalDeviceId uint32

	// LocalNetworkNumber is the BACnet network number for this driver's NPDU source
	// address. 0 means "same network as the destination" (i.e. local IP segment).
	LocalNetworkNumber uint16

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

	// VendorId is the BACnet Vendor Id this driver advertises. Apache PLC4X uses 0x4D4D
	// ("MM") by convention until a real allocation is registered with ASHRAE.
	VendorId uint16

	// ForeignDeviceBBMD is parsed and not used: a connection does not register as a
	// foreign device. An application that needs broadcasts from another IP subnet
	// registers its own listener on the BACnet port with the BBMD and names the BBMD
	// to Discover (discovery option bbmd-addresses).
	ForeignDeviceBBMD string

	// ForeignDeviceTTL is parsed and not used, see ForeignDeviceBBMD.
	ForeignDeviceTTL uint16

	// ApduTimeoutMs is the per-request timeout in milliseconds before the transaction
	// manager surfaces a timeout error.
	ApduTimeoutMs uint32

	// ApduRetries is the number of transparent retransmits attempted on confirmed
	// services before failing the request.
	ApduRetries uint8

	// CovLifetimeSeconds is the default SubscribeCOV lifetime (and refresh interval will
	// be lifetime/2). 0 means "indefinite" per BACnet spec.
	CovLifetimeSeconds uint32

	// DiscoveryTimeoutSeconds bounds the WhoIs broadcast wait time. Replaces the older
	// hardcoded 60-second wait inherited from the alpha discoverer.
	DiscoveryTimeoutSeconds uint32

	// StaticDevices lets users seed the DeviceInfoCache with peers that won't respond to
	// WhoIs (e.g. routed devices on a network with no BBMD). Comma-separated entries
	// of the form "<deviceId>@<network>:<host>:<port>".
	StaticDevices string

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

// legacyOptionNames are the names this driver read before bacnetip.options declared its options, by the
// declared name: the fields of Configuration, matched in any case (LocalDeviceId, localdeviceid). plc4j never
// read them, and the options specification has no aliases, so they are kept here: a connection string that
// uses one still means what it meant, with a warning that names the declared spelling. When both spellings
// are given, the old one wins, as the old spellings of the ads driver do.
var legacyOptionNames = map[string]string{
	"local-device-id":               "LocalDeviceId",
	"local-network-number":          "LocalNetworkNumber",
	"max-apdu-length-accepted":      "MaxApduLengthAccepted",
	"segmentation-supported":        "SegmentationSupported",
	"max-segments-accepted":         "MaxSegmentsAccepted",
	"vendor-id":                     "VendorId",
	"foreign-device-bbmd":           "ForeignDeviceBBMD",
	"foreign-device-ttl":            "ForeignDeviceTTL",
	"apdu-timeout-ms":               "ApduTimeoutMs",
	"apdu-retries":                  "ApduRetries",
	"cov-lifetime-seconds":          "CovLifetimeSeconds",
	"discovery-timeout-seconds":     "DiscoveryTimeoutSeconds",
	"static-devices":                "StaticDevices",
	"remote-network":                "RemoteNetwork",
	"remote-address":                "RemoteAddress",
	"peer-max-apdu-length-accepted": "PeerMaxApduLengthAccepted",
	"peer-segmentation-supported":   "PeerSegmentationSupported",
}

// ParseFromOptions reads the connection options out of a parsed connection string and reports the ones
// nothing read.
//
// What the options are called, their types, ranges and defaults is declared in bacnetip.options and read by
// the generated ParseBacnetIpOptions (bacnetip_options.go). What is left here is what the specification
// cannot say: the old spellings of the names and values this driver took.
func ParseFromOptions(log zerolog.Logger, optionsMap map[string][]string) (Configuration, error) {
	parsed, err := parseOptions(log, optionsMap, true)
	if err != nil {
		return Configuration{}, err
	}
	return configurationFrom(parsed), nil
}

// ParseFromOptionsQuietly is ParseFromOptions without the report of options nothing read.
//
// This driver parses the same options twice: the driver reads them early to refuse a bad one, to give the
// discoverer its timeout and to bind its port, and the connection reads them again when it is built.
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

// parseOptions reads the declared options, with or without the report of options nothing read and the
// deprecation warnings of old spellings, which the reporting parse logs.
func parseOptions(log zerolog.Logger, optionsMap map[string][]string, report bool) (BacnetIpOptions, error) {
	if !report {
		log = zerolog.Nop()
	}
	// Every option this driver reads goes through the reader, so the ones nothing read can be
	// reported rather than silently discarded. Deferred, so no return path can skip it.
	reader := spiOptions.NewOptionReader(log, withLegacySpellings(log, optionsMap))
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
		LocalDeviceId:             parsed.LocalDeviceId,
		LocalNetworkNumber:        parsed.LocalNetworkNumber,
		MaxApduLengthAccepted:     parsed.MaxApduLengthAccepted,
		SegmentationSupported:     parsed.SegmentationSupported,
		MaxSegmentsAccepted:       parsed.MaxSegmentsAccepted,
		VendorId:                  parsed.VendorId,
		ForeignDeviceBBMD:         parsed.ForeignDeviceBbmd,
		ForeignDeviceTTL:          parsed.ForeignDeviceTtl,
		ApduTimeoutMs:             uint32(parsed.ApduTimeout / time.Millisecond),
		ApduRetries:               parsed.ApduRetries,
		CovLifetimeSeconds:        parsed.CovLifetimeSeconds,
		DiscoveryTimeoutSeconds:   parsed.DiscoveryTimeoutSeconds,
		StaticDevices:             parsed.StaticDevices,
		RemoteNetwork:             parsed.RemoteNetwork,
		RemoteAddress:             parsed.RemoteAddress,
		PeerMaxApduLengthAccepted: parsed.PeerMaxApduLengthAccepted,
		PeerSegmentationSupported: parsed.PeerSegmentationSupported,
	}
}

// withLegacySpellings is the options with the old spellings rewritten to the declared ones, each with a
// warning: an old name (LocalDeviceId, localdeviceid, ...) becomes the declared name, and a number written
// in another base than decimal (0x4D4D, 0o17, 0b101, or 017, which is octal), which strconv.ParseUint with
// base 0 took, becomes its decimal number. The caller's map is left as it is.
func withLegacySpellings(log zerolog.Logger, options map[string][]string) map[string][]string {
	result := make(map[string][]string, len(options))
	for key, value := range options {
		result[key] = value
	}
	declaredNames := make([]string, 0, len(legacyOptionNames))
	for declaredName := range legacyOptionNames {
		declaredNames = append(declaredNames, declaredName)
	}
	sort.Strings(declaredNames)
	for _, declaredName := range declaredNames {
		legacyName := legacyOptionNames[declaredName]
		var legacyKeys []string
		for key := range options {
			if strings.EqualFold(key, legacyName) {
				legacyKeys = append(legacyKeys, key)
			}
		}
		// The field's own spelling first, then the others in order, so the choice does not depend on the
		// order of a map.
		sort.Slice(legacyKeys, func(i, j int) bool {
			if (legacyKeys[i] == legacyName) != (legacyKeys[j] == legacyName) {
				return legacyKeys[i] == legacyName
			}
			return legacyKeys[i] < legacyKeys[j]
		})
		taken := false
		for _, key := range legacyKeys {
			values := options[key]
			delete(result, key)
			if len(values) == 0 || values[0] == "" {
				// An empty value never stood for anything: the default was used.
				continue
			}
			log.Warn().Str("option", key).Str("use", declaredName).
				Msg("This spelling of the option is deprecated and will be removed; plc4j does not read it")
			if !taken {
				result[declaredName], taken = values, true
			}
		}
		if values := result[declaredName]; len(values) > 0 && numericOption[declaredName] {
			if parsed, err := strconv.ParseUint(values[0], 0, 64); err == nil {
				if declared := strconv.FormatUint(parsed, 10); declared != values[0] {
					log.Warn().Str("option", declaredName).Str("value", values[0]).Str("use", declared).
						Msg("This spelling of the value is deprecated and will be removed; plc4j does not read it")
					result[declaredName] = append([]string{declared}, values[1:]...)
				}
			}
		}
	}
	return result
}

// numericOption are the options this driver parsed with strconv.ParseUint base 0.
var numericOption = map[string]bool{
	"local-device-id":               true,
	"local-network-number":          true,
	"max-apdu-length-accepted":      true,
	"max-segments-accepted":         true,
	"vendor-id":                     true,
	"foreign-device-ttl":            true,
	"apdu-timeout-ms":               true,
	"apdu-retries":                  true,
	"cov-lifetime-seconds":          true,
	"discovery-timeout-seconds":     true,
	"remote-network":                true,
	"peer-max-apdu-length-accepted": true,
}

// createDefaultConfiguration is the configuration of a connection string that sets no option.
func createDefaultConfiguration() Configuration {
	return configurationFrom(DefaultBacnetIpOptions())
}
