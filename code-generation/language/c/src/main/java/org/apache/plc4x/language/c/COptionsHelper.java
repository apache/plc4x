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
package org.apache.plc4x.language.c;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Deviation;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Transport;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * What the C options template needs from a protocol's options specification. PLC4C drivers read no
 * connection-string options yet (the system passes none to a driver's configure function), so the C output has
 * only what a PLC4C driver has: its protocol code, default transport and the default ports of its transports, and
 * the declared defaults of the options, which a driver uses for a setting it has but cannot take from a connection
 * string. An option a PLC4C driver would have to read is refused: it has to be declared {@code not-in plc4c} with
 * the reason, so the header never claims more than the driver does.
 */
public class COptionsHelper {

    public static final String LANGUAGE = "plc4c";

    private final OptionsSpec spec;
    private final String protocolName;

    public COptionsHelper(OptionsSpec spec, String protocolName) throws GenerationException {
        this.spec = spec;
        this.protocolName = protocolName;
        if (!spec.languages().contains(LANGUAGE)) {
            throw new GenerationException(spec.sourceName() + " does not list " + LANGUAGE + " in its 'languages'");
        }
        List<String> problems = new ArrayList<>();
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            for (Option option : driver.optionsIn(LANGUAGE)) {
                problems.add("option '" + option.name() + "' of " + driver.code() + " is not declared 'not-in "
                    + LANGUAGE + "', but the C output cannot read options yet");
            }
        }
        if (!problems.isEmpty()) {
            throw new GenerationException(spec.sourceName() + ": " + String.join("; ", problems));
        }
    }

    /**
     * The header, relative to the output directory: beside the protocol's generated read-write headers
     * ({@code <protocol>/include/}).
     */
    public String getFileName() {
        return String.join("", protocolName.split("-")) + "/include/" + getBaseName() + ".h";
    }

    private String getBaseName() {
        return protocolName.replace("-", "_").toLowerCase(Locale.ROOT) + "_options";
    }

    public String getGuard() {
        return "PLC4C_" + getBaseName().toUpperCase(Locale.ROOT) + "_H_";
    }

    /**
     * The prefix of every macro of the header.
     */
    public String getPrefix() {
        return "PLC4C_" + getBaseName().toUpperCase(Locale.ROOT);
    }

    public String getSourceName() {
        String name = spec.sourceName();
        return name.substring(name.lastIndexOf('/') + 1);
    }

    public String getSha256() {
        return spec.sha256();
    }

    public List<Driver> getDrivers() {
        return spec.driversIn(LANGUAGE);
    }

    /**
     * The macro name part of a driver code or a transport code: upper case, with '_' for '-'.
     */
    public String macroName(String code) {
        return code.replace('-', '_').toUpperCase(Locale.ROOT);
    }

    public List<Transport> transportsIn(Driver driver) {
        return driver.transportsIn(LANGUAGE);
    }

    /**
     * The default port of a transport, 0 when it has none (what a PLC4C driver's {@code default_port} means by 0).
     */
    public int portOf(Transport transport) {
        return transport.port() == null ? 0 : transport.port();
    }

    /**
     * The default port of a driver's default transport, 0 when it has none.
     */
    public int defaultPortOf(Driver driver) {
        String defaultTransport = driver.defaultTransportIn(LANGUAGE);
        if (defaultTransport == null) {
            return 0;
        }
        return driver.transportsIn(LANGUAGE).stream()
            .filter(transport -> transport.code().equals(defaultTransport))
            .findFirst().map(this::portOf).orElse(0);
    }

    /**
     * The options of a driver whose default the header carries: every option with a default that is not declared
     * {@code only} for other languages (such an option does not exist outside those). PLC4C reads none of them, so
     * a driver that has the setting uses the declared default; an {@code in} deviation cannot name PLC4C, which
     * declares every option {@code not-in plc4c}, so the shared default is the one.
     */
    public List<Option> defaultedOptions(Driver driver) {
        return driver.options().stream()
            .filter(option -> option.defaultValue() != null)
            .filter(option -> option.deviations().stream()
                .noneMatch(deviation -> deviation.kind() == Deviation.Kind.ONLY))
            .toList();
    }

    /**
     * The macro name part of an option: upper case, with '_' for '-' and '.' ({@code cotp.local-rack} is
     * {@code COTP_LOCAL_RACK}). Two options of a driver cannot get one macro: the parser already refuses two
     * whose words are the same.
     */
    public String optionMacroName(Option option) {
        return option.name().replace('-', '_').replace('.', '_').toUpperCase(Locale.ROOT);
    }

    /**
     * The default of an option as a C literal: a number as written (a duration in milliseconds; a negative one in
     * parentheses), a boolean as
     * {@code true} or {@code false} ({@code stdbool.h}), a text or an enum value as a string literal, written as a
     * connection string writes it.
     */
    public String defaultLiteral(Option option) {
        String value = option.defaultValue();
        return switch (option.type()) {
            // A sign is parenthesized, so the macro stays one operand wherever it is used.
            case INT, LONG, DURATION, DOUBLE -> value.startsWith("-") ? "(" + value + ")" : value;
            case BOOLEAN -> value.toLowerCase(Locale.ROOT);
            default -> quote(value);
        };
    }

    /**
     * Whether a default of the header is a boolean, so the header needs {@code stdbool.h}.
     */
    public boolean isNeedsStdbool() {
        return getDrivers().stream().flatMap(driver -> defaultedOptions(driver).stream())
            .anyMatch(option -> option.type() == OptionsSpec.Type.BOOLEAN);
    }

    /**
     * What a driver of the specification does not have in PLC4C, with the reason: its transports, then its options.
     */
    public Map<String, String> notHere(Driver driver) {
        Map<String, String> notHere = new LinkedHashMap<>();
        for (Transport transport : driver.transports()) {
            transport.notInReason(LANGUAGE).ifPresent(reason -> notHere.put("transport " + transport.code(), reason));
        }
        for (Option option : driver.options()) {
            option.notInReason(LANGUAGE).ifPresent(reason -> notHere.put("option " + option.name(), reason));
        }
        return notHere;
    }

    /**
     * The drivers of the specification PLC4C does not have, with the reason.
     */
    public Map<String, String> getDriversNotHere() {
        Map<String, String> drivers = new LinkedHashMap<>();
        for (Driver driver : spec.drivers()) {
            driver.notInReason(LANGUAGE).ifPresent(reason -> drivers.put(driver.code(), reason));
        }
        return drivers;
    }

    /**
     * A C string literal.
     */
    public String quote(String text) {
        StringBuilder quoted = new StringBuilder("\"");
        for (char character : text.toCharArray()) {
            switch (character) {
                case '"' -> quoted.append("\\\"");
                case '\\' -> quoted.append("\\\\");
                default -> {
                    if (character < 0x20 || character == 0x7F) {
                        quoted.append(String.format("\\%03o", (int) character));
                    } else {
                        quoted.append(character);
                    }
                }
            }
        }
        return quoted.append('"').toString();
    }

    /**
     * Text for a block comment: on one line, and without the sequence that would end the comment.
     */
    public String comment(String text) {
        return text.replaceAll("[\\r\\n\\u0085\\u2028\\u2029]+", " ").replace("*/", "* /");
    }

}
