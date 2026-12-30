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

import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.function.LongFunction;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.PublishRequest;
import org.apache.plc4x.java.opcua.readwrite.PublishResponse;
import org.apache.plc4x.java.opcua.readwrite.RequestHeader;
import org.apache.plc4x.java.opcua.readwrite.SubscriptionAcknowledgement;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The publish requests of one session. A publish request belongs to the session, not to a
 * subscription: the server answers it with the notifications of whichever subscription has some,
 * or with the keep-alive of one that has had none for its keep-alive interval, and names that
 * subscription in the response's subscriptionId. The response is handed to that subscription, and
 * its sequence numbers are acknowledged under that subscription's id.
 * <p>
 * The server holds a publish request until it has something to answer with, and answers one that
 * waited longer than its timeout hint with BadTimeout. So the number of requests waiting for their
 * answer is bounded: one per publishing subscription, at most
 * {@link #MAX_OUTSTANDING_PUBLISH_REQUESTS}. A subscription that starts publishing sends one, and
 * each tick of a subscription's publishing timer sends one while fewer are out; an answer with
 * notifications, or one saying the server holds more, is followed by the next request at once;
 * after a keep-alive or an error the slot waits for the next tick.
 */
public class OpcuaPublishPool {

    /**
     * The most publish requests waiting for their answer at once. Up to this many subscriptions,
     * each has one; more subscriptions share them, and the server answers a subscription that
     * found no request waiting with the next one that arrives.
     */
    static final int MAX_OUTSTANDING_PUBLISH_REQUESTS = 10;

    /**
     * The most sequence numbers acknowledged in one publish request. A PublishResponse lists every
     * notification the server still holds for retransmission, as many as fit in a message; the
     * rest stay listed until a later request acknowledges them.
     */
    static final int MAX_ACKNOWLEDGEMENTS_PER_PUBLISH = 1024;

    private static final Logger LOGGER = LoggerFactory.getLogger(OpcuaPublishPool.class);

    private final Conversation conversation;
    /** The session's subscriptions by id, those still being set up included. */
    private final LongFunction<OpcuaSubscriptionHandle> subscriptions;
    /** The subscriptions whose publishing timer runs; they set the bound and the timeout hint. */
    private final Set<OpcuaSubscriptionHandle> publishing = ConcurrentHashMap.newKeySet();
    private final AtomicInteger outstanding = new AtomicInteger();

    private record Acknowledgement(long subscriptionId, long sequenceNumber) {
    }

    /** Sequence numbers to acknowledge with the next publish request, in the order listed. */
    private final Set<Acknowledgement> pendingAcknowledgements = new LinkedHashSet<>();

    /**
     * @param conversation  the session's conversation, which sends the requests
     * @param subscriptions finds a subscription of the session by its id, or returns null
     */
    public OpcuaPublishPool(Conversation conversation, LongFunction<OpcuaSubscriptionHandle> subscriptions) {
        this.conversation = conversation;
        this.subscriptions = subscriptions;
    }

    /** Counts the subscription in from now on and sends a request for it, within the bound. */
    void startPublishing(OpcuaSubscriptionHandle subscription) {
        publishing.add(subscription);
        fill();
    }

    /**
     * Counts the subscription out and drops what was still to be acknowledged for it. A request
     * already waiting stays out; the server answers it for another subscription, or with an error
     * once the last one is gone.
     */
    void stopPublishing(OpcuaSubscriptionHandle subscription) {
        publishing.remove(subscription);
        long subscriptionId = subscription.getSubscriptionId();
        synchronized (pendingAcknowledgements) {
            pendingAcknowledgements.removeIf(ack -> ack.subscriptionId() == subscriptionId);
        }
    }

    /**
     * Sends one publish request, unless as many wait for their answer as the bound allows. One per
     * call, whoever calls: each subscription's timer, a subscription that starts publishing, and
     * an answer with notifications each fill one slot. So a server that answers every request at
     * once with an error gets one request per subscription and publishing interval, as when each
     * subscription sent its own, and a request refused before this returns cannot make it spin.
     */
    void fill() {
        while (true) {
            int current = outstanding.get();
            if (current >= bound()) {
                return;
            }
            if (outstanding.compareAndSet(current, current + 1)) {
                send();
                return;
            }
        }
    }

    /** One request per publishing subscription, at most {@link #MAX_OUTSTANDING_PUBLISH_REQUESTS}. */
    int bound() {
        return Math.min(publishing.size(), MAX_OUTSTANDING_PUBLISH_REQUESTS);
    }

    /** The number of publish requests waiting for their answer. */
    int outstanding() {
        return outstanding.get();
    }

    /**
     * Ten publishing intervals of the slowest publishing subscription, twice the keep-alive interval
     * the subscriptions are created with: an idle session's request is answered by a keep-alive
     * within that time.
     */
    long timeoutHint() {
        long longestInterval = 0;
        for (OpcuaSubscriptionHandle subscription : publishing) {
            longestInterval = Math.max(longestInterval, subscription.getRevisedCycleTime());
        }
        return longestInterval * 10;
    }

    private void send() {
        CompletableFuture<PublishResponse> answer;
        try {
            long timeoutHint = timeoutHint();
            RequestHeader requestHeader = conversation.createRequestHeader(timeoutHint);
            List<SubscriptionAcknowledgement> acks = takeAcknowledgements();
            PublishRequest publishRequest = new PublishRequest(requestHeader, acks);
            LOGGER.trace("Sending publish request with {} acks", acks.size());
            // The server may hold the request up to its timeout hint; the client waits that long
            // plus request-timeout-ms, not request-timeout-ms alone.
            answer = conversation.submit(publishRequest, PublishResponse.class, timeoutHint);
        } catch (RuntimeException e) {
            outstanding.decrementAndGet();
            // Not rethrown: an exception escaping a scheduled task would end that subscription's
            // publishing timer for good, without a word. The next tick tries again.
            LOGGER.warn("Publish request could not be sent", e);
            return;
        }
        answer.thenApply(this::dispatch).whenComplete((hadNotifications, error) -> {
            outstanding.decrementAndGet();
            if (error != null) {
                if (publishing.isEmpty()) {
                    // The server answers the requests left waiting after the last subscription
                    // is deleted with BadNoSubscription.
                    LOGGER.debug("Publish request answered with an error after the last subscription stopped", error);
                } else {
                    LOGGER.warn("Publish request resulted in error reported by server", error);
                }
            } else if (hadNotifications && !publishing.isEmpty()) {
                // On the scheduler thread, not the one that received the answer.
                OpcuaSubscriptionHandle.EXECUTOR.execute(this::fill);
            }
        });
    }

    /**
     * Hands a response to the subscription it names. Returns whether it carried notifications or
     * said the server holds more, so that the next request goes out at once.
     */
    private boolean dispatch(PublishResponse response) {
        long subscriptionId = response.getSubscriptionId();
        OpcuaSubscriptionHandle subscription = subscriptions.apply(subscriptionId);
        if (subscription == null || subscription.isStopped()) {
            // Unknown, or unsubscribed and its deletion not answered yet: its consumers are done,
            // and the deletion ends what the server still holds for it.
            LOGGER.debug("Publish response for subscription {}, which is not (or no longer) known", subscriptionId);
        } else {
            rememberAcknowledgements(subscriptionId, response.getAvailableSequenceNumbers());
            subscription.onNotificationMessage(response.getNotificationMessage());
        }
        List<?> notificationData = response.getNotificationMessage().getNotificationData();
        // A keep-alive carries no notification data; the next request then waits for the next
        // tick, so that a server answering at once cannot make the pool spin.
        return (notificationData != null && !notificationData.isEmpty()) || response.getMoreNotifications();
    }

    /**
     * Notes the sequence numbers a PublishResponse lists for the next request to acknowledge. A
     * number listed again is noted once, and no more than {@link #MAX_ACKNOWLEDGEMENTS_PER_PUBLISH}
     * are kept: the server lists the others again in a later response.
     */
    private void rememberAcknowledgements(long subscriptionId, List<Long> availableSequenceNumbers) {
        if (availableSequenceNumbers == null) {
            return;
        }
        synchronized (pendingAcknowledgements) {
            for (Long sequenceNumber : availableSequenceNumbers) {
                if (pendingAcknowledgements.size() >= MAX_ACKNOWLEDGEMENTS_PER_PUBLISH) {
                    LOGGER.debug("Subscription {}: {} sequence numbers listed, acknowledging {} with the next "
                        + "publish request", subscriptionId, availableSequenceNumbers.size(),
                        MAX_ACKNOWLEDGEMENTS_PER_PUBLISH);
                    return;
                }
                if (sequenceNumber != null) {
                    pendingAcknowledgements.add(new Acknowledgement(subscriptionId, sequenceNumber));
                }
            }
        }
    }

    /** Takes the noted sequence numbers as the acknowledgements of the next publish request. */
    private List<SubscriptionAcknowledgement> takeAcknowledgements() {
        synchronized (pendingAcknowledgements) {
            List<SubscriptionAcknowledgement> acks = new ArrayList<>(pendingAcknowledgements.size());
            for (Acknowledgement ack : pendingAcknowledgements) {
                acks.add(new SubscriptionAcknowledgement(ack.subscriptionId(), ack.sequenceNumber()));
            }
            pendingAcknowledgements.clear();
            return acks;
        }
    }
}
