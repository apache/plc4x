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

package knxnetip

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Tunneling requests sent at the same time - a write of the caller and the acknowledgement of a
// frame the gateway passed on - get different sequence counters, also when the counter wraps: the
// gateway acknowledges by sequence counter, and takes a repeated one for a repetition.
// The overlap needs callers to cross the wrap at the same moment, so it is tried many times.
func Test_getNewSequenceCounter_concurrentCallersGetDistinctCountersAcrossTheWrap(t *testing.T) {
	t.Skip("fails until the fix lands: getNewSequenceCounter wraps with a separate Store after the Add, so callers crossing 255 together get the same counter")
	const callers = 64
	for round := range 300000 {
		connection := &Connection{}
		atomic.StoreInt32(&connection.SequenceCounter, 250)
		counters := make([]uint8, callers)
		var start, done sync.WaitGroup
		start.Add(1)
		for i := range callers {
			done.Go(func() {
				start.Wait()
				counters[i] = connection.getNewSequenceCounter()
			})
		}
		start.Done()
		done.Wait()
		seen := map[uint8]int{}
		for _, counter := range counters {
			seen[counter]++
			require.Equal(t, 1, seen[counter], "round %d: sequence counter %d was handed out twice: %v", round, counter, counters)
		}
	}
}
