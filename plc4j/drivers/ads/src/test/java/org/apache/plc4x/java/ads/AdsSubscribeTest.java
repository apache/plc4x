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
package org.apache.plc4x.java.ads;

import org.apache.plc4x.java.ads.model.AdsSubscriptionHandle;
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.messages.PlcSubscriptionResponse;
import org.apache.plc4x.java.api.types.PlcResponseCode;
import org.apache.plc4x.java.transport.test.TestTransportInstance;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;

/**
 * Each tag of a subscription request is answered with its own notification handle: a tag that
 * cannot be subscribed to fails on its own and does not shift the tags after it.
 */
class AdsSubscribeTest {

    @Test
    void aTagThatCannotBeResolvedFailsOnlyItself() throws Exception {
        try (PlcConnection connection = new AdsPlcDriver().getConnection(AdsTableReloadTest.URL
                 + "&load-symbol-and-data-type-tables=false");
             FakeAdsDevice device = new FakeAdsDevice(
                 (TestTransportInstance) ((AdsTcpConnection) connection).getTransportInstance())) {
            connection.connect();

            PlcSubscriptionResponse response = connection.subscriptionRequestBuilder()
                .addChangeOfStateTagAddress("first", "0x4040/0:INT")
                .addChangeOfStateTagAddress("missing", "MAIN.missing")
                .addChangeOfStateTagAddress("last", "0x4040/8:DINT")
                .build().execute().get(5, TimeUnit.SECONDS);

            assertEquals(List.of("first", "missing", "last"), List.copyOf(response.getTagNames()));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("first"));
            assertEquals(PlcResponseCode.INVALID_ADDRESS, response.getResponseCode("missing"));
            assertEquals(PlcResponseCode.OK, response.getResponseCode("last"));
            AdsSubscriptionHandle first = (AdsSubscriptionHandle) response.getSubscriptionHandle("first");
            AdsSubscriptionHandle last = (AdsSubscriptionHandle) response.getSubscriptionHandle("last");
            assertEquals("first", first.getTagName());
            assertEquals("last", last.getTagName());
            assertEquals("DINT", last.getAdsDataType().getMainName());
            assertEquals(2, device.notificationsAdded.get());
        }
    }
}
