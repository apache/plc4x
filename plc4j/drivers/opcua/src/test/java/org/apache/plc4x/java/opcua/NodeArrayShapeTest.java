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
package org.apache.plc4x.java.opcua;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import org.apache.plc4x.java.api.model.ArrayInfo;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.DataValue;
import org.apache.plc4x.java.opcua.readwrite.ReadRequest;
import org.apache.plc4x.java.opcua.readwrite.ReadResponse;
import org.apache.plc4x.java.opcua.readwrite.Variant;
import org.apache.plc4x.java.opcua.readwrite.VariantInt32;
import org.apache.plc4x.java.opcua.readwrite.VariantUInt32;
import org.apache.plc4x.java.opcua.tag.OpcuaTag;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * The array shape of a node comes from its ValueRank and ArrayDimensions attributes, both read
 * from the server. One entry is built per dimension, so the number of dimensions is bounded rather
 * than taken as it comes; a node beyond the bound gets no resolved attributes.
 */
class NodeArrayShapeTest {

    private static final OpcuaTag NODE = OpcuaTag.of("ns=2;s=Array");

    private OpcuaConnection connection;
    private Conversation conversation;

    @BeforeEach
    void setUp() throws Exception {
        connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        conversation = mock(Conversation.class);
        Field field = OpcuaConnection.class.getDeclaredField("conversation");
        field.setAccessible(true);
        field.set(connection, conversation);
    }

    /**
     * A ValueRank without ArrayDimensions used to build that many entries, up to 2^31 of them. The
     * node now gets no resolved attributes, and nothing is cached for it.
     */
    @Test
    void aValueRankAboveTheMaximumIsRefused() throws Exception {
        answerAttributes(List.of(attributes(100_000, null)));

        assertNull(connection.resolveNodeAttributes(NODE).get());
        assertEquals(0, connection.nodeTypeCacheSize(), "nothing is cached for the node");
    }

    @Test
    void moreArrayDimensionsThanTheMaximumAreRefused() throws Exception {
        answerAttributes(List.of(attributes(1, Collections.nCopies(OpcuaConnection.MAX_ARRAY_DIMENSIONS + 1, 2L))));

        assertNull(connection.resolveNodeAttributes(NODE).get());
    }

    /** A UInt32 dimension beyond what an int holds used to wrap around to a negative bound. */
    @Test
    void aDimensionLargerThanAnArrayCanHoldIsRefused() throws Exception {
        answerAttributes(List.of(attributes(1, List.of(0xFFFF_FFFFL))));

        assertNull(connection.resolveNodeAttributes(NODE).get());
    }

    /** One node refused in a batched read leaves the other nodes of the batch their attributes. */
    @Test
    void aRefusedNodeLeavesTheOthersInTheSameReadTheirAttributes() throws Exception {
        answerAttributes(List.of(attributes(100_000, null), attributes(1, List.of(4L))));

        Map<String, OpcuaConnection.NodeAttributes> resolved =
            connection.readNodeAttributes(List.of("ns=2;s=Bad", "ns=2;s=Good")).get();

        assertEquals(Set.of("ns=2;s=Good"), resolved.keySet());
        assertEquals(3, resolved.get("ns=2;s=Good").arrayInfo().getFirst().getUpperBound());
        assertEquals(1, connection.nodeTypeCacheSize());
    }

    @Test
    void theMaximumNumberOfDimensionsIsAccepted() throws Exception {
        answerAttributes(List.of(attributes(OpcuaConnection.MAX_ARRAY_DIMENSIONS, null)));

        List<ArrayInfo> arrayInfo = connection.resolveNodeAttributes(NODE).get().arrayInfo();

        assertEquals(OpcuaConnection.MAX_ARRAY_DIMENSIONS, arrayInfo.size());
    }

    @Test
    void knownDimensionsGiveTheirBounds() throws Exception {
        answerAttributes(List.of(attributes(2, List.of(3L, 0L))));

        List<ArrayInfo> arrayInfo = connection.resolveNodeAttributes(NODE).get().arrayInfo();

        assertEquals(2, arrayInfo.size());
        assertEquals(2, arrayInfo.get(0).getUpperBound());
        assertEquals(-1, arrayInfo.get(1).getUpperBound(), "0 is an unknown size");
    }

    @Test
    void aScalarHasNoArrayShape() throws Exception {
        answerAttributes(List.of(attributes(-1, null)));

        assertTrue(connection.resolveNodeAttributes(NODE).get().arrayInfo().isEmpty());
    }

    /** Answers the attribute read with the given attributes, node by node. */
    private void answerAttributes(List<List<DataValue>> nodes) {
        List<DataValue> results = new ArrayList<>();
        nodes.forEach(results::addAll);
        when(conversation.submit(any(ReadRequest.class), eq(ReadResponse.class)))
            .thenReturn(CompletableFuture.completedFuture(new ReadResponse(null, results, List.of())));
    }

    /** The four attributes of one node with the given ValueRank and ArrayDimensions (null: not set). */
    private static List<DataValue> attributes(int valueRank, List<Long> arrayDimensions) {
        return List.of(
            value(null),
            value(new VariantInt32(false, false, null, null, null, List.of(valueRank))),
            value(arrayDimensions == null ? null
                : new VariantUInt32(true, false, null, null, arrayDimensions.size(), arrayDimensions)),
            value(null));
    }

    private static DataValue value(Variant variant) {
        return new DataValue(false, false, false, false, false, variant != null, variant,
            null, null, null, null, null);
    }
}
