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

package opcua

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
)

// A ReadResponse whose ResponseHeader.ServiceResult is Bad must not report OK, even when the results
// list still carries a DataValue without an item-level Bad status.
func TestRead_nonGoodReadResponseServiceResultIsNotOk(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	peer := newOpcuaPeer(t)
	peer.values["Int32"] = readWriteModel.NewVariantInt32(false, false, nil, nil, nil, []int32{42})
	peer.readServiceResult = readWriteModel.OpcuaStatusCode_BadUserAccessDenied
	connection, _, _ := newPeerConnection(t, peer)
	require.NoError(t, connection.Connect(ctx))
	t.Cleanup(func() { _ = connection.Close() })

	readRequest, err := connection.ReadRequestBuilder().AddTagAddress("int32", peerTags["int32"]).Build()
	require.NoError(t, err)
	select {
	case result := <-readRequest.Execute(ctx):
		require.NoError(t, result.GetErr())
		require.NotNil(t, result.GetResponse())
		assert.Equal(t, apiModel.PlcResponseCode_ACCESS_DENIED, result.GetResponse().GetResponseCode("int32"))
		assert.Nil(t, result.GetResponse().GetValue("int32"))
	case <-ctx.Done():
		t.Fatal("read timed out")
	}
}

// When the server answers CreateSubscriptionRequest with a ServiceFault, Subscribe must return an
// error promptly instead of panicking on an unchecked type assertion in the response consumer.
func TestSubscribe_serviceFaultOnCreateSubscriptionReturnsErrorWithoutPanic(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	peer := newOpcuaPeer(t)
	peer.faultOn = "CreateSubscription"
	connection, _, _ := newPeerConnection(t, peer)
	require.NoError(t, connection.Connect(ctx))
	t.Cleanup(func() { _ = connection.Close() })

	parsedTag, err := connection.GetPlcTagHandler().ParseTag(peerTags["int32"])
	require.NoError(t, err)
	subTag := spiModel.NewDefaultPlcSubscriptionTag(apiModel.SubscriptionCyclic, parsedTag, time.Second)
	subRequest, err := connection.SubscriptionRequestBuilder().
		AddCyclicTag("int32", subTag, time.Second).
		Build()
	require.NoError(t, err)

	select {
	case result := <-subRequest.Execute(ctx):
		require.NoError(t, ctx.Err(), "ServiceFault should fail immediately rather than panicking and waiting for the context deadline")
		require.Error(t, result.GetErr())
		assert.Contains(t, result.GetErr().Error(), "ServiceFault")
	case <-ctx.Done():
		t.Fatal("subscribe timed out instead of returning an error for ServiceFault")
	}
}
