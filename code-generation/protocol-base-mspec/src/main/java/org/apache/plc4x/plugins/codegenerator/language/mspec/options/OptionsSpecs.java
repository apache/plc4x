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
     * @param protocolName the name the protocol registers ({@link Protocol#getName()})
     * @param classLoader  the class loader the protocols are found through
     * @return the checked specification
     * @throws GenerationException when no such protocol is found, it has no options file, or the file has problems
     */
    public static OptionsSpec load(String protocolName, ClassLoader classLoader) throws GenerationException {
        for (Protocol protocol : ServiceLoader.load(Protocol.class, classLoader)) {
            if (!protocol.getName().equalsIgnoreCase(protocolName)) {
                continue;
            }
            if (!(protocol instanceof ProtocolHelpers helpers)) {
                throw new GenerationException("Protocol '" + protocolName + "' cannot provide an options file");
            }
            InputStream stream = helpers.getOptionsStream().orElseThrow(() -> new GenerationException(
                "Protocol '" + protocolName + "' has no options file (protocols/<name>/" + protocolName + ".options)"));
            String sourceName = (stream instanceof NamedInputStream named) ? named.getName() : protocolName + ".options";
            try (stream) {
                return new OptionsParser().parse(stream, sourceName);
            } catch (OptionsSpecException e) {
                throw new GenerationException(e.getMessage(), e);
            } catch (IOException | UncheckedIOException e) {
                throw new GenerationException("Error reading " + sourceName, e);
            }
        }
        throw new GenerationException("No protocol named '" + protocolName + "' is on the class path");
    }

}
