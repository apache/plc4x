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

import org.apache.plc4x.plugins.codegenerator.language.mspec.parser.NamedInputStream;
import org.apache.plc4x.plugins.codegenerator.language.mspec.protocol.ProtocolHelpers;
import org.apache.plc4x.plugins.codegenerator.protocol.Protocol;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.io.InputStream;
import java.util.ServiceLoader;

/**
 * Finds the options specification of a protocol for a language output.
 *
 * <p>{@code plc4x-maven-plugin} hands a language output the protocol's name, not the protocol. It loads both
 * through one class loader over the module's dependencies, so the language output finds the same {@link Protocol}
 * by name through its own class loader and asks it for the file, the way the plugin asks it for the mspec. That
 * keeps the plugin unchanged.</p>
 */
public final class OptionsSpecs {

    private OptionsSpecs() {
    }

    /**
     * Loads and checks the options specification of a protocol.
     *
     * <p>A protocol can be registered in several versions under one name (UMAS: {@code v0} and {@code v1}); the
     * options describe the driver, not one version of the mspec, so exactly one of them carries the file, and that
     * one is used.</p>
     *
     * @param protocolName the name the protocol registers ({@link Protocol#getName()})
     * @param classLoader  the class loader the protocols are found through
     * @return the checked specification
     * @throws GenerationException when no such protocol is found, none or more than one of the protocols of that
     *                             name has an options file, or the file has problems
     */
    public static OptionsSpec load(String protocolName, ClassLoader classLoader) throws GenerationException {
        boolean found = false;
        ProtocolHelpers carrier = null;
        String carrierSource = null;
        for (Protocol protocol : ServiceLoader.load(Protocol.class, classLoader)) {
            if (!protocol.getName().equalsIgnoreCase(protocolName)) {
                continue;
            }
            found = true;
            if (!(protocol instanceof ProtocolHelpers helpers)) {
                continue;
            }
            // Only looked at here, and closed at once, so nothing stays open whatever the loop runs into later.
            String sourceName = sourceOf(helpers, protocolName);
            if (sourceName == null) {
                continue;
            }
            if (carrier != null) {
                throw new GenerationException("Protocol '" + protocolName + "' has more than one options file ("
                    + carrierSource + ", " + sourceName + "); one of its versions carries it");
            }
            carrier = helpers;
            carrierSource = sourceName;
        }
        if (!found) {
            throw new GenerationException("No protocol named '" + protocolName + "' is on the class path");
        }
        if (carrier == null) {
            throw new GenerationException(
                "Protocol '" + protocolName + "' has no options file (protocols/<name>/" + protocolName + ".options)");
        }
        InputStream optionsStream = carrier.getOptionsStream().orElseThrow(() -> new GenerationException(
            "Protocol '" + protocolName + "' has no options file (protocols/<name>/" + protocolName + ".options)"));
        String sourceName = (optionsStream instanceof NamedInputStream named) ? named.getName() : protocolName + ".options";
        try (InputStream stream = optionsStream) {
            return new OptionsParser().parse(stream, sourceName);
        } catch (OptionsSpecException e) {
            throw new GenerationException(e.getMessage(), e);
        } catch (IOException | UncheckedIOException e) {
            throw new GenerationException("Error reading " + sourceName, e);
        }
    }

    /**
     * @return the name of the protocol's options file, or {@code null} when it has none
     */
    private static String sourceOf(ProtocolHelpers helpers, String protocolName) {
        InputStream stream = helpers.getOptionsStream().orElse(null);
        if (stream == null) {
            return null;
        }
        String sourceName = (stream instanceof NamedInputStream named) ? named.getName() : protocolName + ".options";
        closeQuietly(stream);
        return sourceName;
    }

    private static void closeQuietly(InputStream stream) {
        try {
            stream.close();
        } catch (IOException ignored) {
            // Only opened to find out it is there.
        }
    }

}
