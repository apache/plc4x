<!--
  Licensed to the Apache Software Foundation (ASF) under one
  or more contributor license agreements.  See the NOTICE file
  distributed with this work for additional information
  regarding copyright ownership.  The ASF licenses this file
  to you under the Apache License, Version 2.0 (the
  "License"); you may not use this file except in compliance
  with the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing,
  software distributed under the License is distributed on an
  "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
  KIND, either express or implied.  See the License for the
  specific language governing permissions and limitations
  under the License.
  -->

# Connection Cache

In contrast to typical database-connections, plc-connections have numerous disadvantages:

1. The number of connections a PLC is able to accept might be very limited.
2. Connecting can require a number of round-trips and a lot of data being transmitted.

If multiple places in the application want to access a PLC, the option of `every part opens its own connection` will quickly drain the resources of the PLC. Opening and closing the connections in order to reduce this, will waste a lot of resources.

Therefore, it's the goal of the connection-cache to allow gaining access to a PLC the usual way, however as soon as a client is finished with its work, it doesn't close the connection, but gives it back to the cache for the next client to be able to use the same connection without having to re-connect.

The `PlcConnectionCache` implements the `PlcConnectionManager` interface, which extends the `PlcConnectionFactory` interface the `PlcDriverManager` implements, so it can generally be used instead of the un-cached version. It does not create connections itself: it is built with a `PlcConnectionFactory` (usually the driver manager) that it delegates the actual connecting to.

For how to configure and use it, see the [Connection Cache page on the website](https://plc4x.apache.org/plc4x/latest/users/tools/connection-cache.html). This document describes how it works inside.

## Architecture

The `PlcConnectionCache` contains a map of `ConnectionContainer` objects.
Each of these generally have a reference to a real `PlcConnection` as well as all properties for managing it's state.

In general there are just three properties:

- A reference to the connection this container handles
- A reference to the current connection-lease (`null`, if the `ConnectionContainer` is idle)
- A queue where all further lease-requests are lined up

Whenever a `PlcConnection` is required, instead of returning a real `PlcConnection`, the `PlcConnectionCache` returns a `LeasedPlcConnection`. 

This object is a volatile container for a `PlcConnection`, allowing the container to invalidate the `PlcConnection`. 

Whenever a `PlcConnectionCache`'s `getConnection` method is used, it returns a new instance of such a container. Whenever the client calls `close` on this connection, it is however not really closed, but the reference to the real connection is cleared, hereby rendering the connection-lease useless and the connection is returned to the `ConnectionContainer`. Also, if the client holds on to the connection-lease for longer than the `maxLeaseTime` the container invalidates the connection-lease. 

If a `PlcConnectionCache` is used to get a connection that is currently being used, instead of returning a reference to it, a Future is generated and added to a queue. As soon as the connection is released, the container checks if there are any requests waiting.
If there are it takes the oldest request and completes that future with a new lease.

Before handing out a connection that has been sitting idle for longer than the `idlePingThreshold`, the container validates it with a `ping()`. If that fails, the connection is closed and a new one is established, transparently to the client asking for the lease.

## Timeouts

Every timeout is driven by a `ScheduledExecutorService` the cache owns (or one supplied through the builder), rather than by threads of its own:

- **idle timeout** - a container whose connection has not been leased for `maxIdleTime` closes it; the container stays in the cache and the next lease connects again. A connection with recorded subscriptions is not idle: they deliver events without a lease, so the timeout leaves it open. Unsubscribing takes a lease, and returning that lease starts the idle time again. The cache cannot tell whether a subscriber is still there, so a client that goes away without unsubscribing keeps the connection open until the cache is closed or the connection is evicted with `removeCachedConnection()`. Event listeners alone do not keep a connection open.
- **lease timeout** - a lease not returned within `maxLeaseTime` is invalidated, which is what keeps a client that forgot to `close()` from holding a connection forever.
- **wait timeout** - each queued lease-request carries its own scheduled task, so a waiter that is never served gives up after `maxWaitTime` and its caller gets a `PlcConnectionException`. A caller that stops waiting on its own (interrupted, or its bound of `maxWaitTime` plus a second passed before the scheduler got to the wait timeout) cancels its request, so the connection is not handed to it later; if it was handed over in that moment, the lease is returned at once.

Two further bounds protect the container's lock from a wedged socket, because connect and close are executed while holding it (except where a lease may still use the connection: closing the container and replacing a connection reported lost close it after releasing the lock, because the driver calls the client's listeners from `close()` and a listener may give its lease back, which takes the lease's lock and then the container's):

- `connectBounded()` runs the connect on a separate thread and gives up after `maxWaitTime`; a connection that arrives after the caller gave up is closed rather than leaked.
- `closeBounded()` does the same for closing, abandoning a close that exceeds `closeTimeout` to a background daemon thread so the cache can carry on. Both bounds can be disabled by configuring the respective timeout as `0`.

## Surviving a reconnect

Subscriptions and event listeners belong to a connection, so recreating one underneath a client would silently lose them. Each `ConnectionContainer` therefore owns a `ConnectionStateTracker`, and the `LeasedPlcConnection` wraps the subscription and unsubscription request builders to report what the client registers.

Every connection the container establishes goes through `establish()`, which asks the tracker to restore that state on the new connection - after a failed validation ping, after the previous connection was invalidated or closed by the idle timeout, and after a connection loss. Each subscription is held as a `SubscriptionRecord`, which keeps both the handle the client originally received and the handle currently valid for each tag, so a client still holding a pre-reconnect handle can be mapped onto the new one (for example to unsubscribe). Unsubscribing some of a subscription's tags removes just those from its record: the others are still restored, and the record goes when its last tag is unsubscribed.

On a connection that supports events the container registers a `ConnectionStateListener`. A `CONNECTION_LOST` only hands `onConnectionLost` to its own daemon thread, so the driver thread reporting it never waits and a reconnect never holds up the timeout scheduler (whose wait timeouts must fire on time). That task takes the container lock, ignores the report unless it names the connection the container still holds (so a repeated report or one for an already replaced connection reconnects nothing) and drops the connection; it closes it after releasing the lock (see above), takes the lock again and - unless a lease or a return connected meanwhile, or the container is idle with nothing to restore - establishes a new one and, if a lease is out, swaps the lease's delegate with a compare-and-set (no lease lock, keeping the lease -> container lock order). A failure on the replaced connection does not invalidate the lease's new one: the lease remembers which connection failed, not just that something failed, and the container keeps its connection when a lease comes back invalid for a connection it no longer holds. If the client unsubscribes while the restore is making that subscription again, the restore takes it back on the new connection. A failed reconnect leaves the container without a connection; the next lease connects and restores, there is no background retry.

## Shutting down

The cache holds the connections it hands out, so it has to be closed. `close()` shuts the scheduler down first - so no timeout task can fire into a half-torn-down cache - then closes every container and empties the map. A closed cache rejects further `getConnection()` calls with a `PlcConnectionCacheClosedException`, and closing it again does nothing.

Single connections can be evicted without closing the cache using `removeCachedConnection(connectionString)`, which force-closes the connection even if it is currently leased. A container closed this way (or by closing the cache) refuses callers still waiting for a lease and any later lease with a `PlcConnectionException`, hands a lease given back to it to nobody and never connects again; a `getConnection()` that picked up the container just before it was evicted fails rather than opening a connection nobody would close.
