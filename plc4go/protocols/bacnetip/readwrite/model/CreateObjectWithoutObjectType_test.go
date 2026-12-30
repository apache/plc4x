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

	"github.com/stretchr/testify/require"
)

// The object specifier of a CreateObject request names the new object either by its type (context tag 0) or by
// its identifier (context tag 1). Given the identifier only, rawObjectType is nil and the virtual field objectType
// calls MapBACnetObjectType (StaticHelper.go) with it, which calls GetActualValue on the nil interface.
func TestBACnetConfirmedServiceRequestCreateObjectObjectSpecifier_anIdentifierWithoutTypeDoesNotPanic(t *testing.T) {
	t.Skip("fails until the fix lands: MapBACnetObjectType dereferences the absent object type")
	// opening tag 0, context tag 1 (object identifier, 4 bytes: analog-value 1), closing tag 0
	frame := []byte{0x0E, 0x1C, 0x00, 0x80, 0x00, 0x01, 0x0F}
	require.NotPanics(t, func() {
		specifier, err := BACnetConfirmedServiceRequestCreateObjectObjectSpecifierParse(context.Background(), frame, 0)
		require.NoError(t, err)
		require.NotNil(t, specifier.GetObjectIdentifier())
	})
}
