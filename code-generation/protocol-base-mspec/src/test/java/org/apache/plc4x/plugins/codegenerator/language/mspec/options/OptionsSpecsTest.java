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
package org.apache.plc4x.plugins.codegenerator.language.mspec.options;

import org.apache.plc4x.plugins.codegenerator.language.mspec.protocol.ProtocolHelpers;
import org.apache.plc4x.plugins.codegenerator.protocol.Protocol;
import org.apache.plc4x.plugins.codegenerator.protocol.TypeContext;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Optional;

import static org.assertj.core.api.Assertions.assertThat;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * How {@link OptionsSpecs#load} finds the options file of a protocol, also of one registered in several versions
 * under one name (the test resources protocols/versioned/v1/versioned.options and the two files of
 * protocols/twice).
 */
class OptionsSpecsTest {

    @TempDir
    Path services;

    @Test
    void theVersionThatCarriesTheFileIsUsedWhateverTheOrder() throws Exception {
        // v0 is registered first and has no options file, as with UMAS.
        OptionsSpec spec = OptionsSpecs.load("versioned", protocols(VersionedV0.class, VersionedV1.class));
        assertThat(spec.sourceName()).isEqualTo("/protocols/versioned/v1/versioned.options");
        assertThat(spec.driver("versioned")).isPresent();

        assertThat(OptionsSpecs.load("versioned", protocols(VersionedV1.class, VersionedV0.class)).sourceName())
            .isEqualTo("/protocols/versioned/v1/versioned.options");
    }

    @Test
    void aProtocolWithoutAnOptionsFileIsRefused() throws Exception {
        ClassLoader classLoader = protocols(VersionedV0.class);
        GenerationException e = assertThrows(GenerationException.class,
            () -> OptionsSpecs.load("versioned", classLoader));
        assertThat(e.getMessage()).contains("has no options file");
    }

    @Test
    void twoVersionsWithAnOptionsFileAreRefused() throws Exception {
        ClassLoader classLoader = protocols(TwiceV0.class, TwiceV1.class);
        GenerationException e = assertThrows(GenerationException.class,
            () -> OptionsSpecs.load("twice", classLoader));
        assertThat(e.getMessage())
            .contains("more than one options file")
            .contains("/protocols/twice/v0/twice.options")
            .contains("/protocols/twice/v1/twice.options");
    }

    @Test
    void anUnknownProtocolIsRefused() throws Exception {
        ClassLoader classLoader = protocols(VersionedV1.class);
        GenerationException e = assertThrows(GenerationException.class,
            () -> OptionsSpecs.load("unknown", classLoader));
        assertThat(e.getMessage()).contains("No protocol named 'unknown'");
    }

    /**
     * A class loader that registers exactly the given protocols, in this order, and finds everything else (the
     * protocol classes and the options files) through the test class path.
     */
    private ClassLoader protocols(Class<?>... protocolClasses) throws IOException {
        Path serviceFile = services.resolve("META-INF/services/" + Protocol.class.getName());
        Files.createDirectories(serviceFile.getParent());
        StringBuilder content = new StringBuilder();
        for (Class<?> protocolClass : protocolClasses) {
            content.append(protocolClass.getName()).append('\n');
        }
        Files.writeString(serviceFile, content);
        return new URLClassLoader(new URL[]{services.toUri().toURL()}, getClass().getClassLoader());
    }

    abstract static class TestProtocol implements ProtocolHelpers {
        private final String name;
        private final String version;

        TestProtocol(String name, String version) {
            this.name = name;
            this.version = version;
        }

        @Override
        public String getName() {
            return name;
        }

        @Override
        public Optional<String> getVersion() {
            return Optional.of(version);
        }

        @Override
        public TypeContext getTypeContext() {
            throw new UnsupportedOperationException("only the options file is read");
        }
    }

    public static class VersionedV0 extends TestProtocol {
        public VersionedV0() {
            super("versioned", "0");
        }
    }

    public static class VersionedV1 extends TestProtocol {
        public VersionedV1() {
            super("versioned", "1");
        }
    }

    public static class TwiceV0 extends TestProtocol {
        public TwiceV0() {
            super("twice", "0");
        }
    }

    public static class TwiceV1 extends TestProtocol {
        public TwiceV1() {
            super("twice", "1");
        }
    }
}
