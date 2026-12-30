/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.java.opcua.protocol;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.stream.LongStream;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.opcua.OpcuaConnection;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.NotificationMessage;
import org.apache.plc4x.java.opcua.readwrite.PublishRequest;
import org.apache.plc4x.java.opcua.readwrite.PublishResponse;
import org.apache.plc4x.java.opcua.readwrite.SubscriptionAcknowledgement;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

/**
 * Every PublishResponse lists the sequence numbers the server still holds for the subscription,
 * and the next PublishRequest acknowledges them. The list is as long as the server makes it.
 */
class OpcuaPublishAcknowledgementTest {

    private static final long SUBSCRIPTION_ID = 7L;

    private Conversation conversation;
    private OpcuaSubscriptionHandle handle;
    private OpcuaPublishPool pool;
    private final List<PublishResponse> responses = new ArrayList<>();

    @BeforeEach
    void setUp() {
        conversation = mock(Conversation.class);
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong())).thenAnswer(invocation ->
            CompletableFuture.completedFuture(responses.isEmpty() ? response(List.of()) : responses.removeFirst()));
        PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of("value-1")));
        OpcuaConnection connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        pool = new OpcuaPublishPool(conversation, id -> id == SUBSCRIPTION_ID ? handle : null);
        handle = new OpcuaSubscriptionHandle(connection, conversation, pool, request, SUBSCRIPTION_ID, 1000L);
    }

    /**
     * Each number used to be appended to a copy-on-write list one at a time, which copied the
     * whole list per number, and all of them went into the next request.
     */
    @Test
    void aLongListOfSequenceNumbersIsTakenInLinearTimeAndAcknowledgedInBoundedBatches() {
        responses.add(response(LongStream.rangeClosed(1, 50_000).boxed().toList()));

        List<SubscriptionAcknowledgement> acknowledged = assertTimeoutPreemptively(Duration.ofSeconds(20), () -> {
            pool.startPublishing(handle);
            pool.fill();
            return sentAcknowledgements(2).get(1);
        });

        assertEquals(OpcuaPublishPool.MAX_ACKNOWLEDGEMENTS_PER_PUBLISH, acknowledged.size());
        assertEquals(1L, acknowledged.getFirst().getSequenceNumber());
        assertTrue(acknowledged.stream().allMatch(ack -> ack.getSubscriptionId() == SUBSCRIPTION_ID));
    }

    /**
     * A number the server lists again (it does until the acknowledgement arrives) is acknowledged
     * once, and an acknowledgement is sent only once.
     */
    @Test
    void aSequenceNumberListedTwiceIsAcknowledgedOnce() {
        responses.add(response(List.of(1L, 2L)));
        responses.add(response(List.of(2L, 3L)));

        pool.startPublishing(handle);
        pool.fill();
        pool.fill();
        pool.fill();

        List<List<SubscriptionAcknowledgement>> sent = sentAcknowledgements(4);
        assertEquals(List.of(), numbers(sent.get(0)));
        assertEquals(List.of(1L, 2L), numbers(sent.get(1)));
        assertEquals(List.of(2L, 3L), numbers(sent.get(2)));
        assertEquals(List.of(), numbers(sent.get(3)));
    }

    @Test
    void aResponseWithoutSequenceNumbersLeavesNothingToAcknowledge() {
        responses.add(response(null));

        pool.startPublishing(handle);
        pool.fill();

        assertEquals(List.of(), numbers(sentAcknowledgements(2).get(1)));
    }

    private List<List<SubscriptionAcknowledgement>> sentAcknowledgements(int requests) {
        ArgumentCaptor<PublishRequest> captor = ArgumentCaptor.forClass(PublishRequest.class);
        verify(conversation, times(requests)).submit(captor.capture(), eq(PublishResponse.class), anyLong());
        return captor.getAllValues().stream().map(PublishRequest::getSubscriptionAcknowledgements).toList();
    }

    private static List<Long> numbers(List<SubscriptionAcknowledgement> acknowledgements) {
        return acknowledgements.stream().map(SubscriptionAcknowledgement::getSequenceNumber).toList();
    }

    private static PublishResponse response(List<Long> availableSequenceNumbers) {
        return new PublishResponse(null, SUBSCRIPTION_ID, availableSequenceNumbers, false,
            new NotificationMessage(1L, 0L, null), List.of(), List.of());
    }
}
