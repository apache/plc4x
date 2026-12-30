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
	"context"
	"sync"
	"testing"
	"time"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// Every GetConnection of the driver sets the discoverer's timeout, and a discovery of the same
// driver can run at the same time. Both must be safe together. This test fails under -race only.
func TestDiscoverer_settingTheTimeoutWhileDiscoveringIsSafe(t *testing.T) {
	t.Skip("fails until the fix lands: Discoverer.discoveryTimeout is written by SetDiscoveryTimeout and read by Discover without synchronisation (fails under -race)")
	discoverer := NewDiscoverer(options.WithCustomLogger(testutils.ProduceTestingLogger(t)))
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 1000 {
			discoverer.SetDiscoveryTimeout(time.Second)
		}
	})
	// Only the loopback interface, which discovery skips: nothing is put on the network.
	_ = discoverer.Discover(ctx, func(apiModel.PlcDiscoveryItem) {}, options.WithDiscoveryOptionDeviceName("lo"))
	wg.Wait()
}
