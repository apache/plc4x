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
package org.apache.plc4x.java.umas;

import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.buffers.api.Message;
import org.apache.plc4x.java.umas.configuration.UmasConfiguration;
import org.apache.plc4x.java.umas.readwrite.UmasDatatypeReference;
import org.apache.plc4x.java.umas.readwrite.UmasPDUItem;
import org.apache.plc4x.java.umas.readwrite.UmasPDUReadDatatypeNamesResponse;
import org.apache.plc4x.java.umas.readwrite.UmasPDUReadUmasUDTDefinitionResponse;
import org.apache.plc4x.java.umas.readwrite.UmasPDUReadUnlocatedVariableNamesRequest;
import org.apache.plc4x.java.umas.readwrite.UmasPDUReadUnlocatedVariableNamesResponse;
import org.apache.plc4x.java.umas.readwrite.UmasPDUReadUnlocatedVariableResponse;
import org.apache.plc4x.java.umas.readwrite.UmasUDTDefinition;
import org.apache.plc4x.java.umas.readwrite.UmasUnlocatedVariableReference;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The data dictionary download asks the device for one type definition per type its datatype
 * dictionary declares, and keeps what comes back: the device decides how much that is unless the
 * download bounds it.
 */
class UmasDataDictionaryDownloadTest {

    private static final WithOption[] LITTLE_ENDIAN_OPTIONS = {
        WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"),
        WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
        WithOption.WithSignedIntegerEncoding("twos-complement"),
        WithOption.WithFloatEncoding("IEEE754"),
        WithOption.WithStringEncoding("UTF8")
    };

    /** Plays a device whose dictionary declares the given number of struct types. */
    private static final class FakeDevice extends UmasConnection {
        volatile int declaredTypes;
        volatile int membersPerType;
        volatile String symbolName = "sym";
        volatile boolean failTypeDefinitions;
        final AtomicInteger datatypeRequests = new AtomicInteger();
        final AtomicInteger typeDefinitionRequests = new AtomicInteger();
        final AtomicInteger symbolTableRequests = new AtomicInteger();

        FakeDevice(int declaredTypes, int membersPerType) {
            super(new UmasConfiguration(), null, null);
            this.declaredTypes = declaredTypes;
            this.membersPerType = membersPerType;
        }

        @Override
        CompletableFuture<UmasPDUItem> sendRequest(UmasPDUItem item, String stepName) {
            try {
                UmasPDUReadUnlocatedVariableNamesRequest request = (UmasPDUReadUnlocatedVariableNamesRequest) item;
                Message block;
                if (request.getRecordType() == 0xDD03) {
                    datatypeRequests.incrementAndGet();
                    List<UmasDatatypeReference> types = new ArrayList<>();
                    for (int i = 0; i < declaredTypes; i++) {
                        types.add(new UmasDatatypeReference(4, 0, (short) 1, (short) 0, "T" + i));
                    }
                    block = new UmasPDUReadDatatypeNamesResponse((short) 0, 0, (short) 0, types.size(), types);
                } else if (request.getBlockNo() == 0xFFFF) {
                    symbolTableRequests.incrementAndGet();
                    List<UmasUnlocatedVariableReference> symbols = List.of(
                        new UmasUnlocatedVariableReference(0x1A, 1, 0L, (short) 0, (short) 0, symbolName));
                    block = new UmasPDUReadUnlocatedVariableNamesResponse((short) 0, 0, 0, symbols.size(), symbols);
                } else {
                    typeDefinitionRequests.incrementAndGet();
                    if (failTypeDefinitions) {
                        return CompletableFuture.failedFuture(new IllegalStateException("no answer"));
                    }
                    List<UmasUDTDefinition> members = new ArrayList<>();
                    for (int i = 0; i < membersPerType; i++) {
                        members.add(new UmasUDTDefinition(0x0A, i * 2, 0, 0, "m" + i));
                    }
                    block = new UmasPDUReadUmasUDTDefinitionResponse((short) 0, 0L, members.size(), members);
                }
                return CompletableFuture.completedFuture(new UmasPDUReadUnlocatedVariableResponse((short) 0, bytes(block)));
            } catch (Exception e) {
                return CompletableFuture.failedFuture(e);
            }
        }

        private static byte[] bytes(Message message) throws Exception {
            WriteBufferByteBased writeBuffer = new WriteBufferByteBased(new byte[message.getLengthInBytes()],
                LITTLE_ENDIAN_OPTIONS);
            message.serialize(writeBuffer);
            return writeBuffer.getBytes();
        }
    }

    @Test
    void aDownloadRequestsNoMoreTypeDefinitionsThanItsLimit() throws Exception {
        FakeDevice device = new FakeDevice(10, 2);
        device.dictionaryLimits = new UmasConnection.DictionaryLimits(3, 1 << 20, 1000);

        device.loadDataDictionary();

        assertEquals(3, device.typeDefinitionRequests.get(), "three type definitions requested, not ten");
        assertEquals(3, device.resolvedCustomTypeCount());
        assertEquals(1, device.symbolTableRequests.get(), "the symbol table is still loaded");
    }

    @Test
    void aDownloadKeepsNoMoreMembersThanItsLimit() throws Exception {
        FakeDevice device = new FakeDevice(10, 3);
        device.dictionaryLimits = new UmasConnection.DictionaryLimits(100, 1 << 20, 5);

        device.loadDataDictionary();

        assertEquals(1, device.resolvedCustomTypeCount(), "the second type's members would pass five");
        assertEquals(2, device.typeDefinitionRequests.get(), "and nothing is requested after it");
        assertEquals(1, device.symbolTableRequests.get());
    }

    @Test
    void aDownloadKeepsNoMoreBytesThanItsLimit() throws Exception {
        FakeDevice device = new FakeDevice(10, 3);
        int definitionBytes = new UmasPDUReadUmasUDTDefinitionResponse((short) 0, 0L, 3, List.of(
            new UmasUDTDefinition(0x0A, 0, 0, 0, "m0"), new UmasUDTDefinition(0x0A, 2, 0, 0, "m1"),
            new UmasUDTDefinition(0x0A, 4, 0, 0, "m2"))).getLengthInBytes();
        // Room for one definition and a half.
        device.dictionaryLimits = new UmasConnection.DictionaryLimits(100, definitionBytes * 3 / 2, 1000);

        device.loadDataDictionary();

        assertEquals(1, device.resolvedCustomTypeCount());
        assertEquals(1, device.symbolTableRequests.get());
    }

    @Test
    void aNewDownloadReplacesTheTypesOfTheLastOne() throws Exception {
        FakeDevice device = new FakeDevice(5, 1);
        device.loadDataDictionary();
        assertEquals(5, device.resolvedCustomTypeCount());

        device.declaredTypes = 2;
        device.loadDataDictionary();

        assertEquals(2, device.resolvedCustomTypeCount());
    }

    @Test
    void aBrowseFindingADictionaryDoesNotDownloadItAgain() throws Exception {
        FakeDevice device = new FakeDevice(2, 1);

        device.ensureDataDictionary();
        device.ensureDataDictionary();

        assertEquals(1, device.datatypeRequests.get());
    }

    @Test
    void aDownloadStopsResolvingTypesAtItsDeadline() throws Exception {
        FakeDevice device = new FakeDevice(10, 1);
        device.dictionaryDownloadTimeoutMs = 0;

        device.loadDataDictionary();

        assertEquals(0, device.typeDefinitionRequests.get());
        assertTrue(device.knowsSymbol("sym"), "the symbol table is still loaded");
    }

    @Test
    void aNewDownloadReplacesTheSymbolsOfTheLastOne() throws Exception {
        FakeDevice device = new FakeDevice(1, 1);
        device.loadDataDictionary();
        assertTrue(device.knowsSymbol("sym"));

        device.symbolName = "other";
        device.loadDataDictionary();

        assertTrue(device.knowsSymbol("other"));
        assertFalse(device.knowsSymbol("sym"), "the symbol of the earlier dictionary is gone");
    }

    /**
     * A download that fails part way has forgotten the earlier dictionary, so the next browse must
     * download it again rather than take the symbols left over for a dictionary.
     */
    @Test
    void aFailedDownloadIsTriedAgain() throws Exception {
        FakeDevice device = new FakeDevice(1, 1);
        device.loadDataDictionary();

        device.failTypeDefinitions = true;
        assertThrows(Exception.class, device::loadDataDictionary);
        device.failTypeDefinitions = false;
        device.ensureDataDictionary();

        assertEquals(3, device.datatypeRequests.get(), "the browse downloaded it again");
        assertTrue(device.knowsSymbol("sym"));
    }
}
