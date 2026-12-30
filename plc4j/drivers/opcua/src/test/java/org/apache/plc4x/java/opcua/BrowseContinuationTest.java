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

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import java.lang.reflect.Field;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.function.IntFunction;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.context.Conversation;
import org.apache.plc4x.java.opcua.readwrite.BrowseNextRequest;
import org.apache.plc4x.java.opcua.readwrite.BrowseNextResponse;
import org.apache.plc4x.java.opcua.readwrite.BrowseRequest;
import org.apache.plc4x.java.opcua.readwrite.BrowseResponse;
import org.apache.plc4x.java.opcua.readwrite.BrowseResult;
import org.apache.plc4x.java.opcua.readwrite.NodeId;
import org.apache.plc4x.java.opcua.readwrite.NodeIdTwoByte;
import org.apache.plc4x.java.opcua.readwrite.PascalByteString;
import org.apache.plc4x.java.opcua.readwrite.ReferenceDescription;
import org.apache.plc4x.java.opcua.readwrite.StatusCode;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

/**
 * The references of a node come in batches, each with a continuation point for the next. A batch
 * that brings no references makes no progress, and a server that keeps answering with such batches
 * would keep the browse going forever.
 */
class BrowseContinuationTest {

    private static final NodeId NODE = new NodeId(new NodeIdTwoByte((short) 85));
    /** Where the fake server stops on its own; far beyond what the driver may follow. */
    private static final int SERVER_GIVES_UP_AFTER = 100;

    private OpcuaConnection connection;
    private Conversation conversation;
    private final List<BrowseNextRequest> browseNextRequests = new ArrayList<>();

    @BeforeEach
    void setUp() throws Exception {
        connection = new OpcuaConnection(new OpcuaConfiguration(), null, mock(AuditLog.class));
        conversation = mock(Conversation.class);
        Field field = OpcuaConnection.class.getDeclaredField("conversation");
        field.setAccessible(true);
        field.set(connection, conversation);
    }

    /** Every batch empty, every batch with a fresh continuation point. */
    @Test
    void stopsFollowingContinuationPointsThatBringNoReferences() throws Exception {
        answer(round -> round < SERVER_GIVES_UP_AFTER
            ? result(continuationPoint(round + 1)) : result(null, reference()));

        List<ReferenceDescription> references = connection.browseReferences(NODE, null, new ArrayList<>()).get();

        assertTrue(references.isEmpty());
        List<BrowseNextRequest> followed = browseNextRequests.stream()
            .filter(request -> !request.getReleaseContinuationPoints()).toList();
        assertEquals(OpcuaConnection.MAX_EMPTY_BROWSE_BATCHES, followed.size() + 1,
            "the Browse and the BrowseNext requests count, each came back empty");
        BrowseNextRequest release = browseNextRequests.getLast();
        assertTrue(release.getReleaseContinuationPoints(), "the last continuation point is released");
        assertArrayEquals(continuationPoint(OpcuaConnection.MAX_EMPTY_BROWSE_BATCHES).getStringValue(),
            release.getContinuationPoints().getFirst().getStringValue());
    }

    /** Empty batches, one fewer in a row than the limit, among batches with references are followed. */
    @Test
    void followsEmptyBatchesBetweenBatchesWithReferences() throws Exception {
        int lastEmpty = OpcuaConnection.MAX_EMPTY_BROWSE_BATCHES - 1;
        answer(round -> {
            if (round == 0) {
                return result(continuationPoint(1), reference());
            } else if (round <= lastEmpty) {
                return result(continuationPoint(round + 1));
            } else if (round == lastEmpty + 1) {
                return result(continuationPoint(round + 1), reference(), reference());
            }
            return result(null, reference());
        });

        List<ReferenceDescription> references = connection.browseReferences(NODE, null, new ArrayList<>()).get();

        assertEquals(4, references.size());
        assertTrue(browseNextRequests.stream().noneMatch(BrowseNextRequest::getReleaseContinuationPoints),
            "the server ended the browse itself, nothing to release");
    }

    /** Stopping at browse-max-references-per-node releases the continuation point as well. */
    @Test
    void releasesTheContinuationPointWhenTheReferenceLimitStopsTheBrowse() throws Exception {
        connection = new OpcuaConnection(configurationWithReferenceLimit(2), null, mock(AuditLog.class));
        Field field = OpcuaConnection.class.getDeclaredField("conversation");
        field.setAccessible(true);
        field.set(connection, conversation);
        answer(round -> result(continuationPoint(round + 1), reference()));

        List<ReferenceDescription> references = connection.browseReferences(NODE, null, new ArrayList<>()).get();

        assertEquals(2, references.size());
        assertTrue(browseNextRequests.getLast().getReleaseContinuationPoints());
    }

    private static OpcuaConfiguration configurationWithReferenceLimit(int limit) {
        OpcuaConfiguration configuration = new OpcuaConfiguration();
        configuration.setBrowseMaxReferencesPerNode(limit);
        return configuration;
    }

    /** Answers round 0 (the Browse) and every following BrowseNext with what {@code results} says. */
    private void answer(IntFunction<BrowseResult> results) {
        when(conversation.submit(any(BrowseRequest.class), eq(BrowseResponse.class))).thenAnswer(invocation ->
            CompletableFuture.completedFuture(new BrowseResponse(null, List.of(results.apply(0)), List.of())));
        when(conversation.submit(any(BrowseNextRequest.class), eq(BrowseNextResponse.class))).thenAnswer(invocation -> {
            BrowseNextRequest request = invocation.getArgument(0);
            browseNextRequests.add(request);
            if (request.getReleaseContinuationPoints()) {
                return CompletableFuture.completedFuture(new BrowseNextResponse(null, List.of(), List.of()));
            }
            int round = (int) browseNextRequests.stream().filter(r -> !r.getReleaseContinuationPoints()).count();
            return CompletableFuture.completedFuture(new BrowseNextResponse(null, List.of(results.apply(round)), List.of()));
        });
    }

    private static BrowseResult result(PascalByteString continuationPoint, ReferenceDescription... references) {
        return new BrowseResult(new StatusCode(0L),
            continuationPoint != null ? continuationPoint : new PascalByteString(-1, new byte[0]),
            List.of(references));
    }

    private static PascalByteString continuationPoint(int number) {
        byte[] bytes = ("cp-" + number).getBytes(StandardCharsets.US_ASCII);
        return new PascalByteString(bytes.length, bytes);
    }

    private static ReferenceDescription reference() {
        return new ReferenceDescription(null, true, null, null, null, null, null);
    }
}
