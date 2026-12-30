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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/apache/plc4x/plc4go/spi/utils"
)

// ReadEnumGeneric parses these enums from the wire, WriteEnumGeneric has no case for them and panics in its
// default branch. String() of every message carrying one (rendered in the driver's debug and trace logs, and by
// the value decoder) and serializing it panic.
func TestWriteEnumGeneric_writesEveryEnumReadEnumGenericReads(t *testing.T) {
	t.Skip("fails until the fix lands: WriteEnumGeneric lacks seven enums ReadEnumGeneric parses and panics on them")
	for _, value := range []any{
		BACnetAccessRuleLocationSpecifier(0),
		BACnetAccessRuleTimeRangeSpecifier(0),
		BACnetConfirmedServiceRequestConfirmedTextMessageMessagePriority(0),
		BACnetConfirmedServiceRequestGetEnrollmentSummaryAcknowledgementFilter(0),
		BACnetConfirmedServiceRequestGetEnrollmentSummaryEventStateFilter(0),
		BACnetRouterEntryStatus(0),
		SecurityResponseCode(0),
	} {
		assert.NotPanics(t, func() {
			assert.NoError(t, WriteEnumGeneric(context.Background(), utils.NewWriteBufferByteBased(), value))
		}, "%T", value)
	}
}
