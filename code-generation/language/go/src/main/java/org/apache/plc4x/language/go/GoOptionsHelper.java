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
package org.apache.plc4x.language.go;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Transport;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Type;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.StringJoiner;

/**
 * What the Go options template needs from a protocol's options specification: Go types, literals and the
 * parsing statement of every option. What the Go output cannot express (one enum with two sets of values) is
 * refused in the constructor, so the generation fails rather than producing code that behaves differently.
 */
public class GoOptionsHelper {

    public static final String LANGUAGE = "plc4go";

    /**
     * The driver option that tells a plc4go transport its default port, by transport code.
     */
    private static final Map<String, String> DEFAULT_PORT_OPTIONS = Map.of(
        "tcp", "defaultTcpPort",
        "udp", "defaultUdpPort");

    private final OptionsSpec spec;
    private final String protocolName;

    public GoOptionsHelper(OptionsSpec spec, String protocolName) throws GenerationException {
        this.spec = spec;
        this.protocolName = protocolName;
        if (!spec.languages().contains(LANGUAGE)) {
            throw new GenerationException(spec.sourceName() + " does not list " + LANGUAGE + " in its 'languages'");
        }
        Map<String, List<String>> enumValues = new LinkedHashMap<>();
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            for (Option option : driver.optionsIn(LANGUAGE)) {
                check(option, enumValues);
            }
            for (Transport transport : driver.transportsIn(LANGUAGE)) {
                if (transport.port() != null && !DEFAULT_PORT_OPTIONS.containsKey(transport.code())) {
                    throw new GenerationException(spec.sourceName() + ": the Go output does not know how to give the "
                        + transport.code() + " transport of " + driver.code() + " a default port");
                }
            }
        }
    }

    private void check(Option option, Map<String, List<String>> enumValues) throws GenerationException {
        if (option.type() == Type.ENUM) {
            // The enum is generated here, once per name, so every option that uses it has to agree on its values.
            List<String> known = enumValues.putIfAbsent(option.enumName(), option.valuesIn(LANGUAGE));
            if (known != null && !known.equals(option.valuesIn(LANGUAGE))) {
                throw new GenerationException(spec.sourceName() + ": option '" + option.name() + "' gives "
                    + option.enumName() + " other values in " + LANGUAGE + " than an option before it");
            }
        }
    }

    /**
     * The format of the {@code String()} of a driver's options: every option plc4go reads, a secret one without
     * its value.
     */
    public String stringFormat(Driver driver) {
        StringJoiner fields = new StringJoiner(", ", typeName(driver) + "{", "}");
        for (Option option : optionsIn(driver)) {
            fields.add(fieldName(option) + ": " + (option.secret() ? "<redacted>" : "%v"));
        }
        return fields.toString();
    }

    /**
     * The arguments of {@link #stringFormat(Driver)}.
     */
    public List<String> stringArguments(Driver driver) {
        return optionsIn(driver).stream().filter(option -> !option.secret())
            .map(option -> "o." + fieldName(option)).toList();
    }

    public String getPackageName() {
        return protocolName.replace("-", "").replace("_", "").toLowerCase(Locale.ROOT);
    }

    public String getFileName() {
        return getPackageName() + "_options.go";
    }

    public String getSourceName() {
        String name = spec.sourceName();
        return name.substring(name.lastIndexOf('/') + 1);
    }

    public List<Driver> getDrivers() {
        return spec.driversIn(LANGUAGE);
    }

    public boolean isNeedsTime() {
        return spec.driversIn(LANGUAGE).stream().flatMap(driver -> driver.optionsIn(LANGUAGE).stream())
            .anyMatch(option -> option.type() == Type.DURATION);
    }

    public boolean isNeedsErrors() {
        return spec.driversIn(LANGUAGE).stream().flatMap(driver -> driver.optionsIn(LANGUAGE).stream())
            .anyMatch(Option::required);
    }

    public String typeName(Driver driver) {
        return driver.camelName() + "Options";
    }

    public List<Option> optionsIn(Driver driver) {
        return driver.optionsIn(LANGUAGE);
    }

    public String fieldName(Option option) {
        return option.upperIdentifier();
    }

    public String goType(Option option) {
        return switch (option.type()) {
            case BOOLEAN -> "bool";
            case STRING, FILE -> "string";
            case DOUBLE -> "float64";
            case ENUM -> option.enumName();
            case DURATION -> "time.Duration";
            case INT, LONG -> isUnsigned(option) ? unsignedType(option.maximum())
                : (option.type() == Type.LONG ? "int64" : "int32");
        };
    }

    private static boolean isUnsigned(Option option) {
        return option.minimum() >= 0;
    }

    private static String unsignedType(long maximum) {
        if (maximum <= 0xFF) {
            return "uint8";
        }
        if (maximum <= 0xFFFF) {
            return "uint16";
        }
        if (maximum <= 0xFFFF_FFFFL) {
            return "uint32";
        }
        return "uint64";
    }

    /**
     * The Go literal of the option's default, or {@code null} when it has none (the field keeps its zero value).
     */
    public String defaultLiteral(Option option) {
        String value = option.defaultValueIn(LANGUAGE);
        if (value == null) {
            return null;
        }
        return switch (option.type()) {
            case BOOLEAN -> value.toLowerCase(Locale.ROOT);
            case STRING, FILE -> quote(value);
            case ENUM -> enumConstant(option.enumName(), value);
            case DURATION -> value + " * time.Millisecond";
            default -> value;
        };
    }

    /**
     * The statements that read the option into {@code result}, indented for the body of the parse function.
     */
    public String parseStatements(Driver driver, Option option) {
        String name = quote(option.name());
        String fail = "return " + typeName(driver) + "{}, err";
        String field = "result." + fieldName(option);
        StringBuilder code = new StringBuilder();
        code.append("\tif value := reader.Get(").append(name).append("); value != \"\" {\n");
        switch (option.type()) {
            case BOOLEAN -> code
                .append("\t\tparsed, err := spiOptions.ParseBoolean(").append(name).append(", value)\n")
                .append("\t\tif err != nil {\n\t\t\t").append(fail).append("\n\t\t}\n")
                .append("\t\t").append(field).append(" = parsed\n");
            case STRING, FILE -> {
                if (option.valuesIn(LANGUAGE).isEmpty()) {
                    code.append("\t\t").append(field).append(" = value\n");
                } else {
                    code.append("\t\tparsed, err := spiOptions.ParseChoice(").append(name).append(", value");
                    for (String value : option.valuesIn(LANGUAGE)) {
                        code.append(", ").append(quote(value));
                    }
                    code.append(")\n")
                        .append("\t\tif err != nil {\n\t\t\t").append(fail).append("\n\t\t}\n")
                        .append("\t\t").append(field).append(" = parsed\n");
                }
            }
            case DOUBLE -> code
                .append("\t\tparsed, err := spiOptions.ParseDouble(").append(name).append(", value)\n")
                .append("\t\tif err != nil {\n\t\t\t").append(fail).append("\n\t\t}\n")
                .append("\t\t").append(field).append(" = parsed\n");
            case ENUM -> {
                code.append("\t\tparsed, err := spiOptions.ParseEnum(").append(name).append(", value");
                for (String value : option.valuesIn(LANGUAGE)) {
                    code.append(", ").append(quote(value));
                }
                code.append(")\n")
                    .append("\t\tif err != nil {\n\t\t\t").append(fail).append("\n\t\t}\n")
                    .append("\t\t").append(field).append(" = ").append(option.enumName()).append("(parsed)\n");
            }
            case INT, LONG, DURATION -> {
                if (isUnsigned(option)) {
                    code.append("\t\tparsed, err := spiOptions.ParseUnsigned(").append(name).append(", value, ")
                        .append(option.minimum()).append(", ").append(option.maximum()).append(")\n");
                } else {
                    code.append("\t\tparsed, err := spiOptions.ParseSigned(").append(name).append(", value, ")
                        .append(option.minimum()).append(", ").append(option.maximum()).append(")\n");
                }
                code.append("\t\tif err != nil {\n\t\t\t").append(fail).append("\n\t\t}\n");
                if (option.type() == Type.DURATION) {
                    code.append("\t\t").append(field).append(" = time.Duration(parsed) * time.Millisecond\n");
                } else {
                    code.append("\t\t").append(field).append(" = ").append(goType(option)).append("(parsed)\n");
                }
            }
        }
        code.append("\t}");
        if (option.required()) {
            code.append(" else {\n\t\treturn ").append(typeName(driver)).append("{}, errors.New(")
                .append(quote(option.name() + " is required")).append(")\n\t}");
        }
        return code.toString();
    }

    /**
     * The comment lines of an option's field: its name, its description and, for an {@code in} deviation, how
     * plc4go behaves.
     */
    public List<String> comment(Option option) {
        List<String> lines = new ArrayList<>();
        lines.add(fieldName(option) + " is " + option.name() + ".");
        for (String line : option.doc()) {
            if (!line.isBlank()) {
                lines.add(line.strip());
            }
        }
        option.deviationIn(LANGUAGE).ifPresent(deviation -> lines.add("plc4go: " + deviation.reason() + "."));
        return lines;
    }

    /**
     * The enum types the options use, each with its values.
     */
    public Map<String, List<String>> getEnums() {
        Map<String, List<String>> enums = new LinkedHashMap<>();
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            for (Option option : driver.optionsIn(LANGUAGE)) {
                if (option.type() == Type.ENUM) {
                    enums.putIfAbsent(option.enumName(), option.valuesIn(LANGUAGE));
                }
            }
        }
        return enums;
    }

    public String enumConstant(String enumName, String value) {
        return enumName + "_" + value;
    }

    /**
     * The transport options that give the driver's transports their default ports.
     */
    public Map<String, String> defaultPortOptions(Driver driver) {
        Map<String, String> options = new LinkedHashMap<>();
        for (Transport transport : driver.transportsIn(LANGUAGE)) {
            if (transport.port() != null) {
                options.put(DEFAULT_PORT_OPTIONS.get(transport.code()), String.valueOf(transport.port()));
            }
        }
        return options;
    }

    /**
     * The fields of the {@code spiOptions.Declaration} of an option.
     */
    public String declaration(Option option) {
        StringBuilder code = new StringBuilder("Name: ").append(quote(option.name()))
            .append(", Type: ").append(quote(option.type().keyword()));
        // The default plc4go uses; for an option plc4go does not read, the shared one.
        String defaultValue = option.isIn(LANGUAGE) ? option.defaultValueIn(LANGUAGE) : option.defaultValue();
        if (defaultValue != null) {
            code.append(", Default: ").append(quote(defaultValue));
        }
        if (option.required()) {
            code.append(", Required: true");
        }
        if (option.secret()) {
            code.append(", Secret: true");
        }
        option.notInReason(LANGUAGE).ifPresent(reason -> code.append(", NotHere: ").append(quote(reason)));
        return code.toString();
    }

    public String quote(String text) {
        StringBuilder quoted = new StringBuilder("\"");
        for (char character : text.toCharArray()) {
            switch (character) {
                case '"' -> quoted.append("\\\"");
                case '\\' -> quoted.append("\\\\");
                case '\n' -> quoted.append("\\n");
                case '\t' -> quoted.append("\\t");
                default -> quoted.append(character);
            }
        }
        return quoted.append('"').toString();
    }
}
