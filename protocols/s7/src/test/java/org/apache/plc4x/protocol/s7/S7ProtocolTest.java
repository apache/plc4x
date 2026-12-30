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
package org.apache.plc4x.protocol.s7;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpecs;
import org.apache.plc4x.plugins.codegenerator.protocol.TypeContext;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

class S7ProtocolTest {

    @Test
    void getTypeContext() throws Exception {
        TypeContext typeContext = new S7Protocol().getTypeContext();
        assertNotNull(typeContext);
        assertNotNull(typeContext.getUnresolvedTypeReferences());
        assertSame(0, typeContext.getUnresolvedTypeReferences().size());
    }

    // The options file is found and read the way the generators find it: through the protocol.
    @Test
    void getOptionsSpec() throws Exception {
        OptionsSpec spec = OptionsSpecs.load("s7", getClass().getClassLoader());
        assertEquals(List.of("plc4j", "plc4go", "plc4net", "plc4c"), spec.languages());
        OptionsSpec.Driver s7 = spec.driver("s7").orElseThrow();
        assertEquals("cotp", s7.defaultTransportIn("plc4j"));
        assertEquals("tcp", s7.defaultTransportIn("plc4go"));
        assertEquals("cotp", s7.defaultTransportIn("plc4net"));
        assertEquals("tcp", s7.defaultTransportIn("plc4c"));
        assertTrue(s7.optionsIn("plc4c").isEmpty());
    }

}
