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
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.after;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.timeout;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.lang.reflect.Field;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import org.apache.plc4x.java.api.exceptions.PlcProtocolException;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.opcua.OpcuaConnection;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.NotificationMessage;
import org.apache.plc4x.java.opcua.readwrite.PublishRequest;
import org.apache.plc4x.java.opcua.readwrite.PublishResponse;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * GH-2753: the server holds a publish request until it has notifications or the keep-alive
 * interval is up, and answers one that waited past its timeout hint with BadTimeout. One request
 * per publishing interval, answered by an idle subscription only once per keep-alive interval,
 * piled up on the server and timed out in bursts. Only one request is out at a time now.
 */
class OpcuaPublishPacingTest {

    private static final long SUBSCRIPTION_ID = 7L;

    private Conversation conversation;
    private OpcuaSubscriptionHandle handle;
    /** The answers of the requests sent, in the order sent; each completed by the test. */
    private final List<CompletableFuture<PublishResponse>> answers = new CopyOnWriteArrayList<>();

    @BeforeEach
    void setUp() {
        conversation = mock(Conversation.class);
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class))).thenAnswer(invocation -> {
            CompletableFuture<PublishResponse> answer = new CompletableFuture<>();
            answers.add(answer);
            return answer;
        });
        PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
        when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of("value-1")));
        OpcuaConnection connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        handle = new OpcuaSubscriptionHandle(connection, conversation, request, SUBSCRIPTION_ID, 1000L);
    }

    @Test
    void noPublishRequestIsSentWhileTheLastOneIsUnanswered() {
        handle.sendPublishRequest();
        handle.sendPublishRequest();
        handle.sendPublishRequest();
        verify(conversation, times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class));

        answers.getFirst().completeExceptionally(new PlcProtocolException("Server returned error BadTimeout"));
        handle.sendPublishRequest();
        verify(conversation, times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class));

        answers.get(1).complete(response(false));
        handle.sendPublishRequest();
        verify(conversation, times(3)).submit(any(PublishRequest.class), eq(PublishResponse.class));
    }

    @Test
    void anAnswerWithNotificationsIsFollowedByTheNextRequestAtOnce() throws Exception {
        startPublishing();
        handle.sendPublishRequest();

        answers.getFirst().complete(response(true));

        verify(conversation, timeout(5000).times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class));
    }

    @Test
    void aKeepAliveIsFollowedByTheNextRequestOnlyOnTheNextInterval() throws Exception {
        startPublishing();
        handle.sendPublishRequest();

        answers.getFirst().complete(response(false));

        verify(conversation, after(300).times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class));
    }

    /**
     * A request that cannot be sent does not escape the scheduled task, which would end the publish
     * loop for good, and does not block the next one.
     */
    @Test
    void aRequestThatCannotBeSentLeavesTheLoopRunning() {
        when(conversation.submit(any(PublishRequest.class), eq(PublishResponse.class)))
            .thenThrow(new IllegalStateException("message too large"))
            .thenAnswer(invocation -> {
                CompletableFuture<PublishResponse> answer = new CompletableFuture<>();
                answers.add(answer);
                return answer;
            });

        assertDoesNotThrow(() -> handle.sendPublishRequest());
        handle.sendPublishRequest();

        verify(conversation, times(2)).submit(any(PublishRequest.class), eq(PublishResponse.class));
        assertEquals(1, answers.size());
    }

    /** GH-1031: a subscription whose connection is lost sends nothing more. */
    @Test
    void aSubscriptionWhoseConnectionIsLostSendsNoFurtherRequest() throws Exception {
        startPublishing();
        handle.sendPublishRequest();

        handle.onConnectionLost();
        answers.getFirst().complete(response(true));

        verify(conversation, after(300).times(1)).submit(any(PublishRequest.class), eq(PublishResponse.class));
    }

    /** What scheduling the publish loop does, without its timer. */
    private void startPublishing() throws Exception {
        Field publishing = OpcuaSubscriptionHandle.class.getDeclaredField("publishing");
        publishing.setAccessible(true);
        publishing.setBoolean(handle, true);
    }

    /** A publish answer without notification data; {@code more} says the server holds more. */
    private static PublishResponse response(boolean more) {
        return new PublishResponse(null, SUBSCRIPTION_ID, List.of(), more,
            new NotificationMessage(1L, 0L, null), List.of(), List.of());
    }
}
