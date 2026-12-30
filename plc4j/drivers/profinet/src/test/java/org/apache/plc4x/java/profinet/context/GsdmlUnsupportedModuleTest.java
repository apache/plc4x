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
package org.apache.plc4x.java.profinet.context;

import org.apache.plc4x.java.api.exceptions.PlcConnectionException;
import org.apache.plc4x.java.profinet.gsdml.ProfinetISO15745Profile;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Objects;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * Configuring a module whose submodules the driver cannot map yet is a connection error that names the
 * module, not a NullPointerException.
 */
class GsdmlUnsupportedModuleTest {

    private static ProfinetDeviceContext contextFor(String gsdml) throws Exception {
        ProfinetDeviceContext context = new ProfinetDeviceContext();
        context.setDeviceAccess("PLC4X_1");
        context.setSubModules("PLC4X_DUMMY_MODULE");
        context.setGsdFile(ProfinetISO15745Profile.parse(new ByteArrayInputStream(gsdml.getBytes(StandardCharsets.ISO_8859_1))));
        return context;
    }

    private static String fixture() throws IOException {
        try (InputStream in = Objects.requireNonNull(
            GsdmlUnsupportedModuleTest.class.getClassLoader().getResourceAsStream("gsdml.xml"))) {
            return new String(in.readAllBytes(), StandardCharsets.ISO_8859_1);
        }
    }

    @Test
    void moduleWithVirtualSubmodulesIsConfigured() {
        assertDoesNotThrow(() -> contextFor(fixture()));
    }

    /**
     * The fixture's module with its VirtualSubmoduleList swapped for UseableSubmodules (real submodules), the
     * way most modules of modular devices (e.g. WAGO 750/753) declare them.
     */
    @Test
    void moduleWithUseableSubmodulesIsAConnectionError() throws IOException {
        String fixture = fixture();
        String gsdml = fixture.replaceFirst(
            "(?s)(<ModuleItem ID=\"PLC4X_DUMMY_MODULE\".*?)<VirtualSubmoduleList>.*?</VirtualSubmoduleList>",
            "$1<UseableSubmodules><SubmoduleItemRef SubmoduleItemTarget=\"S1\" AllowedInSubslots=\"1\"/></UseableSubmodules>");
        assertNotEquals(fixture, gsdml, "fixture was not modified");

        PlcConnectionException thrown = assertThrows(PlcConnectionException.class, () -> contextFor(gsdml));
        assertEquals("GSDML module 'PLC4X_DUMMY_MODULE' declares its submodules through UseableSubmodules, which is not supported yet",
            thrown.getMessage());
    }
}
