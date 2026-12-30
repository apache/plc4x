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
package org.apache.plc4x.java.opcua;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.verifyNoInteractions;

import java.lang.reflect.Field;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.api.listener.ConnectionStateListener;
import org.apache.plc4x.java.api.model.PlcConnectionStateChangedEvent;
import org.apache.plc4x.java.api.types.ConnectionStateChangeType;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.protocol.OpcuaSubscriptionHandle;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * GH-1031: when the transport of an OPC UA connection goes away, its subscriptions go with it. The
 * listeners added with addEventListener learn it, so that an application can connect and subscribe
 * again, and the subscriptions stop sending publish requests into the dead connection.
 */
class OpcuaConnectionLostTest {

    private OpcuaConnection connection;
    private OpcuaSubscriptionHandle subscription;
    private final List<PlcConnectionStateChangedEvent> events = new CopyOnWriteArrayList<>();

    @BeforeEach
    void setUp() throws Exception {
        connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        connection.addEventListener((ConnectionStateListener) events::add);
        subscription = mock(OpcuaSubscriptionHandle.class);
        subscriptions().put(1L, subscription);
    }

    @Test
    void losingTheTransportStopsTheSubscriptionsAndTellsTheListeners() throws Exception {
        setConnected(true);

        connection.onTransportDisconnected(new PlcRuntimeException("link down"));

        assertEquals(1, events.size());
        assertEquals(ConnectionStateChangeType.CONNECTION_LOST, events.getFirst().getChangeType());
        assertEquals("link down", events.getFirst().getDetails());
        verify(subscription).onConnectionLost();
        assertTrue(subscriptions().isEmpty());
        assertFalse(connection.isConnected());
    }

    @Test
    void aTransportClosedByCloseIsNoLoss() throws Exception {
        setConnected(false);

        connection.onTransportDisconnected(null);

        assertTrue(events.isEmpty());
        verifyNoInteractions(subscription);
    }

    private void setConnected(boolean connected) throws Exception {
        Field field = OpcuaConnection.class.getDeclaredField("connected");
        field.setAccessible(true);
        field.setBoolean(connection, connected);
    }

    @SuppressWarnings("unchecked")
    private Map<Long, OpcuaSubscriptionHandle> subscriptions() throws Exception {
        Field field = OpcuaConnection.class.getDeclaredField("subscriptions");
        field.setAccessible(true);
        return (Map<Long, OpcuaSubscriptionHandle>) field.get(connection);
    }
}
