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
package org.apache.plc4x.java.profinet.config;

import ch.qos.logback.classic.Level;
import ch.qos.logback.classic.Logger;
import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.core.read.ListAppender;
import org.apache.plc4x.java.profinet.gsdml.ProfinetISO15745Profile;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ProfinetConfigurationTest {

    private final Logger logger = (Logger) LoggerFactory.getLogger(ProfinetConfiguration.class);
    private final ListAppender<ILoggingEvent> logged = new ListAppender<>();

    @BeforeEach
    void captureLog() {
        logged.start();
        logger.addAppender(logged);
    }

    @AfterEach
    void releaseLog() {
        logger.detachAppender(logged);
    }

    /**
     * The test device description (0xCAFE/0x0001) with content of newer GSDML versions that the model
     * does not map: {@code Subordinate} on a DataItem and a {@code Channel} in an Input.
     */
    private static void writeNewerGsdml(Path file) throws IOException {
        String gsdml;
        try (InputStream in = ProfinetConfigurationTest.class.getResourceAsStream("/gsdml.xml")) {
            gsdml = new String(in.readAllBytes(), StandardCharsets.UTF_8);
        }
        String newer = gsdml
            .replaceFirst("<DataItem ", "<DataItem Subordinate=\"true\" ")
            .replaceFirst("</Input>", "<Channel Number=\"1\"><Data BitOffset=\"0\" BitLength=\"8\"/></Channel></Input>");
        assertTrue(newer.contains("Subordinate=") && newer.contains("<Channel "), "fixture was not modified");
        Files.writeString(file, newer);
    }

    private List<String> warnings() {
        return logged.list.stream()
            .filter(event -> event.getLevel() == Level.WARN)
            .map(ILoggingEvent::getFormattedMessage)
            .toList();
    }

    private static ProfinetISO15745Profile find(Path dir) {
        ProfinetConfiguration configuration = new ProfinetConfiguration();
        configuration.gsdDirectory = dir.toString();
        return configuration.getGsdProfile(0xCAFE, 0x0001);
    }

    @Test
    void gsdmlWithContentOfNewerVersionsIsFound(@TempDir Path dir) throws IOException {
        writeNewerGsdml(dir.resolve("GSDML-newer.xml"));

        assertNotNull(find(dir));
        assertEquals(List.of(), warnings());
    }

    @Test
    void unreadableGsdmlIsSkippedWithAWarning(@TempDir Path dir) throws IOException {
        Files.writeString(dir.resolve("GSDML-broken.xml"), "<ISO15745Profile>");

        assertNull(find(dir));
        assertEquals(1, warnings().size());
        assertTrue(warnings().get(0).contains("GSDML-broken.xml"), warnings().get(0));
    }

    @Test
    void otherFilesAreSkippedWithoutAWarning(@TempDir Path dir) throws IOException {
        Files.writeString(dir.resolve("GSDML-icon.bmp"), "BM");

        assertNull(find(dir));
        assertEquals(List.of(), warnings());
    }
}
