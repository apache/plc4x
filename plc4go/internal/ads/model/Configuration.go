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

package model

import (
	"time"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
)

// Configuration is what an ADS connection works with. The ads package fills it from the connection
// options (ParseFromOptions), whose names, types, ranges and defaults are declared in ads.options.
type Configuration struct {
	SourceAmsNetId readWriteModel.AmsNetId
	SourceAmsPort  uint16
	TargetAmsNetId readWriteModel.AmsNetId
	TargetAmsPort  uint16
	// RequestTimeout is how long the driver waits for the device to answer a single request.
	// Zero, as in a configuration that was built rather than parsed, means the default.
	RequestTimeout time.Duration
	// SkipSymbolAndDataTypeTables is set by load-symbol-and-data-type-tables=false. The tables
	// are then not uploaded when connecting, and only direct addresses can be used.
	SkipSymbolAndDataTypeTables bool
	// MaxDataTypeTableDepth limits how deeply nested the entries of the uploaded data type
	// table may be (max-data-type-table-depth). Zero, as in a configuration that was built
	// rather than parsed, means the default.
	MaxDataTypeTableDepth uint16
}
