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
package org.apache.plc4x.java.profinet;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.profinet.device.MessageWrapper;
import org.apache.plc4x.java.profinet.device.ProfinetDevice;
import org.apache.plc4x.java.profinet.gsdml.ProfinetISO15745Profile;
import org.apache.plc4x.java.spi.drivers.messages.DefaultPlcDiscoveryItem;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Objects;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.Mockito.mock;

/**
 * A device description that cannot be used is found while a discovery response is handled, on the capture
 * thread, which only logs it. The connect has to fail with that error, not with a discovery timeout.
 */
class ProfinetConnectionConfigurationErrorTest {

    private static String fixture() throws IOException {
        try (InputStream in = Objects.requireNonNull(
            ProfinetConnectionConfigurationErrorTest.class.getClassLoader().getResourceAsStream("gsdml.xml"))) {
            return new String(in.readAllBytes(), StandardCharsets.ISO_8859_1);
        }
    }

    private static ProfinetDevice device(String gsdml) {
        return new ProfinetDevice(mock(MessageWrapper.class), "test-device", "PLC4X_1",
            "PLC4X_DUMMY_MODULE", (vendorId, deviceId) -> {
            try {
                return ProfinetISO15745Profile.parse(new ByteArrayInputStream(gsdml.getBytes(StandardCharsets.ISO_8859_1)));
            } catch (IOException e) {
                throw new IllegalStateException(e);
            }
        });
    }

    private static DefaultPlcDiscoveryItem dcpResponse() {
        return new DefaultPlcDiscoveryItem(ProfinetDriver.DRIVER_CODE, "raw-socket", "192.168.0.10",
            Map.of("vendorId", "0xCAFE", "deviceId", "0x0001", "packetType", "dcp"), "test-device",
            Collections.emptyMap());
    }

    @Test
    void anUnsupportedModuleFailsTheConnectWithItsMessage() throws IOException {
        String fixture = fixture();
        String gsdml = fixture.replaceFirst(
            "(?s)(<ModuleItem ID=\"PLC4X_DUMMY_MODULE\".*?)<VirtualSubmoduleList>.*?</VirtualSubmoduleList>",
            "$1<UseableSubmodules><SubmoduleItemRef SubmoduleItemTarget=\"S1\" AllowedInSubslots=\"1\"/></UseableSubmodules>");
        assertNotEquals(fixture, gsdml, "fixture was not modified");

        ProfinetDevice device = device(gsdml);
        // Thrown onto the capture thread, which only logs it
        assertThrows(RuntimeException.class, () -> device.handle(dcpResponse()));

        PlcConnectionException thrown = assertThrows(PlcConnectionException.class,
            () -> ProfinetConnection.failOnConfigurationError(List.of(device)));
        assertEquals("GSDML module 'PLC4X_DUMMY_MODULE' declares its submodules through UseableSubmodules, which is not supported yet",
            thrown.getMessage());
    }

    @Test
    void aUsableDescriptionDoesNotFailTheConnect() throws IOException {
        ProfinetDevice device = device(fixture());
        assertDoesNotThrow(() -> device.handle(dcpResponse()));

        assertNull(device.getConfigurationError());
        assertDoesNotThrow(() -> ProfinetConnection.failOnConfigurationError(List.of(device)));
    }
}
