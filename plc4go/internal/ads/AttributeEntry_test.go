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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// An attribute whose value is not followed by its terminator fails with a ParseAssertError, as
// ads.mspec asks (shouldFail=false): the optional attributes field of a symbol or data type table
// entry then counts as absent, as in plc4j, instead of failing the whole entry. A syntax error in
// that mspec line made the generator drop the flag and return a ParseValidationError.
func TestAttributeEntryWithoutTerminatorFailsAnAssertion(t *testing.T) {
	// nameLength 1, valueLength 1, "a", 0x00, "b", then 'X' where the 0x00 terminator belongs
	_, err := readWriteModel.AdsAttributeEntryParse(context.Background(), []byte{0x01, 0x01, 'a', 0x00, 'b', 'X'})

	require.Error(t, err)
	assert.True(t, errors.Is(err, utils.ParseAssertError{}), "want a ParseAssertError, got %v", err)
	assert.False(t, errors.Is(err, utils.ParseValidationError{}), "want no ParseValidationError, got %v", err)
	assert.Contains(t, err.Error(), "unexpected char instead of terminator")
}

func TestAttributeEntryWithTerminatorParses(t *testing.T) {
	entry, err := readWriteModel.AdsAttributeEntryParse(context.Background(), []byte{0x01, 0x01, 'a', 0x00, 'b', 0x00})

	require.NoError(t, err)
	assert.Equal(t, "a", entry.GetName())
	assert.Equal(t, "b", entry.GetValue())
}
