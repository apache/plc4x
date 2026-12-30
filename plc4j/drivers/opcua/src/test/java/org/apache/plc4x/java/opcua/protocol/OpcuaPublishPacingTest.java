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

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.after;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.timeout;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import org.apache.plc4x.java.api.exceptions.PlcProtocolException;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.api.types.PlcSubscriptionType;
import org.apache.plc4x.java.opcua.OpcuaConnection;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.CreateMonitoredItemsRequest;
import org.apache.plc4x.java.opcua.readwrite.CreateMonitoredItemsResponse;
import org.apache.plc4x.java.opcua.readwrite.DeleteSubscriptionsRequest;
import org.apache.plc4x.java.opcua.readwrite.DeleteSubscriptionsResponse;
import org.apache.plc4x.java.opcua.readwrite.MonitoredItemCreateResult;
import org.apache.plc4x.java.opcua.readwrite.NotificationMessage;
import org.apache.plc4x.java.opcua.readwrite.PublishRequest;
import org.apache.plc4x.java.opcua.readwrite.PublishResponse;
import org.apache.plc4x.java.opcua.readwrite.StatusCode;
import org.apache.plc4x.java.opcua.tag.OpcuaTag;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcSubscriptionTag;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * GH-2753: the server holds a publish request until it has notifications or the keep-alive
 * interval is up, and answers one that waited past its timeout hint with BadTimeout. One request
 * per publishing interval, answered by an idle subscription only once per keep-alive interval,
 * piled up on the server and timed out in bursts. The session's publish requests are bounded: one
 * per publishing subscription, at most {@link OpcuaPublishPool#MAX_OUTSTANDING_PUBLISH_REQUESTS}.
 */
class OpcuaPublishPacingTest {

    private static final long SUBSCRIPTION_ID = 7L;

    private Conversation conversation;
    private OpcuaConnection connection;
    private final Map<Long, OpcuaSubscriptionHandle> subscriptions = new ConcurrentHashMap<>();
    private OpcuaPublishPool pool;
    private OpcuaSubscriptionHandle handle;
    /** The answers of the requests sent, in the order sent; each completed by the test. */
    private final List<CompletableFuture<PublishResponse>> answers = new CopyOnWriteArrayList<>();

    @BeforeEach
    void setUp() {
        conversation = mock(Conversation.class);
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong())).thenAnswer(invocation -> {
            CompletableFuture<PublishResponse> answer = new CompletableFuture<>();
            answers.add(answer);
            return answer;
        });
        connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        pool = new OpcuaPublishPool(conversation, subscriptions::get);
        handle = subscription(SUBSCRIPTION_ID, 1000L);
    }

    @Test
    void noPublishRequestIsSentWhileTheLastOneIsUnanswered() {
        pool.startPublishing(handle);
        pool.fill();
        pool.fill();
        verify(conversation, times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());

        answers.getFirst().completeExceptionally(new PlcProtocolException("Server returned error BadTimeout"));
        pool.fill();
        verify(conversation, times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());

        answers.get(1).complete(response(false));
        pool.fill();
        verify(conversation, times(3)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
    }

    @Test
    void anAnswerWithNotificationsIsFollowedByTheNextRequestAtOnce() {
        pool.startPublishing(handle);

        answers.getFirst().complete(response(true));

        verify(conversation, timeout(5000).times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
    }

    @Test
    void aKeepAliveIsFollowedByTheNextRequestOnlyOnTheNextInterval() {
        pool.startPublishing(handle);

        answers.getFirst().complete(response(false));

        verify(conversation, after(300).times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
    }

    /**
     * A request that cannot be sent does not escape the scheduled task, which would end the publish
     * loop for good, and does not block the next one.
     */
    @Test
    void aRequestThatCannotBeSentLeavesTheLoopRunning() {
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong()))
            .thenThrow(new IllegalStateException("message too large"))
            .thenAnswer(invocation -> {
                CompletableFuture<PublishResponse> answer = new CompletableFuture<>();
                answers.add(answer);
                return answer;
            });

        assertDoesNotThrow(() -> pool.startPublishing(handle));
        pool.fill();

        verify(conversation, times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        assertEquals(1, answers.size());
    }

    /** A request refused before it is sent frees its slot at once; filling it again must not spin. */
    @Test
    void aRequestRefusedAtOnceIsNotRetriedInTheSameFill() {
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong()))
            .thenReturn(CompletableFuture.failedFuture(new IllegalStateException("message too large")));

        pool.startPublishing(handle);

        verify(conversation, times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        assertEquals(0, pool.outstanding());
    }

    /** GH-1031: a subscription whose connection is lost sends nothing more. */
    @Test
    void aSubscriptionWhoseConnectionIsLostSendsNoFurtherRequest() {
        pool.startPublishing(handle);

        handle.onConnectionLost();
        answers.getFirst().complete(response(true));

        verify(conversation, after(300).times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        assertEquals(0, pool.bound());
    }

    @Test
    void eachPublishingSubscriptionKeepsOneRequestOut() {
        OpcuaSubscriptionHandle other = subscription(8L, 1000L);
        pool.startPublishing(handle);
        pool.startPublishing(other);
        pool.fill();

        verify(conversation, times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        assertEquals(2, pool.outstanding());
    }

    /**
     * Each subscription's timer calls fill; one call sending up to the bound would multiply the
     * requests a server answering at once with an error gets by the number of subscriptions.
     */
    @Test
    void oneFillSendsAtMostOneRequest() {
        pool.startPublishing(handle);
        pool.startPublishing(subscription(8L, 1000L));
        pool.startPublishing(subscription(9L, 1000L));
        answers.forEach(answer -> answer.completeExceptionally(new PlcProtocolException("BadTooManyPublishRequests")));

        pool.fill();

        verify(conversation, times(4)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        assertEquals(1, pool.outstanding());
    }

    @Test
    void theRequestsOutAreCappedWhateverTheNumberOfSubscriptions() {
        for (long id = 1; id <= OpcuaPublishPool.MAX_OUTSTANDING_PUBLISH_REQUESTS + 5; id++) {
            pool.startPublishing(subscription(100L + id, 1000L));
        }

        verify(conversation, times(OpcuaPublishPool.MAX_OUTSTANDING_PUBLISH_REQUESTS))
            .submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
    }

    /** The server holds a request up to the keep-alive of the slowest subscription. */
    @Test
    void theTimeoutHintFollowsTheSlowestPublishingSubscription() {
        pool.startPublishing(handle);
        pool.startPublishing(subscription(8L, 3000L));

        verify(conversation).createRequestHeader(10_000L);
        verify(conversation).createRequestHeader(30_000L);
        // The client waits as long as the server may hold the request (plus request-timeout-ms).
        verify(conversation).submit(any(PublishRequest.class), eq(PublishResponse.class), eq(10_000L));
        verify(conversation).submit(any(PublishRequest.class), eq(PublishResponse.class), eq(30_000L));
    }

    /** An unsubscribed subscription no longer counts towards the requests kept out. */
    @Test
    void anUnsubscribedSubscriptionNoLongerCounts() {
        when(conversation.submit(any(DeleteSubscriptionsRequest.class), eq(DeleteSubscriptionsResponse.class)))
            .thenReturn(new CompletableFuture<>());
        OpcuaSubscriptionHandle other = subscription(8L, 1000L);
        pool.startPublishing(handle);
        pool.startPublishing(other);

        other.stopSubscriber();
        answers.getFirst().complete(response(false));
        answers.get(1).complete(response(false));
        pool.fill();

        assertEquals(1, pool.bound());
        verify(conversation, times(3)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
    }

    /** Once its monitored items are created, a subscription publishes until it is stopped. */
    @Test
    void aSubscriptionPublishesOnceItsItemsAreCreated() {
        CompletableFuture<CreateMonitoredItemsResponse> created = new CompletableFuture<>();
        when(conversation.submit(any(CreateMonitoredItemsRequest.class), eq(CreateMonitoredItemsResponse.class)))
            .thenReturn(created);
        CompletableFuture<OpcuaSubscriptionHandle> started = handle.onSubscribeCreateMonitoredItemsRequest();
        verify(conversation, never()).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());

        created.complete(new CreateMonitoredItemsResponse(null,
            List.of(new MonitoredItemCreateResult(new StatusCode(0L), 1L, 1000.0, 1L, null)), List.of()));

        assertEquals(handle, started.join());
        assertEquals(1, pool.bound());
        verify(conversation, times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        handle.onConnectionLost();
        assertEquals(0, pool.bound());
    }

    /**
     * A subscription stopped while its monitored items are being created does not start
     * publishing when they are.
     */
    @Test
    void aSubscriptionStoppedWhileItsItemsAreCreatedDoesNotStartPublishing() {
        CompletableFuture<CreateMonitoredItemsResponse> created = new CompletableFuture<>();
        when(conversation.submit(any(CreateMonitoredItemsRequest.class), eq(CreateMonitoredItemsResponse.class)))
            .thenReturn(created);
        CompletableFuture<OpcuaSubscriptionHandle> started = handle.onSubscribeCreateMonitoredItemsRequest();

        handle.onConnectionLost();
        created.complete(new CreateMonitoredItemsResponse(null,
            List.of(new MonitoredItemCreateResult(new StatusCode(0L), 1L, 1000.0, 1L, null)), List.of()));

        assertEquals(handle, started.join());
        assertEquals(0, pool.bound());
        verify(conversation, never()).submit(any(PublishRequest.class), eq(PublishResponse.class), anyLong());
        verify(conversation, never()).createRequestHeader(anyLong());
    }

    private OpcuaSubscriptionHandle subscription(long id, long publishingInterval) {
        PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of("value-1")));
        when(request.getTag("value-1")).thenReturn(
            new DefaultPlcSubscriptionTag(PlcSubscriptionType.CHANGE_OF_STATE, OpcuaTag.of("ns=2;s=value"), null));
        OpcuaSubscriptionHandle subscription = new OpcuaSubscriptionHandle(connection, conversation, pool, request,
            id, publishingInterval, publishingInterval, 1L);
        subscriptions.put(id, subscription);
        return subscription;
    }

    /** A publish answer without notification data; {@code more} says the server holds more. */
    private static PublishResponse response(boolean more) {
        return new PublishResponse(null, SUBSCRIPTION_ID, List.of(), more,
            new NotificationMessage(1L, 0L, null), List.of(), List.of());
    }
}
