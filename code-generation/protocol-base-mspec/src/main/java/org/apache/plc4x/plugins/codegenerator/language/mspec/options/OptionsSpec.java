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

import java.util.List;
import java.util.Locale;
import java.util.Optional;
import java.util.stream.Collectors;

/**
 * The connection options of one protocol, as declared in its {@code <protocol>.options} file
 * (format: {@code website/asciidoc/modules/developers/pages/code-gen/protocol/options.adoc}).
 *
 * <p>Everything in here has been checked by {@link OptionsParser}: inherited options are already copied into the
 * extending drivers, defaults match their types, every deviation names a listed language and has a reason.</p>
 *
 * @param sourceName the file it was read from, for messages
 * @param languages  the languages whose configuration code is generated from it
 * @param drivers    one entry per {@code [options ...]} block, in file order
 * @param sha256     the SHA-256 of the file's text, hex, with its line breaks read as {@code \n}: generated code
 *                   that carries it lets a language's own tests find out that the file changed after the code was
 *                   generated
 */
public record OptionsSpec(String sourceName, List<String> languages, List<Driver> drivers, String sha256) {

    /**
     * The languages a deviation can name, by the name of their part of the repository.
     */
    public static final List<String> KNOWN_LANGUAGES = List.of("plc4j", "plc4go", "plc4c", "plc4net", "plc4py");

    public Optional<Driver> driver(String code) {
        return drivers.stream().filter(driver -> driver.code().equals(code)).findFirst();
    }

    /**
     * The drivers a language has, in file order.
     */
    public List<Driver> driversIn(String language) {
        return drivers.stream().filter(driver -> driver.isIn(language)).toList();
    }

    /**
     * The enum types the options use, each once, in the order they first appear.
     */
    public List<Option> enumOptions() {
        return drivers.stream()
            .flatMap(driver -> driver.options().stream())
            .filter(option -> option.type() == Type.ENUM)
            .collect(Collectors.toMap(Option::enumName, option -> option, (first, second) -> first,
                java.util.LinkedHashMap::new))
            .values().stream().toList();
    }

    /**
     * One driver: the options of one protocol code of a connection string.
     *
     * @param code             the protocol code ({@code modbus-tcp})
     * @param defaultTransport the transport used when the connection string names none, or {@code null}; see
     *                         {@link #defaultTransportIn(String)} for a language that has its own
     * @param options          its options, inherited ones first, in file order
     * @param transports       the transports it supports, in file order
     * @param deviations       the languages that do not have the driver ({@code not-in}, {@code only}) and those with
     *                         a default transport of their own ({@code in}, whose {@code defaultValue} is that
     *                         transport's code); not inherited by a driver that extends it
     */
    public record Driver(String code, String defaultTransport, List<Option> options, List<Transport> transports,
                         List<Deviation> deviations) {

        public boolean isIn(String language) {
            return Deviation.isIn(deviations, language);
        }

        public Optional<String> notInReason(String language) {
            return Deviation.notInReason(deviations, language);
        }

        /**
         * The transport a language uses when the connection string names none: its own
         * ({@code [in <language> default-transport <code> ...]}), else the shared one; {@code null} if there is none.
         */
        public String defaultTransportIn(String language) {
            return deviations.stream()
                .filter(deviation -> deviation.kind() == Deviation.Kind.IN && deviation.languages().contains(language))
                .map(Deviation::defaultValue)
                .findFirst()
                .orElse(defaultTransport);
        }

        /**
         * The options a language implements.
         */
        public List<Option> optionsIn(String language) {
            return options.stream().filter(option -> option.isIn(language)).toList();
        }

        /**
         * The options a language does not implement.
         */
        public List<Option> optionsNotIn(String language) {
            return options.stream().filter(option -> !option.isIn(language)).toList();
        }

        /**
         * The transports a language supports.
         */
        public List<Transport> transportsIn(String language) {
            return transports.stream().filter(transport -> transport.isIn(language)).toList();
        }

        /**
         * The code in upper camel case ({@code modbus-tcp} → {@code ModbusTcp}).
         */
        public String camelName() {
            return upperCamel(code);
        }
    }

    /**
     * One option.
     *
     * @param name         as written in a connection string
     * @param type         its type
     * @param enumName     the enum type of an {@link Type#ENUM} option, else {@code null}
     * @param values       the allowed values of an enum or string option, else empty
     * @param defaultValue the default as written in a connection string, or {@code null}
     * @param required     whether a connection string must set it
     * @param secret       whether its value must never be logged
     * @param since        the release that added it, or {@code null}
     * @param range        the allowed range of a number, or {@code null}
     * @param doc          the description, one entry per line
     * @param deviations   how languages differ for it
     */
    public record Option(String name, Type type, String enumName, List<String> values, String defaultValue,
                         boolean required, boolean secret, String since, Range range, List<String> doc,
                         List<Deviation> deviations) {

        /**
         * The description with its lines joined by line breaks.
         */
        public String docText() {
            return String.join("\n", doc);
        }

        /**
         * Whether a language implements the option.
         */
        public boolean isIn(String language) {
            return Deviation.isIn(deviations, language);
        }

        /**
         * The reason a language does not implement it, if it does not.
         */
        public Optional<String> notInReason(String language) {
            return Deviation.notInReason(deviations, language);
        }

        /**
         * The default in a language: the one of its {@code in} deviation, else the shared one.
         */
        public String defaultValueIn(String language) {
            return deviationIn(language).map(Deviation::defaultValue).orElse(defaultValue);
        }

        /**
         * The allowed values in a language: the ones of its {@code in} deviation, else the shared ones.
         */
        public List<String> valuesIn(String language) {
            return deviationIn(language).map(Deviation::values).filter(values -> !values.isEmpty()).orElse(values);
        }

        /**
         * The {@code in} deviation for a language, if there is one.
         */
        public Optional<Deviation> deviationIn(String language) {
            return deviations.stream()
                .filter(deviation -> deviation.kind() == Deviation.Kind.IN && deviation.languages().contains(language))
                .findFirst();
        }

        /**
         * The name in lower camel case, the base of every identifier generated for it. A duration's {@code -ms} is
         * dropped: the type says it is a duration, and in a language with a duration type the unit is not part of
         * the value.
         */
        public String identifier() {
            String base = (type == Type.DURATION && name.endsWith("-ms")) ? name.substring(0, name.length() - 3) : name;
            String upper = upperCamel(base);
            return Character.toLowerCase(upper.charAt(0)) + upper.substring(1);
        }

        /**
         * The name in upper camel case, see {@link #identifier()}.
         */
        public String upperIdentifier() {
            return upperCamel(identifier());
        }

        /**
         * The smallest value allowed: the range's, else the type's.
         */
        public long minimum() {
            return (range != null && range.min() != null) ? range.min() : type.minimum();
        }

        /**
         * The largest value allowed: the range's, else the type's.
         */
        public long maximum() {
            return (range != null && range.max() != null) ? range.max() : type.maximum();
        }
    }

    /**
     * The types an option can have.
     */
    public enum Type {
        BOOLEAN, INT, LONG, DOUBLE, STRING, FILE, DURATION, ENUM;

        public static Optional<Type> of(String keyword) {
            for (Type type : values()) {
                if (type.keyword().equals(keyword)) {
                    return Optional.of(type);
                }
            }
            return Optional.empty();
        }

        public String keyword() {
            return name().toLowerCase(Locale.ROOT);
        }

        /**
         * Whether a value of the type is a whole number.
         */
        public boolean isInteger() {
            return this == INT || this == LONG || this == DURATION;
        }

        long minimum() {
            return this == LONG ? Long.MIN_VALUE : Integer.MIN_VALUE;
        }

        long maximum() {
            return this == LONG ? Long.MAX_VALUE : Integer.MAX_VALUE;
        }
    }

    /**
     * An allowed range of a number; either end may be open ({@code null}).
     */
    public record Range(Long min, Long max) {
    }

    /**
     * How one or more languages differ from the shared declaration.
     *
     * @param kind         which kind of deviation
     * @param languages    the languages it is about
     * @param values       other allowed values ({@code in} only)
     * @param defaultValue another default ({@code in} only), or {@code null}; for the {@code in} of a driver, the
     *                     language's own default transport
     * @param reason       why, written for users
     */
    public record Deviation(Kind kind, List<String> languages, List<String> values, String defaultValue,
                            String reason) {

        public enum Kind {
            NOT_IN, ONLY, IN;

            public String keyword() {
                return name().toLowerCase(Locale.ROOT).replace('_', '-');
            }
        }

        /**
         * Whether this deviation changes anything a generator has to implement, rather than only explaining a
         * behaviour.
         */
        public boolean changesValues() {
            return !values.isEmpty() || defaultValue != null;
        }

        static boolean isIn(List<Deviation> deviations, String language) {
            return notInReason(deviations, language).isEmpty();
        }

        static Optional<String> notInReason(List<Deviation> deviations, String language) {
            for (Deviation deviation : deviations) {
                if (deviation.kind() == Kind.NOT_IN && deviation.languages().contains(language)) {
                    return Optional.of(deviation.reason());
                }
                if (deviation.kind() == Kind.ONLY && !deviation.languages().contains(language)) {
                    return Optional.of(deviation.reason());
                }
            }
            return Optional.empty();
        }
    }

    /**
     * A transport a driver supports.
     *
     * @param code       the transport code ({@code tcp})
     * @param port       the port used when the connection string names none, or {@code null}
     * @param deviations which languages do not have it
     */
    public record Transport(String code, Integer port, List<Deviation> deviations) {

        public boolean isIn(String language) {
            return Deviation.isIn(deviations, language);
        }

        public Optional<String> notInReason(String language) {
            return Deviation.notInReason(deviations, language);
        }

        /**
         * The code in upper camel case ({@code tls-psk} → {@code TlsPsk}).
         */
        public String camelName() {
            return upperCamel(code);
        }
    }

    static String upperCamel(String text) {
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
