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

package cache

import (
	"fmt"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

// The cache keys its containers by the raw connection string. String() prints that map with %s: the keys come out
// unredacted (the containers redact themselves), and the map is read without cacheLock while GetConnection
// writes it, which -race reports and a concurrent map read and write can end the process.
func Test_plcConnectionCache_String_printsNoCredentialsAndTakesTheCacheLock(t *testing.T) {
	t.Skip("fails until the fix lands: plcConnectionCache.String prints the raw connection strings and reads the map without its lock")
	const connectionString = "s7://operator:hunter2@plc:102?password=hunter2"
	cache := NewPlcConnectionCache(nil).(*plcConnectionCache)
	cache.cacheLock.Lock()
	cache.connections[connectionString] = newConnectionContainer(zerolog.Nop(), nil, connectionString)
	cache.cacheLock.Unlock()

	assert.NotContains(t, cache.String(), "hunter2")

	// Run with -race: String reads the map GetConnection writes under cacheLock.
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			key := fmt.Sprintf("modbus-tcp://host-%d", i)
			cache.cacheLock.Lock()
			cache.connections[key] = newConnectionContainer(zerolog.Nop(), nil, key)
			cache.cacheLock.Unlock()
		}
	})
	for range 100 {
		_ = cache.String()
	}
	wg.Wait()
}
