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
package org.apache.plc4x.java.utils.cache;

import org.apache.plc4x.java.api.EventPlcConnection;
import org.apache.plc4x.java.api.PlcConnection;
import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.api.listener.ConnectionStateListener;
import org.apache.plc4x.java.api.listener.EventListener;
import org.apache.plc4x.java.api.messages.PlcPingResponse;
import org.apache.plc4x.java.api.messages.PlcSubscriptionRequest;
import org.apache.plc4x.java.api.messages.PlcSubscriptionResponse;
import org.apache.plc4x.java.api.model.PlcConnectionStateChangedEvent;
import org.apache.plc4x.java.api.model.PlcSubscriptionHandle;
import org.apache.plc4x.java.api.model.PlcSubscriptionTag;
import org.apache.plc4x.java.api.model.PlcTag;
import org.apache.plc4x.java.api.types.ConnectionStateChangeType;
import org.apache.plc4x.java.api.types.PlcSubscriptionType;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.ArrayDeque;
import java.util.Deque;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.Mockito.*;

/**
 * Re-establishing the recorded subscriptions whenever the container has to create a new connection.
 */
class ConnectionRecoveryTest {

    private ScheduledExecutorService scheduler;
    private final Deque<Object> connects = new ArrayDeque<>();
    private final AtomicInteger connectCount = new AtomicInteger();
    private ConnectionContainer container;

    @BeforeEach
    void setUp() {
        scheduler = Executors.newSingleThreadScheduledExecutor();
        container = new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            Object next = connects.poll();
            if (next instanceof PlcConnectionException e) {
                throw e;
            }
            return ((FakeConnection) next).connection;
        }, scheduler,
            60_000, // maxIdleTimeMs
            0,      // maxLeaseTimeMs: no forced return during a test
            10_000, // maxWaitTimeMs
            5_000,  // pingTimeoutMs
            60_000, // idlePingThresholdMs
            0);     // closeTimeoutMs: close synchronously
    }

    @AfterEach
    void tearDown() {
        container.close();
        scheduler.shutdownNow();
    }

    @Test
    void reconnectAfterAnInvalidatedLeaseRestoresTheSubscriptions() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        assertEquals(1, first.subscriptions.get());

        // An operation fails: the lease is given back invalid and the container drops the connection.
        first.failPings();
        assertThrows(Exception.class, () -> lease.ping().get(5, TimeUnit.SECONDS));
        lease.close();
        assertTrue(container.isClosed());

        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(second.connection, next.getDelegate().get());
        assertEquals(1, second.subscriptions.get(), "the recorded subscription must be made again on the new connection");
        next.close();
    }

    @Test
    void reconnectAfterTheIdleTimeoutRestoresTheSubscriptions() throws Exception {
        ConnectionContainer shortIdle = new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            return ((FakeConnection) connects.poll()).connection;
        }, scheduler, 1, 0, 10_000, 5_000, 60_000, 0);
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) shortIdle.lease().get(5, TimeUnit.SECONDS);
            subscribe(lease);
            lease.close();
            // The idle timeout (1 ms) closes the connection on the scheduler thread.
            org.awaitility.Awaitility.await().atMost(5, TimeUnit.SECONDS).until(shortIdle::isClosed);

            LeasedPlcConnection next = (LeasedPlcConnection) shortIdle.lease().get(5, TimeUnit.SECONDS);
            assertSame(second.connection, next.getDelegate().get());
            assertEquals(1, second.subscriptions.get(), "the recorded subscription must be made again on the new connection");
            next.close();
        } finally {
            shortIdle.close();
        }
    }

    // ----------------------------------------------------------------------------------------------

    /** Subscribes one change-of-state tag through the lease, the way an application does. */
    static PlcSubscriptionResponse subscribe(LeasedPlcConnection lease) throws Exception {
        return lease.subscriptionRequestBuilder()
            .setConsumer(event -> { })
            .addChangeOfStateTagAddress("tag1", "address")
            .build()
            .execute()
            .get(5, TimeUnit.SECONDS);
    }

    /** Lets every task queued on the (single-threaded) scheduler before this call run to completion. */
    void drainScheduler() throws Exception {
        scheduler.submit(() -> { }).get(10, TimeUnit.SECONDS);
    }

    /** A connection that supports event listeners, counts the subscriptions made on it and can report a loss. */
    static final class FakeConnection {

        abstract static class EventConnection implements EventPlcConnection { }

        final EventConnection connection = mock(EventConnection.class);
        final List<EventListener> listeners = new CopyOnWriteArrayList<>();
        final AtomicInteger subscriptions = new AtomicInteger();

        FakeConnection() {
            when(connection.isConnected()).thenReturn(true);
            doReturn(CompletableFuture.completedFuture(mock(PlcPingResponse.class))).when(connection).ping();
            doAnswer(inv -> listeners.add(inv.getArgument(0))).when(connection).addEventListener(any());
            doAnswer(inv -> listeners.remove(inv.getArgument(0))).when(connection).removeEventListener(any());
            when(connection.subscriptionRequestBuilder()).thenAnswer(inv -> newSubscriptionBuilder());
        }

        void failPings() {
            doReturn(CompletableFuture.failedFuture(new RuntimeException("connection lost"))).when(connection).ping();
        }

        /** Reports a state change to the registered listeners, on the calling thread, as a driver does. */
        void fire(ConnectionStateChangeType type) {
            PlcConnectionStateChangedEvent event = new PlcConnectionStateChangedEvent(type, "test");
            for (EventListener listener : listeners) {
                if (listener instanceof ConnectionStateListener stateListener) {
                    stateListener.onConnectionStateChanged(event);
                }
            }
        }

        private PlcSubscriptionRequest.Builder newSubscriptionBuilder() {
            PlcSubscriptionTag tag = mock(PlcSubscriptionTag.class);
            when(tag.getPlcSubscriptionType()).thenReturn(PlcSubscriptionType.CHANGE_OF_STATE);
            when(tag.getTag()).thenReturn(mock(PlcTag.class));
            when(tag.getDuration()).thenReturn(Optional.empty());

            PlcSubscriptionResponse response = mock(PlcSubscriptionResponse.class);
            PlcSubscriptionHandle handle = mock(PlcSubscriptionHandle.class);
            when(response.getTagNames()).thenReturn(List.of("tag1"));
            when(response.getSubscriptionHandle("tag1")).thenReturn(handle);
            when(response.getSubscriptionHandles()).thenReturn(List.of(handle));

            PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
            when(request.getTagNames()).thenReturn(new LinkedHashSet<>(List.of("tag1")));
            when(request.getTag("tag1")).thenReturn(tag);
            doAnswer(inv -> {
                subscriptions.incrementAndGet();
                return CompletableFuture.completedFuture(response);
            }).when(request).execute();

            PlcSubscriptionRequest.Builder builder = mock(PlcSubscriptionRequest.Builder.class, RETURNS_SELF);
            when(builder.build()).thenReturn(request);
            return builder;
        }
    }
}
