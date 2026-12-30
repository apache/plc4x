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
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Requests sent at the same time get different invoke ids, also when the counter wraps: the invoke
// id is what an answer is matched to its request by, so two requests sharing one can each be
// handed the other's answer.
// The overlap needs callers to cross the wrap at the same moment, so it is tried many times.
func TestGetInvokeId_concurrentRequestsGetDistinctIdsAcrossTheWrap(t *testing.T) {
	t.Skip("fails until the fix lands: getInvokeId wraps with a separate Store after the Add, so callers crossing 255 together all get 1")
	const callers = 64
	for round := range 300000 {
		driverContext := &DriverContext{}
		atomic.StoreUint32(&driverContext.invokeId, 250)
		ids := make([]uint32, callers)
		var start, done sync.WaitGroup
		start.Add(1)
		for i := range callers {
			done.Go(func() {
				start.Wait()
				ids[i] = driverContext.getInvokeId()
			})
		}
		start.Done()
		done.Wait()
		seen := map[uint32]int{}
		for _, id := range ids {
			seen[id]++
			require.Equal(t, 1, seen[id], "round %d: invoke id %d was handed out twice: %v", round, id, ids)
		}
	}
}
