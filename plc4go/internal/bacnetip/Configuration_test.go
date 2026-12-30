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
	"bytes"
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/udp"
)

func TestParseFromOptions_Defaults(t *testing.T) {
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{})
	require.NoError(t, err)
	assert.Equal(t, createDefaultConfiguration(), got)
}

func TestParseFromOptions_InvalidNumber(t *testing.T) {
	// A non-numeric value on a numeric option is refused rather than silently zeroed.
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"max-apdu-length-accepted": {"not-a-number"},
	})
	assert.Error(t, err)
}

func TestParseFromOptions_InvalidUint(t *testing.T) {
	// Overflow uint8 apdu-retries.
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"apdu-retries": {"1000"},
	})
	assert.Error(t, err)
}

// apdu-timeout-ms 0 would fail every request before it is answered.
func TestParseFromOptions_refusesAnApduTimeoutOfZero(t *testing.T) {
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"apdu-timeout-ms": {"0"},
	})
	assert.Error(t, err)
}

// A value an option does not take used to be logged by the connection, which then ran with every option
// at its default. The driver refuses it before it opens anything.
func TestDriver_GetConnection_refusesABadOption(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"not a number":                   {"apdu-retries": {"many"}},
		"too large":                      {"apdu-retries": {"1000"}},
		"remote network without address": {"remote-network": {"3001"}},
		"remote address not an address":  {"remote-network": {"3001"}, "remote-address": {"router"}},
		"udp.local-port not a port":      {"udp.local-port": {"x"}},
		"udp.local-port too large":       {"udp.local-port": {"65536"}},
	} {
		t.Run(name, func(t *testing.T) {
			driver := NewDriver()
			t.Cleanup(func() { _ = driver.Close() })
			connection, err := driver.GetConnection(context.Background(),
				url.URL{Scheme: "udp", Host: "127.0.0.1:47808"},
				map[string]transports.Transport{"udp": udp.NewTransport()}, options)
			if connection != nil {
				_ = connection.Close()
			}
			require.Error(t, err)
		})
	}
}

// traceEnabled is read by the connection and udp.local-port by the transport: neither is an unknown option.
func TestParseFromOptions_doesNotReportTheOptionsReadElsewhere(t *testing.T) {
	var logged bytes.Buffer
	_, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"udp.local-port": {"0"},
		"traceEnabled":   {"true"},
	})
	require.NoError(t, err)
	assert.Empty(t, logged.String())
}

// A segmentation capability nobody knows used to stand for segmented-both (ours) or no-segmentation (the
// peer's); it is refused now. One written in another case means the capability.
func TestParseFromOptions_Segmentation(t *testing.T) {
	for _, option := range []string{"segmentation-supported", "peer-segmentation-supported"} {
		_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{option: {"segmented"}})
		assert.Error(t, err, option)
	}
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"segmentation-supported":      {"Segmented-Transmit"},
		"peer-segmentation-supported": {"SEGMENTED-RECEIVE"},
	})
	require.NoError(t, err)
	assert.Equal(t, "segmented-transmit", got.SegmentationSupported)
	assert.Equal(t, "segmented-receive", got.PeerSegmentationSupported)
}

// The declared names of bacnetip.options; reading them logs nothing.
func TestParseFromOptions_declaredNames(t *testing.T) {
	var logged bytes.Buffer
	got, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"max-apdu-length-accepted":      {"480"},
		"segmentation-supported":        {"no-segmentation"},
		"max-segments-accepted":         {"8"},
		"apdu-timeout-ms":               {"5000"},
		"apdu-retries":                  {"2"},
		"cov-lifetime-seconds":          {"120"},
		"discovery-timeout-seconds":     {"2"},
		"remote-network":                {"3001"},
		"remote-address":                {"192.168.102.2:47808"},
		"peer-max-apdu-length-accepted": {"206"},
		"peer-segmentation-supported":   {"segmented-receive"},
	})
	require.NoError(t, err)
	assert.Equal(t, Configuration{
		MaxApduLengthAccepted:     480,
		SegmentationSupported:     "no-segmentation",
		MaxSegmentsAccepted:       8,
		ApduTimeout:               5 * time.Second,
		ApduRetries:               2,
		CovLifetimeSeconds:        120,
		DiscoveryTimeoutSeconds:   2,
		RemoteNetwork:             3001,
		RemoteAddress:             "192.168.102.2:47808",
		PeerMaxApduLengthAccepted: 206,
		PeerSegmentationSupported: "segmented-receive",
	}, got)
	assert.Empty(t, logged.String())
}

// Only the names bacnetip.options declares are read, as written: the field names the driver read before
// (in any case), the options that had no effect and the driver's old local-port are not known, are
// reported as such and change nothing.
func TestParseFromOptions_otherNamesAreNotKnown(t *testing.T) {
	for _, name := range []string{
		"CovLifetimeSeconds", "remotenetwork", "ApduRetries", "Apdu-Retries", "ApduTimeoutMs",
		"local-port", "local-device-id", "local-network-number", "vendor-id",
		"foreign-device-bbmd", "foreign-device-ttl", "static-devices",
		"LocalDeviceId", "ForeignDeviceBBMD", "StaticDevices",
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			got, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{name: {"7"}})
			require.NoError(t, err)
			assert.Equal(t, createDefaultConfiguration(), got)
			assert.Contains(t, logged.String(), name)
			assert.Contains(t, logged.String(), "not known")
		})
	}
}

// A number is written in decimal: the other bases strconv.ParseUint took are refused. A leading zero is
// still decimal.
func TestParseFromOptions_numbersAreDecimal(t *testing.T) {
	for _, value := range []string{"0x10", "0o7", "0b101"} {
		_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{"apdu-retries": {value}})
		assert.Error(t, err, value)
	}
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{"apdu-retries": {"07"}})
	require.NoError(t, err)
	assert.Equal(t, uint8(7), got.ApduRetries)
}

func TestCreateDefaultConfiguration(t *testing.T) {
	cfg := createDefaultConfiguration()
	assert.Equal(t, uint16(1476), cfg.MaxApduLengthAccepted)
	assert.Equal(t, "segmented-both", cfg.SegmentationSupported)
	assert.Equal(t, uint8(16), cfg.MaxSegmentsAccepted)
	assert.Equal(t, 3*time.Second, cfg.ApduTimeout)
	assert.Equal(t, uint8(3), cfg.ApduRetries)
	assert.Equal(t, uint32(600), cfg.CovLifetimeSeconds)
	assert.Equal(t, uint32(5), cfg.DiscoveryTimeoutSeconds)
}

// The per-driver getFromOptions this used to cover is gone: every driver now reads options
// through spi/options.OptionReader, so the same behaviour - an absent option is empty, a repeated
// one yields the first value and warns - is covered once, in OptionReader_test.go.
