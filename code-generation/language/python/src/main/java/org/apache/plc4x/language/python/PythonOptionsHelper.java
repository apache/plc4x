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
package org.apache.plc4x.language.python;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Transport;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Type;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/**
 * What the Python options template needs from a protocol's options specification: Python names, literals and
 * the parsing statements of every option. What the Python output cannot express (a field name Python reserves,
 * one enum with two sets of values) is refused in the constructor, so the generation fails rather than producing
 * code that does not load or behaves differently.
 */
public class PythonOptionsHelper {

    public static final String LANGUAGE = "plc4py";

    /**
     * Python's keywords and soft keywords, and the names the generated class gives its own methods: none of them
     * can be the field of an option.
     */
    private static final Set<String> RESERVED = Set.of(
        "False", "None", "True", "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del",
        "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda",
        "nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield", "match", "case",
        "type", "parse");

    private final OptionsSpec spec;
    private final String protocolName;

    public PythonOptionsHelper(OptionsSpec spec, String protocolName) throws GenerationException {
        this.spec = spec;
        this.protocolName = protocolName;
        if (!spec.languages().contains(LANGUAGE)) {
            throw new GenerationException(spec.sourceName() + " does not list " + LANGUAGE + " in its 'languages'");
        }
        Map<String, List<String>> enumValues = new LinkedHashMap<>();
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            Set<String> fields = new HashSet<>();
            for (Option option : driver.optionsIn(LANGUAGE)) {
                String field = fieldName(option);
                if (RESERVED.contains(field)) {
                    throw new GenerationException(spec.sourceName() + ": option '" + option.name()
                        + "' would get the name '" + field + "' in the generated Python, which Python reserves");
                }
                if (!fields.add(field)) {
                    throw new GenerationException(spec.sourceName() + ": two options of " + driver.code()
                        + " would get the name '" + field + "' in the generated Python");
                }
                if (option.type() == Type.ENUM) {
                    // The enum is generated once per name, so every option that uses it has to agree on its values.
                    List<String> known = enumValues.putIfAbsent(option.enumName(), option.valuesIn(LANGUAGE));
                    if (known != null && !known.equals(option.valuesIn(LANGUAGE))) {
                        throw new GenerationException(spec.sourceName() + ": option '" + option.name() + "' gives "
                            + option.enumName() + " other values in " + LANGUAGE + " than an option before it");
                    }
                }
            }
        }
    }

    /**
     * The module the options are written to, relative to the output directory: beside the protocol's generated
     * read-write code ({@code plc4py/protocols/<protocol>/}), where the Python build expects generated code.
     */
    public String getFileName() {
        return getPackageName() + "/" + getModuleName() + ".py";
    }

    public String getPackageName() {
        return protocolName.replace("-", "").replace("_", "").toLowerCase(Locale.ROOT);
    }

    public String getModuleName() {
        return upperCamel(protocolName) + "Options";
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
     * The drivers of the specification plc4py does not have, with the reason.
     */
    public Map<String, String> getDriversNotHere() {
        Map<String, String> drivers = new LinkedHashMap<>();
        for (Driver driver : spec.drivers()) {
            driver.notInReason(LANGUAGE).ifPresent(reason -> drivers.put(driver.code(), reason));
        }
        return drivers;
    }

    public boolean isNeedsEnum() {
        return !getEnums().isEmpty();
    }

    public List<String> getParseFunctions() {
        Set<String> functions = new java.util.TreeSet<>();
        for (Driver driver : getDrivers()) {
            for (Option option : driver.optionsIn(LANGUAGE)) {
                String function = parseFunction(option);
                if (function != null) {
                    functions.add(function);
                }
            }
        }
        return new ArrayList<>(functions);
    }

    public String className(Driver driver) {
        return driver.camelName() + "Options";
    }

    /**
     * The upper-case prefix of the module-level names of a driver ({@code MODBUS_TCP}).
     */
    public String constantPrefix(Driver driver) {
        return driver.code().replace('-', '_').toUpperCase(Locale.ROOT);
    }

    public List<Option> optionsIn(Driver driver) {
        return driver.optionsIn(LANGUAGE);
    }

    /**
     * The attribute of an option: its name in snake case, a duration keeping its {@code _ms}, so the unit is in
     * the name ({@code request-timeout-ms} becomes {@code request_timeout_ms}).
     */
    public String fieldName(Option option) {
        return option.name().replace('-', '_').replace('.', '_');
    }

    public String pythonType(Option option) {
        String type = switch (option.type()) {
            case BOOLEAN -> "bool";
            case INT, LONG, DURATION -> "int";
            case DOUBLE -> "float";
            case STRING, FILE -> "str";
            case ENUM -> option.enumName();
        };
        return option.defaultValueIn(LANGUAGE) == null ? "Optional[" + type + "]" : type;
    }

    /**
     * The Python literal of the option's default, {@code None} when it has none.
     */
    public String defaultLiteral(Option option) {
        String value = option.defaultValueIn(LANGUAGE);
        if (value == null) {
            return "None";
        }
        return switch (option.type()) {
            case BOOLEAN -> value.equalsIgnoreCase("true") ? "True" : "False";
            case STRING, FILE -> quote(value);
            case ENUM -> option.enumName() + "." + value;
            case DOUBLE -> value.contains(".") ? value : value + ".0";
            default -> value;
        };
    }

    public boolean isNeedsOptional() {
        return getDrivers().stream().flatMap(driver -> driver.optionsIn(LANGUAGE).stream())
            .anyMatch(option -> option.defaultValueIn(LANGUAGE) == null);
    }

    private String parseFunction(Option option) {
        return switch (option.type()) {
            case BOOLEAN -> "parse_boolean";
            case DOUBLE -> "parse_double";
            case ENUM -> "parse_enum";
            case STRING, FILE -> option.valuesIn(LANGUAGE).isEmpty() ? null : "parse_choice";
            case INT, LONG, DURATION -> option.minimum() >= 0 ? "parse_unsigned" : "parse_signed";
        };
    }

    /**
     * The statements that read the option into {@code result}, indented for the body of {@code parse}.
     */
    public List<String> parseStatements(Option option) {
        String name = quote(option.name());
        String field = "result." + fieldName(option);
        List<String> lines = new ArrayList<>();
        lines.add("value = reader.get(" + name + ")");
        lines.add("if value is not None:");
        String function = parseFunction(option);
        switch (option.type()) {
            case STRING, FILE -> {
                if (function == null) {
                    lines.add("    " + field + " = value");
                } else {
                    lines.add("    " + field + " = " + function + "(" + name + ", value, " + quotedValues(option) + ")");
                }
            }
            case ENUM -> lines.add("    " + field + " = " + option.enumName() + "(" + function + "(" + name
                + ", value, " + quotedValues(option) + "))");
            case BOOLEAN, DOUBLE -> lines.add("    " + field + " = " + function + "(" + name + ", value)");
            case INT, LONG, DURATION -> lines.add("    " + field + " = " + function + "(" + name + ", value, "
                + option.minimum() + ", " + option.maximum() + ")");
        }
        if (option.required()) {
            lines.add("else:");
            lines.add("    raise ValueError(" + quote(option.name() + " is required") + ")");
        }
        return lines;
    }

    private String quotedValues(Option option) {
        return String.join(", ", option.valuesIn(LANGUAGE).stream().map(this::quote).toList());
    }

    /**
     * The comment lines of an option's attribute: its name, its description and, for an {@code in} deviation,
     * how plc4py behaves.
     */
    public List<String> comment(Option option) {
        List<String> lines = new ArrayList<>();
        lines.add(option.name() + ":");
        for (String line : option.doc()) {
            if (!line.isBlank()) {
                lines.add(line.strip());
            }
        }
        option.deviationIn(LANGUAGE).ifPresent(deviation -> lines.add("plc4py: " + deviation.reason() + "."));
        return lines;
    }

    /**
     * The enum types the options use, each with its values.
     */
    public Map<String, List<String>> getEnums() {
        Map<String, List<String>> enums = new LinkedHashMap<>();
        for (Driver driver : getDrivers()) {
            for (Option option : driver.optionsIn(LANGUAGE)) {
                if (option.type() == Type.ENUM) {
                    enums.putIfAbsent(option.enumName(), option.valuesIn(LANGUAGE));
                }
            }
        }
        return enums;
    }

    /**
     * The arguments of the {@code OptionDeclaration} of an option.
     */
    public String declaration(Option option) {
        StringBuilder code = new StringBuilder(quote(option.name())).append(", ").append(quote(option.type().keyword()));
        // The default plc4py uses; for an option plc4py does not read, the shared one.
        String defaultValue = option.isIn(LANGUAGE) ? option.defaultValueIn(LANGUAGE) : option.defaultValue();
        if (defaultValue != null) {
            code.append(", default=").append(quote(defaultValue));
        }
        if (option.required()) {
            code.append(", required=True");
        }
        if (option.secret()) {
            code.append(", secret=True");
        }
        option.notInReason(LANGUAGE).ifPresent(reason -> code.append(", not_here=").append(quote(reason)));
        return code.toString();
    }

    /**
     * The arguments of the {@code TransportDeclaration} of a transport.
     */
    public String transportDeclaration(Transport transport) {
        StringBuilder code = new StringBuilder(quote(transport.code()));
        if (transport.port() != null) {
            code.append(", port=").append(transport.port());
        }
        transport.notInReason(LANGUAGE).ifPresent(reason -> code.append(", not_here=").append(quote(reason)));
        return code.toString();
    }

    /**
     * The default ports of the transports plc4py has, by transport code.
     */
    public Map<String, Integer> defaultPorts(Driver driver) {
        Map<String, Integer> ports = new LinkedHashMap<>();
        for (Transport transport : driver.transportsIn(LANGUAGE)) {
            if (transport.port() != null) {
                ports.put(transport.code(), transport.port());
            }
        }
        return ports;
    }

    /**
     * A Python string literal in double quotes.
     */
    public String quote(String text) {
        StringBuilder quoted = new StringBuilder("\"");
        for (char character : text.toCharArray()) {
            switch (character) {
                case '"' -> quoted.append("\\\"");
                case '\\' -> quoted.append("\\\\");
                case '\n' -> quoted.append("\\n");
                case '\r' -> quoted.append("\\r");
                case '\t' -> quoted.append("\\t");
                default -> quoted.append(character);
            }
        }
        return quoted.append('"').toString();
    }

    private static String upperCamel(String text) {
        StringBuilder result = new StringBuilder();
        boolean upper = true;
        for (char character : text.toCharArray()) {
            if (character == '-' || character == '.' || character == '_') {
                upper = true;
                continue;
            }
            result.append(upper ? Character.toUpperCase(character) : character);
            upper = false;
        }
        return result.toString();
    }
}
