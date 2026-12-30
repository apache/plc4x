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

func TestParseFromOptions_AllSet(t *testing.T) {
	opts := map[string][]string{
		"LocalDeviceId":           {"1234"},
		"LocalNetworkNumber":      {"5"},
		"MaxApduLengthAccepted":   {"480"},
		"SegmentationSupported":   {"no-segmentation"},
		"MaxSegmentsAccepted":     {"8"},
		"VendorId":                {"0xCAFE"},
		"ForeignDeviceBBMD":       {"10.0.0.5:47808"},
		"ForeignDeviceTTL":        {"30"},
		"ApduTimeoutMs":           {"5000"},
		"ApduRetries":             {"2"},
		"CovLifetimeSeconds":      {"120"},
		"DiscoveryTimeoutSeconds": {"2"},
		"StaticDevices":           {"42@1:10.0.0.7:47808"},
	}
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), opts)
	require.NoError(t, err)

	want := createDefaultConfiguration()
	want.LocalDeviceId = 1234
	want.LocalNetworkNumber = 5
	want.MaxApduLengthAccepted = 480
	want.SegmentationSupported = "no-segmentation"
	want.MaxSegmentsAccepted = 8
	want.VendorId = 0xCAFE
	want.ForeignDeviceBBMD = "10.0.0.5:47808"
	want.ForeignDeviceTTL = 30
	want.ApduTimeoutMs = 5000
	want.ApduRetries = 2
	want.CovLifetimeSeconds = 120
	want.DiscoveryTimeoutSeconds = 2
	want.StaticDevices = "42@1:10.0.0.7:47808"
	assert.Equal(t, want, got)
}

func TestParseFromOptions_CaseInsensitive(t *testing.T) {
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"localdeviceid": {"42"},
	})
	require.NoError(t, err)
	assert.Equal(t, uint32(42), got.LocalDeviceId)
}

func TestParseFromOptions_InvalidBool(t *testing.T) {
	// No bool fields today, but the dispatch path matters: a non-numeric value on a
	// numeric field should error rather than silently zeroing.
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"LocalDeviceId": {"not-a-number"},
	})
	assert.Error(t, err)
}

func TestParseFromOptions_InvalidUint(t *testing.T) {
	// Overflow uint8 ApduRetries.
	_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"ApduRetries": {"1000"},
	})
	assert.Error(t, err)
}

// A value an option does not take used to be logged by the connection, which then ran with every option
// at its default. The driver refuses it before it opens anything.
func TestDriver_GetConnection_refusesABadOption(t *testing.T) {
	for name, options := range map[string]map[string][]string{
		"not a number":                   {"ApduRetries": {"many"}},
		"too large":                      {"ApduRetries": {"1000"}},
		"remote network without address": {"RemoteNetwork": {"3001"}},
		"remote address not an address":  {"RemoteNetwork": {"3001"}, "RemoteAddress": {"router"}},
		"local-port not a port":          {"local-port": {"x"}},
		"local-port too large":           {"local-port": {"65536"}},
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
			assert.Contains(t, err.Error(), "invalid connection options")
		})
	}
}

// local-port is read by the driver and traceEnabled by the connection: neither is an unknown option.
func TestParseFromOptions_doesNotReportTheOptionsReadElsewhere(t *testing.T) {
	var logged bytes.Buffer
	_, err := ParseFromOptions(zerolog.New(&logged), map[string][]string{
		"local-port":   {"0"},
		"traceEnabled": {"true"},
	})
	require.NoError(t, err)
	assert.Empty(t, logged.String())
}

// A segmentation capability nobody knows used to stand for segmented-both (ours) or no-segmentation (the
// peer's); it is refused now. One written in another case means the capability.
func TestParseFromOptions_Segmentation(t *testing.T) {
	for _, option := range []string{"SegmentationSupported", "PeerSegmentationSupported"} {
		_, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{option: {"segmented"}})
		assert.Error(t, err, option)
	}
	got, err := ParseFromOptions(testutils.ProduceTestingLogger(t), map[string][]string{
		"SegmentationSupported":     {"Segmented-Transmit"},
		"PeerSegmentationSupported": {"SEGMENTED-RECEIVE"},
	})
	require.NoError(t, err)
	assert.Equal(t, "segmented-transmit", got.SegmentationSupported)
	assert.Equal(t, "segmented-receive", got.PeerSegmentationSupported)
}

func TestCreateDefaultConfiguration(t *testing.T) {
	cfg := createDefaultConfiguration()
	assert.Equal(t, uint32(260001), cfg.LocalDeviceId)
	assert.Equal(t, uint16(1476), cfg.MaxApduLengthAccepted)
	assert.Equal(t, "segmented-both", cfg.SegmentationSupported)
	assert.Equal(t, uint8(16), cfg.MaxSegmentsAccepted)
	assert.Equal(t, uint16(0x4D4D), cfg.VendorId)
	assert.Equal(t, uint32(3000), cfg.ApduTimeoutMs)
	assert.Equal(t, uint8(3), cfg.ApduRetries)
	assert.Equal(t, uint32(600), cfg.CovLifetimeSeconds)
	assert.Equal(t, uint32(5), cfg.DiscoveryTimeoutSeconds)
}

// The per-driver getFromOptions this used to cover is gone: every driver now reads options
// through spi/options.OptionReader, so the same behaviour - an absent option is empty, a repeated
// one yields the first value and warns - is covered once, in OptionReader_test.go.
