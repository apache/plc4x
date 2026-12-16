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

package ads

import (
	"context"
	"encoding/hex"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// A discovered device offers its connection options under the documented kebab-case names,
// and they are what the driver itself parses.
func TestDiscoverer_offersTheDocumentedOptionNames(t *testing.T) {
	// The "ADS Discovery Response from 192.168.23.20.1.1" of AdsDiscoverySerializerTest.xml.
	response, err := hex.DecodeString("036614710000000001000080c0a81714010110270400000005000700424b5f4950430004001401140100000600000001000000b11d000002000000530065007200760069006300650020005000610063006b0020003100000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000030004000301b80f120041003365383565393165353864346663613166643663636133323332336338613561326665306334323132343532343833303662373638353034323665353532623100")
	require.NoError(t, err)

	logger := testutils.ProduceTestingLogger(t)
	discoverer := NewDiscoverer(options.WithCustomLogger(logger))
	var items []apiModel.PlcDiscoveryItem
	discoverer.handleDiscoveryResponse(
		context.Background(),
		&discovery{localAddress: net.ParseIP("192.168.23.209")},
		&net.UDPAddr{IP: net.ParseIP("192.168.23.20"), Port: 48899},
		response,
		func(item apiModel.PlcDiscoveryItem) { items = append(items, item) },
	)
	require.Len(t, items, 1)

	discovered := items[0].GetOptions()
	assert.Equal(t, map[string][]string{
		"source-ams-net-id": {"192.168.23.209.1.1"},
		"source-ams-port":   {"65534"},
		"target-ams-net-id": {"192.168.23.20.1.1"},
		"target-ams-port":   {"851"},
	}, discovered)

	_, err = model.ParseFromOptions(logger, discovered)
	assert.NoError(t, err)
}
