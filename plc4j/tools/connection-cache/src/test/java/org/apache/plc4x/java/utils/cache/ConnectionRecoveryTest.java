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
import org.apache.plc4x.java.api.messages.PlcUnsubscriptionRequest;
import org.apache.plc4x.java.api.messages.PlcUnsubscriptionResponse;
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
            0,      // closeTimeoutMs: close synchronously
            scheduler); // handle a loss on the single scheduler thread, so drainScheduler() waits for it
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
    void reconnectAfterTheIdleTimeoutRestoresTheEventListeners() throws Exception {
        ConnectionContainer zeroIdle = zeroIdleContainer();
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            ConnectionStateListener listener = event -> { };
            lease.addEventListener(listener);
            lease.close();
            // The idle timeout (0 ms) closes the connection: an event listener alone does not keep it open.
            drainScheduler();
            assertTrue(zeroIdle.isClosed());

            LeasedPlcConnection next = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            assertSame(second.connection, next.getDelegate().get());
            assertTrue(second.listeners.contains(listener), "the recorded listener must be added to the new connection");
            next.close();
        } finally {
            zeroIdle.close();
        }
    }

    @Test
    void theIdleTimeoutKeepsAConnectionWithSubscriptionsOpenUntilTheyAreUnsubscribed() throws Exception {
        ConnectionContainer zeroIdle = zeroIdleContainer();
        FakeConnection first = new FakeConnection();
        connects.add(first);
        try {
            // Subscribe and give the lease back: the subscription goes on delivering without a lease.
            LeasedPlcConnection lease = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            PlcSubscriptionResponse response = subscribe(lease);
            lease.close();
            drainScheduler();
            assertFalse(zeroIdle.isClosed(), "a connection with subscriptions is not idle");
            verify(first.connection, never()).close();

            // Unsubscribing takes a lease; once it is given back and the idle time has passed, the connection closes.
            LeasedPlcConnection unsubscriber = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            unsubscriber.unsubscriptionRequestBuilder()
                .addHandles(response.getSubscriptionHandles())
                .build()
                .execute()
                .get(5, TimeUnit.SECONDS);
            assertEquals(0, zeroIdle.getStateTracker().getSubscriptionCount());
            unsubscriber.close();
            drainScheduler();
            assertTrue(zeroIdle.isClosed());
            verify(first.connection).close();
            assertEquals(1, connectCount.get());
        } finally {
            zeroIdle.close();
        }
    }

    @Test
    void unsubscribingOneTagRestoresOnlyTheOthersAndMapsTheirHandles() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        PlcSubscriptionResponse response = subscribe(lease, "tag1", "tag2");
        unsubscribe(lease, response.getSubscriptionHandle("tag1"));
        assertEquals(1, container.getStateTracker().getSubscriptionCount(), "tag2 is still subscribed");

        // The connection is dropped; the new one gets only the tag still subscribed.
        first.failPings();
        assertThrows(Exception.class, () -> lease.ping().get(5, TimeUnit.SECONDS));
        lease.close();
        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(second.connection, next.getDelegate().get());
        assertEquals(List.of(List.of("tag2")), second.subscribedTags);

        // The handle from the first connection still unsubscribes tag2, on the new connection.
        PlcUnsubscriptionRequest request = next.unsubscriptionRequestBuilder()
            .addHandles(List.of(response.getSubscriptionHandle("tag2")))
            .build();
        PlcSubscriptionHandle restored = container.getStateTracker().getCurrentHandle(
            first.subscribedHandle(0, "tag2"));
        assertSame(second.subscribedHandle(0, "tag2"), restored);
        assertEquals(List.of(restored), request.getSubscriptionHandles());
        request.execute().get(5, TimeUnit.SECONDS);
        assertEquals(0, container.getStateTracker().getSubscriptionCount());
        next.close();
    }

    @Test
    void theIdleTimeoutKeepsAConnectionOpenWhileOneTagOfASubscriptionIsLeft() throws Exception {
        ConnectionContainer zeroIdle = zeroIdleContainer();
        FakeConnection first = new FakeConnection();
        connects.add(first);
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            PlcSubscriptionResponse response = subscribe(lease, "tag1", "tag2");
            unsubscribe(lease, response.getSubscriptionHandle("tag1"));
            lease.close();
            drainScheduler();
            assertFalse(zeroIdle.isClosed(), "tag2 still delivers events");

            LeasedPlcConnection unsubscriber = (LeasedPlcConnection) zeroIdle.lease().get(5, TimeUnit.SECONDS);
            unsubscribe(unsubscriber, response.getSubscriptionHandle("tag2"));
            unsubscriber.close();
            drainScheduler();
            assertTrue(zeroIdle.isClosed());
        } finally {
            zeroIdle.close();
        }
    }

    @Test
    void aListenerThatGivesItsLeaseBackOnDisconnectedDoesNotBlockTheReconnect() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        java.util.concurrent.CountDownLatch closing = new java.util.concurrent.CountDownLatch(1);
        java.util.concurrent.CountDownLatch releaseClose = new java.util.concurrent.CountDownLatch(1);
        // A driver reports DISCONNECTED from close(), on the thread that closes.
        doAnswer(inv -> {
            closing.countDown();
            assertTrue(releaseClose.await(10, TimeUnit.SECONDS));
            first.fire(ConnectionStateChangeType.DISCONNECTED);
            return null;
        }).when(first.connection).close();
        java.util.concurrent.ExecutorService reconnector = Executors.newSingleThreadExecutor(task -> {
            Thread thread = new Thread(task, "reconnector");
            thread.setDaemon(true);
            return thread;
        });
        ConnectionContainer unboundedClose = new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            return ((FakeConnection) connects.poll()).connection;
        }, scheduler, 60_000, 0, 10_000, 5_000, 60_000, 0, reconnector);
        Thread lessee = null;
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) unboundedClose.lease().get(5, TimeUnit.SECONDS);
            subscribe(lease);
            lease.addEventListener((ConnectionStateListener) event -> {
                if (event.getChangeType() == ConnectionStateChangeType.DISCONNECTED) {
                    lease.close();
                }
            });

            // The reconnect closes the lost connection while the lessee gives the lease back.
            first.fire(ConnectionStateChangeType.CONNECTION_LOST);
            assertTrue(closing.await(10, TimeUnit.SECONDS));
            lessee = new Thread(lease::close, "lessee");
            lessee.setDaemon(true);
            lessee.start();
            Thread started = lessee;
            org.awaitility.Awaitility.await().atMost(10, TimeUnit.SECONDS)
                .until(() -> started.getState() == Thread.State.WAITING || !started.isAlive());
            releaseClose.countDown();

            lessee.join(10_000);
            assertFalse(lessee.isAlive(), "giving the lease back must not wait for the listener the close calls");
            reconnector.submit(() -> { }).get(10, TimeUnit.SECONDS);
            assertTrue(lease.isReturned());
            assertSame(second.connection, unboundedClose.getConnection());
            assertEquals(1, second.subscriptions.get());
        } finally {
            releaseClose.countDown();
            if (lessee == null || !lessee.isAlive()) {
                unboundedClose.close();
            }
            reconnector.shutdownNow();
        }
    }

    @Test
    void lossDuringALeaseResubscribesOnANewConnectionTheLeaseThenUses() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);

        // The client holds its lease and only waits for subscription events.
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();

        assertEquals(1, second.subscriptions.get(), "the subscription must be made again on the new connection");
        verify(first.connection).close();
        assertTrue(first.listeners.isEmpty(), "the cache's listener must be removed from the lost connection");
        assertSame(second.connection, container.getConnection());
        assertSame(second.connection, lease.getDelegate().get(), "the lease must go on with the new connection");
        assertEquals(2, connectCount.get());

        // Giving the lease back is a normal return: the new connection stays.
        lease.close();
        assertFalse(container.isClosed());
        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(second.connection, next.getDelegate().get());
        assertEquals(2, connectCount.get());
        next.close();
    }

    @Test
    void lossWhileIdleResubscribesOnANewConnection() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);

        // Subscribe and give the lease back: the subscription goes on delivering without a lease.
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        lease.close();

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();

        assertEquals(1, second.subscriptions.get());
        assertSame(second.connection, container.getConnection());
        verify(first.connection).close();
        assertEquals(1, second.listeners.size(), "the new connection is watched for a loss as well");
    }

    @Test
    void onlyALossOfTheCurrentConnectionReconnects() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);

        // A graceful disconnect or another state change is not a loss.
        first.fire(ConnectionStateChangeType.DISCONNECTED);
        first.fire(ConnectionStateChangeType.MODE_STOP);
        drainScheduler();
        assertEquals(1, connectCount.get());
        assertSame(first.connection, container.getConnection());

        // A driver that reports the same loss twice gets one reconnect: the second report names a
        // connection the container no longer holds.
        List<EventListener> watching = List.copyOf(first.listeners);
        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        for (EventListener listener : watching) {
            ((ConnectionStateListener) listener).onConnectionStateChanged(
                new PlcConnectionStateChangedEvent(ConnectionStateChangeType.CONNECTION_LOST, "again"));
        }
        drainScheduler();
        assertEquals(2, connectCount.get());
        assertEquals(1, second.subscriptions.get());
        lease.close();
    }

    @Test
    void aFailedReconnectIsRetriedByTheNextLease() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection third = new FakeConnection();
        connects.add(first);
        connects.add(new PlcConnectionException("device unreachable"));
        connects.add(third);

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        lease.close();

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        assertTrue(container.isClosed(), "a failed reconnect leaves the container without a connection");
        assertEquals(2, connectCount.get());

        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(third.connection, next.getDelegate().get());
        assertEquals(1, third.subscriptions.get());
        next.close();
    }

    @Test
    void aFailureOfTheLostConnectionDoesNotInvalidateItsReplacement() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);

        // One request on the old connection fails before the loss is handled, one after.
        doReturn(CompletableFuture.failedFuture(new RuntimeException("broken pipe"))).when(first.connection).ping();
        assertThrows(Exception.class, () -> lease.ping().get(5, TimeUnit.SECONDS));
        CompletableFuture<PlcPingResponse> pending = new CompletableFuture<>();
        doReturn(pending).when(first.connection).ping();
        CompletableFuture<? extends PlcPingResponse> late = lease.ping();

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        pending.completeExceptionally(new RuntimeException("connection lost"));
        assertTrue(late.isCompletedExceptionally());

        // Neither failure concerns the connection the lease now uses: giving it back is a normal return.
        lease.close();
        assertSame(second.connection, container.getConnection());
        verify(second.connection, never()).close();
        assertEquals(2, connectCount.get());
    }

    @Test
    void aFailureOfTheReplacementStillInvalidatesIt() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        second.failPings();
        assertThrows(Exception.class, () -> lease.ping().get(5, TimeUnit.SECONDS));

        lease.close();
        assertTrue(container.isClosed());
        verify(second.connection).close();
        assertTrue(second.listeners.isEmpty());
    }

    @Test
    void aLossAfterTheContainerWasClosedIsIgnored() throws Exception {
        FakeConnection first = new FakeConnection();
        connects.add(first);
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        List<EventListener> watching = List.copyOf(first.listeners);
        assertEquals(1, watching.size());

        container.close();
        assertTrue(first.listeners.isEmpty(), "closing the container stops watching its connection");
        ((ConnectionStateListener) watching.get(0)).onConnectionStateChanged(
            new PlcConnectionStateChangedEvent(ConnectionStateChangeType.CONNECTION_LOST, "late"));
        drainScheduler();
        assertEquals(1, connectCount.get());

        // Once the scheduler is gone a loss report is dropped without an error.
        scheduler.shutdownNow();
        ((ConnectionStateListener) watching.get(0)).onConnectionStateChanged(
            new PlcConnectionStateChangedEvent(ConnectionStateChangeType.CONNECTION_LOST, "after shutdown"));
        assertEquals(1, connectCount.get());
    }

    @Test
    void aContainerClosedWhileTheLostConnectionClosesDoesNotConnectAgain() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        java.util.concurrent.CountDownLatch closing = new java.util.concurrent.CountDownLatch(1);
        java.util.concurrent.CountDownLatch releaseClose = new java.util.concurrent.CountDownLatch(1);
        doAnswer(inv -> {
            closing.countDown();
            releaseClose.await(10, TimeUnit.SECONDS);
            return null;
        }).when(first.connection).close();
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
            subscribe(lease);
            lease.close();

            first.fire(ConnectionStateChangeType.CONNECTION_LOST);
            assertTrue(closing.await(10, TimeUnit.SECONDS));
            container.close();
        } finally {
            releaseClose.countDown();
        }
        drainScheduler();
        assertTrue(container.isClosed());
        assertEquals(1, connectCount.get(), "a closed container must not connect again");
    }

    @Test
    void aClosedContainerRefusesLeasesAndDoesNotConnectAgain() throws Exception {
        FakeConnection first = new FakeConnection();
        connects.add(first);
        connects.add(new FakeConnection());
        container.lease().get(5, TimeUnit.SECONDS).close();
        container.close();

        java.util.concurrent.ExecutionException refused = assertThrows(java.util.concurrent.ExecutionException.class,
            () -> container.lease().get(5, TimeUnit.SECONDS));
        assertInstanceOf(PlcConnectionException.class, refused.getCause());
        assertEquals(1, connectCount.get(), "a closed container must not connect again");
        assertTrue(container.isClosed());
        verify(first.connection).close();
    }

    @Test
    void closingTheContainerRefusesItsWaitersInsteadOfHandingThemTheClosingConnection() throws Exception {
        FakeConnection first = new FakeConnection();
        connects.add(first);
        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        java.util.concurrent.Future<PlcConnection> waiter = container.lease();

        container.close();

        java.util.concurrent.ExecutionException refused = assertThrows(java.util.concurrent.ExecutionException.class,
            () -> waiter.get(5, TimeUnit.SECONDS));
        assertInstanceOf(PlcConnectionException.class, refused.getCause());
        assertTrue(lease.isReturned());
        assertFalse(container.isLeased());
        verify(first.connection).close();
    }

    @Test
    void aLeaseReturnedToAClosedContainerWithoutAConnectionDoesNotConnectForAWaiter() throws Exception {
        FakeConnection first = new FakeConnection();
        connects.add(first);
        connects.add(new PlcConnectionException("device unreachable")); // the reconnect after the loss
        connects.add(new FakeConnection());

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        java.util.concurrent.Future<PlcConnection> waiter = container.lease();
        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        assertTrue(container.isClosed(), "the reconnect failed");

        // Closing the container gives the lease back while a caller waits and there is no connection.
        container.close();

        assertThrows(java.util.concurrent.ExecutionException.class, () -> waiter.get(5, TimeUnit.SECONDS));
        assertEquals(2, connectCount.get(), "a closed container must not connect again");
        assertTrue(container.isClosed());
        assertFalse(container.isLeased());
    }

    @Test
    void aReturnThatCannotConnectForAWaiterLeavesTheContainerFree() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection fourth = new FakeConnection();
        connects.add(first);
        connects.add(new PlcConnectionException("device unreachable")); // the reconnect after the loss
        connects.add(new PlcConnectionException("device unreachable")); // the return, for the waiter
        connects.add(fourth);

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        subscribe(lease);
        java.util.concurrent.Future<PlcConnection> waiter = container.lease();
        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        assertTrue(container.isClosed(), "the reconnect failed");

        // The lease comes back while a caller waits; connecting for it fails as well.
        lease.close();
        java.util.concurrent.ExecutionException failed =
            assertThrows(java.util.concurrent.ExecutionException.class, () -> waiter.get(5, TimeUnit.SECONDS));
        assertInstanceOf(PlcConnectionException.class, failed.getCause());
        assertFalse(container.isLeased(), "nobody holds a lease, the container must not stay leased");

        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(fourth.connection, next.getDelegate().get());
        assertEquals(1, fourth.subscriptions.get());
        next.close();
    }

    @Test
    void aConnectionWithoutEventsIsNotWatched() throws Exception {
        PlcConnection plain = mock(PlcConnection.class);
        when(plain.isConnected()).thenReturn(true);
        ConnectionContainer plainContainer = new ConnectionContainer("test:tcp://localhost", () -> plain,
            scheduler, 60_000, 0, 10_000, 5_000, 60_000, 0);
        try {
            PlcConnection lease = plainContainer.lease().get(5, TimeUnit.SECONDS);
            lease.close();
            assertSame(plain, plainContainer.getConnection());
        } finally {
            plainContainer.close();
        }
        verify(plain).close();
    }

    @Test
    void aConnectionThatRefusesTheListenerIsStillHandedOut() throws Exception {
        FakeConnection refusing = new FakeConnection();
        doThrow(new IllegalStateException("no listeners")).when(refusing.connection).addEventListener(any());
        connects.add(refusing);

        LeasedPlcConnection lease = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(refusing.connection, lease.getDelegate().get());
        lease.close();
        container.close();
        verify(refusing.connection, never()).removeEventListener(any());
    }

    @Test
    void aLeaseGivenBackInvalidDuringTheReconnectKeepsTheReplacement() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        java.util.concurrent.CountDownLatch connecting = new java.util.concurrent.CountDownLatch(1);
        java.util.concurrent.CountDownLatch releaseConnect = new java.util.concurrent.CountDownLatch(1);
        ConnectionContainer blocking = new ConnectionContainer("test:tcp://localhost", () -> {
            if (connectCount.incrementAndGet() == 1) {
                return first.connection;
            }
            connecting.countDown();
            try {
                releaseConnect.await();
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            return second.connection;
        }, scheduler, 60_000, 0, 10_000, 5_000, 60_000, 0, scheduler);
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) blocking.lease().get(5, TimeUnit.SECONDS);
            subscribe(lease);
            // An operation fails on the connection, then the driver reports the loss.
            first.failPings();
            assertThrows(Exception.class, () -> lease.ping().get(5, TimeUnit.SECONDS));
            first.fire(ConnectionStateChangeType.CONNECTION_LOST);
            // The reconnect holds the container lock and waits in connect; the lessee gives the lease back.
            assertTrue(connecting.await(10, TimeUnit.SECONDS));
            Thread closer = new Thread(lease::close);
            closer.start();
            org.awaitility.Awaitility.await().atMost(10, TimeUnit.SECONDS).until(lease::isReturned);
            releaseConnect.countDown();
            closer.join(10_000);
            drainScheduler();

            // The lease failed on the lost connection, not on its replacement: the replacement stays.
            assertFalse(closer.isAlive());
            assertSame(second.connection, blocking.getConnection());
            verify(second.connection, never()).close();
            assertEquals(1, second.subscriptions.get());
            assertEquals(2, connectCount.get());
        } finally {
            releaseConnect.countDown();
            blocking.close();
        }
    }

    @Test
    void anIdleConnectionWithNothingToRestoreIsOnlyDropped() throws Exception {
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        container.lease().get(5, TimeUnit.SECONDS).close();

        first.fire(ConnectionStateChangeType.CONNECTION_LOST);
        drainScheduler();
        assertTrue(container.isClosed());
        verify(first.connection).close();
        assertTrue(first.listeners.isEmpty());
        assertEquals(1, connectCount.get());

        LeasedPlcConnection next = (LeasedPlcConnection) container.lease().get(5, TimeUnit.SECONDS);
        assertSame(second.connection, next.getDelegate().get());
        next.close();
    }

    @Test
    void aConnectionReplacedAfterAFailedValidationIsNoLongerWatched() throws Exception {
        ConnectionContainer alwaysValidate = new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            return ((FakeConnection) connects.poll()).connection;
        }, scheduler, 60_000, 0, 10_000, 5_000, 0, 0, scheduler);
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        try {
            alwaysValidate.lease().get(5, TimeUnit.SECONDS).close();
            assertEquals(1, first.listeners.size());
            first.failPings();
            LeasedPlcConnection next = (LeasedPlcConnection) alwaysValidate.lease().get(5, TimeUnit.SECONDS);
            assertSame(second.connection, next.getDelegate().get());
            assertTrue(first.listeners.isEmpty());
            assertEquals(1, second.listeners.size());
            next.close();
        } finally {
            alwaysValidate.close();
        }
    }

    @Test
    void theCacheHandlesALossOnItsOwnThreadNotOnTheTimeoutScheduler() throws Exception {
        ConnectionContainer defaults = new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            return ((FakeConnection) connects.poll()).connection;
        }, scheduler, 60_000, 0, 10_000, 5_000, 60_000, 0);
        FakeConnection first = new FakeConnection();
        FakeConnection second = new FakeConnection();
        connects.add(first);
        connects.add(second);
        try {
            LeasedPlcConnection lease = (LeasedPlcConnection) defaults.lease().get(5, TimeUnit.SECONDS);
            subscribe(lease);
            first.fire(ConnectionStateChangeType.CONNECTION_LOST);
            org.awaitility.Awaitility.await().atMost(10, TimeUnit.SECONDS)
                .until(() -> lease.getDelegate().get() == second.connection);
            assertEquals(List.of("cache-reconnect-test:tcp://localhost"), second.subscribingThreads);
            lease.close();
        } finally {
            defaults.close();
        }
    }

    // ----------------------------------------------------------------------------------------------

    /** Subscribes one change-of-state tag through the lease, the way an application does. */
    static PlcSubscriptionResponse subscribe(LeasedPlcConnection lease) throws Exception {
        return subscribe(lease, "tag1");
    }

    /** Subscribes the given change-of-state tags in one request through the lease. */
    static PlcSubscriptionResponse subscribe(LeasedPlcConnection lease, String... tagNames) throws Exception {
        PlcSubscriptionRequest.Builder builder = lease.subscriptionRequestBuilder().setConsumer(event -> { });
        for (String tagName : tagNames) {
            builder.addChangeOfStateTagAddress(tagName, "address-" + tagName);
        }
        return builder.build().execute().get(5, TimeUnit.SECONDS);
    }

    /** Unsubscribes the given handles through the lease. */
    static void unsubscribe(LeasedPlcConnection lease, PlcSubscriptionHandle... handles) throws Exception {
        lease.unsubscriptionRequestBuilder()
            .addHandles(List.of(handles))
            .build()
            .execute()
            .get(5, TimeUnit.SECONDS);
    }

    /**
     * A container whose idle timeout is 0 ms: it is queued on the single scheduler thread as soon as a lease is
     * given back, so {@link #drainScheduler()} waits for it.
     */
    ConnectionContainer zeroIdleContainer() {
        return new ConnectionContainer("test:tcp://localhost", () -> {
            connectCount.incrementAndGet();
            return ((FakeConnection) connects.poll()).connection;
        }, scheduler, 0, 0, 10_000, 5_000, 60_000, 0, scheduler);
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
        final List<String> subscribingThreads = new CopyOnWriteArrayList<>();
        // The tags of each subscription made on this connection, in order.
        final List<List<String>> subscribedTags = new CopyOnWriteArrayList<>();
        // The response of each subscription made on this connection, in order.
        final List<PlcSubscriptionResponse> responses = new CopyOnWriteArrayList<>();

        FakeConnection() {
            when(connection.isConnected()).thenReturn(true);
            doReturn(CompletableFuture.completedFuture(mock(PlcPingResponse.class))).when(connection).ping();
            doAnswer(inv -> listeners.add(inv.getArgument(0))).when(connection).addEventListener(any());
            doAnswer(inv -> listeners.remove(inv.getArgument(0))).when(connection).removeEventListener(any());
            when(connection.subscriptionRequestBuilder()).thenAnswer(inv -> newSubscriptionBuilder());
            when(connection.unsubscriptionRequestBuilder()).thenAnswer(inv -> newUnsubscriptionBuilder());
        }

        private PlcUnsubscriptionRequest.Builder newUnsubscriptionBuilder() {
            List<PlcSubscriptionHandle> handles = new CopyOnWriteArrayList<>();
            PlcUnsubscriptionRequest request = mock(PlcUnsubscriptionRequest.class);
            when(request.getSubscriptionHandles()).thenAnswer(inv -> List.copyOf(handles));
            doReturn(CompletableFuture.completedFuture(mock(PlcUnsubscriptionResponse.class))).when(request).execute();
            PlcUnsubscriptionRequest.Builder builder = mock(PlcUnsubscriptionRequest.Builder.class, RETURNS_SELF);
            doAnswer(inv -> {
                handles.addAll(inv.getArgument(0));
                return builder;
            }).when(builder).addHandles(anyCollection());
            when(builder.build()).thenReturn(request);
            return builder;
        }

        /** The real handle of {@code tagName} in the {@code index}-th subscription made on this connection. */
        PlcSubscriptionHandle subscribedHandle(int index, String tagName) {
            return responses.get(index).getSubscriptionHandle(tagName);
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

        /** A builder that subscribes the change-of-state tags added to it, one handle per tag. */
        private PlcSubscriptionRequest.Builder newSubscriptionBuilder() {
            List<String> names = new CopyOnWriteArrayList<>();
            PlcSubscriptionRequest.Builder builder = mock(PlcSubscriptionRequest.Builder.class, RETURNS_SELF);
            doAnswer(inv -> {
                names.add(inv.getArgument(0));
                return builder;
            }).when(builder).addChangeOfStateTagAddress(anyString(), anyString());
            doAnswer(inv -> {
                names.add(inv.getArgument(0));
                return builder;
            }).when(builder).addChangeOfStateTag(anyString(), any(PlcTag.class));
            when(builder.build()).thenAnswer(inv -> newSubscriptionRequest(List.copyOf(names)));
            return builder;
        }

        private PlcSubscriptionRequest newSubscriptionRequest(List<String> names) {
            PlcSubscriptionResponse response = mock(PlcSubscriptionResponse.class);
            PlcSubscriptionRequest request = mock(PlcSubscriptionRequest.class);
            List<PlcSubscriptionHandle> handles = new java.util.ArrayList<>();
            for (String name : names) {
                PlcSubscriptionTag tag = mock(PlcSubscriptionTag.class);
                when(tag.getPlcSubscriptionType()).thenReturn(PlcSubscriptionType.CHANGE_OF_STATE);
                when(tag.getTag()).thenReturn(mock(PlcTag.class));
                when(tag.getDuration()).thenReturn(Optional.empty());
                when(request.getTag(name)).thenReturn(tag);
                PlcSubscriptionHandle handle = mock(PlcSubscriptionHandle.class);
                when(response.getSubscriptionHandle(name)).thenReturn(handle);
                handles.add(handle);
            }
            when(response.getTagNames()).thenReturn(List.copyOf(names));
            when(response.getSubscriptionHandles()).thenReturn(List.copyOf(handles));
            when(request.getTagNames()).thenReturn(new LinkedHashSet<>(names));
            doAnswer(inv -> {
                subscriptions.incrementAndGet();
                subscribedTags.add(names);
                responses.add(response);
                subscribingThreads.add(Thread.currentThread().getName());
                return CompletableFuture.completedFuture(response);
            }).when(request).execute();
            return request;
        }
    }
}
