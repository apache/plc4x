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
package org.apache.plc4x.java.opcua.protocol;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.timeout;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import org.apache.plc4x.java.api.messages.PlcSubscriptionEvent;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.api.types.PlcSubscriptionType;
import org.apache.plc4x.java.opcua.OpcuaConnection;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.*;
import org.apache.plc4x.java.opcua.tag.OpcuaTag;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcSubscriptionTag;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

/**
 * The server answers a publish request with the notifications of whichever subscription of the
 * session has some, and says which one in the response's subscriptionId.
 */
class OpcuaPublishDispatchTest {

    private Conversation conversation;
    private OpcuaPublishPool pool;
    private final Map<Long, OpcuaSubscriptionHandle> subscriptions = new ConcurrentHashMap<>();
    private OpcuaSubscriptionHandle first;
    private OpcuaSubscriptionHandle second;
    private final List<PlcSubscriptionEvent> firstEvents = new CopyOnWriteArrayList<>();
    private final List<PlcSubscriptionEvent> secondEvents = new CopyOnWriteArrayList<>();
    private final List<CompletableFuture<PublishResponse>> answers = new CopyOnWriteArrayList<>();

    @BeforeEach
    void setUp() {
        conversation = mock(Conversation.class);
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong())).thenAnswer(invocation -> {
            CompletableFuture<PublishResponse> answer = new CompletableFuture<>();
            answers.add(answer);
            return answer;
        });
        OpcuaConnection connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        pool = new OpcuaPublishPool(conversation, subscriptions::get);
        first = new OpcuaSubscriptionHandle(connection, conversation, pool, request("first-tag", "ns=2;s=first"), 1L, 1000L);
        second = new OpcuaSubscriptionHandle(connection, conversation, pool, request("second-tag", "ns=2;s=second"), 2L, 1000L);
        subscriptions.put(1L, first);
        subscriptions.put(2L, second);
        first.register(firstEvents::add);
        second.register(secondEvents::add);
    }

    /**
     * The values of the second subscription used to reach the consumers of whichever subscription
     * had sent the request, under that subscription's tag of the same client handle.
     */
    @Test
    void aResponseForTheOtherSubscriptionReachesThatSubscriptionsConsumers() {
        pool.startPublishing(first);

        answers.getFirst().complete(dataChange(2L, 5L, 42));

        assertEquals(List.of(), firstEvents, "subscription 1 received the values of subscription 2");
        assertEquals(1, secondEvents.size());
        assertEquals(42, secondEvents.getFirst().getPlcValue("second-tag").getInt());
    }

    /** The sequence number used to be acknowledged under the id of the subscription that asked. */
    @Test
    void theNextRequestAcknowledgesTheNotificationForTheSubscriptionItCameFrom() {
        pool.startPublishing(first);
        answers.getFirst().complete(keepAlive(2L, 5L));
        pool.fill();

        List<SubscriptionAcknowledgement> acknowledgements = sentAcknowledgements(2);
        assertEquals(1, acknowledgements.size());
        assertEquals(2L, acknowledgements.getFirst().getSubscriptionId());
        assertEquals(5L, acknowledgements.getFirst().getSequenceNumber());
    }

    @Test
    void aResponseForAnUnknownSubscriptionIsDroppedAndNotAcknowledged() {
        pool.startPublishing(first);
        answers.getFirst().complete(dataChange(3L, 5L, 42));
        // An answer with data is followed by the next request at once.
        List<SubscriptionAcknowledgement> acknowledgements = sentAcknowledgements(2);

        assertEquals(List.of(), firstEvents);
        assertEquals(List.of(), secondEvents);
        assertEquals(List.of(), acknowledgements);
    }

    @Test
    void aStoppedSubscriptionsSequenceNumbersAreNotAcknowledged() {
        pool.startPublishing(first);
        pool.startPublishing(second);
        answers.getFirst().complete(keepAlive(2L, 5L));
        answers.get(1).complete(keepAlive(1L, 6L));

        second.onConnectionLost();
        pool.fill();

        List<SubscriptionAcknowledgement> acknowledgements = sentAcknowledgements(3);
        assertEquals(1, acknowledgements.size());
        assertEquals(1L, acknowledgements.getFirst().getSubscriptionId());
        assertEquals(6L, acknowledgements.getFirst().getSequenceNumber());
    }

    /**
     * Between unsubscribe and the server's answer to the deletion, the subscription is still known;
     * what the server sends for it then reaches no consumer and is not acknowledged.
     */
    @Test
    void anUnsubscribedSubscriptionsAnswerIsNotDeliveredOrAcknowledged() {
        when(conversation.submit(any(DeleteSubscriptionsRequest.class), eq(DeleteSubscriptionsResponse.class)))
            .thenReturn(new CompletableFuture<>());
        pool.startPublishing(first);
        pool.startPublishing(second);

        second.stopSubscriber();
        answers.getFirst().complete(dataChange(2L, 5L, 42));
        answers.get(1).completeExceptionally(new IllegalStateException("BadTimeout"));
        pool.fill();
        List<SubscriptionAcknowledgement> acknowledgements = sentAcknowledgements(3);

        assertEquals(List.of(), secondEvents);
        assertEquals(List.of(), acknowledgements);
    }

    /** The acknowledgements of all requests, once the given number of them is sent. */
    private List<SubscriptionAcknowledgement> sentAcknowledgements(int requests) {
        List<SubscriptionAcknowledgement> acknowledgements = new ArrayList<>();
        ArgumentCaptor<PublishRequest> captor = ArgumentCaptor.forClass(PublishRequest.class);
        verify(conversation, timeout(5000).times(requests)).submit(captor.capture(), eq(PublishResponse.class), anyLong());
        captor.getAllValues().forEach(request -> acknowledgements.addAll(request.getSubscriptionAcknowledgements()));
        return acknowledgements;
    }

    private static PlcSubscriptionRequest request(String tagName, String address) {
        PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of(tagName)));
        when(request.getTag(tagName)).thenReturn(
            new DefaultPlcSubscriptionTag(PlcSubscriptionType.CHANGE_OF_STATE, OpcuaTag.of(address), null));
        return request;
    }

    /** A keep-alive of the given subscription, listing a sequence number still held for it. */
    private static PublishResponse keepAlive(long subscriptionId, long availableSequenceNumber) {
        return new PublishResponse(null, subscriptionId, List.of(availableSequenceNumber), false,
            new NotificationMessage(availableSequenceNumber + 1, 0L, null), List.of(), List.of());
    }

    /** A data change for client handle 1 of the given subscription, sequence number and value. */
    private static PublishResponse dataChange(long subscriptionId, long sequenceNumber, int value) {
        DataValue dataValue = new DataValue(false, false, false, false, false, true,
            new VariantInt32(false, false, null, null, null, List.of(value)), null, null, null, null, null);
        DataChangeNotification notification = new DataChangeNotification(
            List.of(new MonitoredItemNotification(1L, dataValue)), List.of());
        ExtensionObject data = new BinaryExtensionObjectWithMask(
            new ExpandedNodeId(false, false, new NodeIdFourByte((short) 0, notification.getExtensionId()), null, null),
            new ExtensionObjectEncodingMask(false, false, true), notification);
        return new PublishResponse(null, subscriptionId, List.of(sequenceNumber), false,
            new NotificationMessage(sequenceNumber, 0L, List.of(data)), List.of(), List.of());
    }
}
