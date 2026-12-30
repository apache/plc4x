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
package org.apache.plc4x.java.utils.testutils.options;

import org.apache.commons.lang3.ClassUtils;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.ParameterConverter;
import org.apache.plc4x.java.spi.config.annotations.Required;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;

import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.Modifier;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;
import java.util.Objects;
import java.util.function.Function;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;

/**
 * Checks, option by option, that a configuration class generated from an options specification refuses what the
 * specification forbids and takes what it allows, as PLC4Go's generated parser does. The cases are derived from the
 * {@link Specified} annotations the generator writes, so a driver's test is one call and covers an option added to
 * the specification later without a change.
 *
 * <p>For every option: an empty value is the default. A boolean takes {@code true}/{@code false} in any case and
 * refuses {@code 1}, {@code yes}, {@code on}, blanks around it, ... A whole number takes the ends of its range and
 * refuses one beyond each end, a fraction, hex, an exponent, blanks, an overflow, and a sign where the range starts
 * at 0. A decimal number refuses an exponent, {@code NaN} and {@code Infinity}. A string with values takes each in
 * any case and stores it as specified, an enum takes each exactly as written and refuses it in another case. Every
 * refusal is a {@link ConfigurationException} that names the option (with its prefix) and the value (unless it is a
 * secret).</p>
 */
public final class SpecifiedOptionsTester {

    private SpecifiedOptionsTester() {
    }

    /**
     * Checks a driver's configuration class.
     */
    public static void assertEnforced(Class<?> configurationClass) {
        assertEnforced(configurationClass, "", "");
    }

    /**
     * @param configurationClass a configuration class generated from an options specification
     * @param prefix             the prefix its options carry in a connection string ({@code cotp} for the
     *                           configuration of the {@code cotp} transport), or empty
     * @param otherOptions       options every connection string of the class needs (the {@code required} ones), in
     *                           connection-string form; a probed option comes first, so it wins over the same one here
     */
    public static void assertEnforced(Class<?> configurationClass, String prefix, String otherOptions) {
        String namePrefix = prefix.isEmpty() || prefix.endsWith(".") ? prefix : prefix + ".";
        int checked = 0;
        for (Field field : configurationClass.getDeclaredFields()) {
            ConfigurationParameter parameter = field.getAnnotation(ConfigurationParameter.class);
            if (parameter == null || Modifier.isStatic(field.getModifiers())) {
                continue;
            }
            Specified specified = field.getAnnotation(Specified.class);
            assertNotNull(specified, configurationClass.getSimpleName() + "." + field.getName()
                + " is an option of a class generated from an options specification, so it has to carry @Specified");
            if (field.getAnnotation(ParameterConverter.class) != null) {
                // Its converter reads it, by hand.
                continue;
            }
            field.setAccessible(true);
            String name = namePrefix + (parameter.value().isEmpty() ? field.getName() : parameter.value());
            Object defaultValue = read(configurationClass, namePrefix, otherOptions, field);
            for (Probe probe : probesOf(field, specified)) {
                if (probe.expected() == EMPTY && field.getAnnotation(Required.class) != null) {
                    // An empty required option is a missing one, which is not about its value.
                    continue;
                }
                String options = name + "=" + probe.written() + (otherOptions.isEmpty() ? "" : "&" + otherOptions);
                String label = configurationClass.getSimpleName() + ": " + options;
                if (probe.accepted()) {
                    Object value;
                    try {
                        value = read(configurationClass, namePrefix, options, field);
                    } catch (ConfigurationException e) {
                        throw new AssertionError(label + " must be taken, and was refused: " + e.getMessage(), e);
                    }
                    Object expected = probe.expected() == EMPTY ? defaultValue : probe.expected();
                    assertEquals(expected, value instanceof Enum<?> constant ? constant.name() : value, label);
                } else {
                    String shown = field.getAnnotation(Secret.class) != null ? "<redacted>" : decoded(probe.written());
                    try {
                        read(configurationClass, namePrefix, options, field);
                        fail(label + " must be refused, and was taken");
                    } catch (ConfigurationException e) {
                        assertTrue(e.getMessage().startsWith("Option '" + name + "' must be "), label + ": " + e.getMessage());
                        assertTrue(e.getMessage().endsWith(", but was '" + shown + "'"), label + ": " + e.getMessage());
                    }
                }
                checked++;
            }
        }
        assertTrue(checked > 0, configurationClass.getSimpleName() + " has no option to check");
    }

    /**
     * Checks the configuration of every transport of a driver that declares options of its own (S7's
     * {@code cotp.*}), under the transport's code as prefix.
     *
     * @param transportCodes       the driver's transports ({@code <Driver>Transports.supportedTransportCodes()})
     * @param configurationClassOf the configuration class of a transport ({@code <Driver>Transports::configurationClass})
     * @return how many transport configurations declared options
     */
    public static int assertTransportsEnforced(List<String> transportCodes,
                                               Function<String, ? extends Class<?>> configurationClassOf) {
        int withOptions = 0;
        for (String code : transportCodes) {
            Class<?> configurationClass = configurationClassOf.apply(code);
            if (configurationClass != null && Arrays.stream(configurationClass.getDeclaredFields())
                .anyMatch(field -> field.getAnnotation(ConfigurationParameter.class) != null)) {
                assertEnforced(configurationClass, code, "");
                withOptions++;
            }
        }
        return withOptions;
    }

    private static Object read(Class<?> configurationClass, String namePrefix, String options, Field field) {
        ConfigurationFactory factory = new ConfigurationFactory();
        Object configuration = namePrefix.isEmpty()
            ? factory.createConfiguration(asConfiguration(configurationClass), options)
            : factory.createPrefixedConfiguration(asConfiguration(configurationClass), namePrefix, options);
        try {
            Object value = field.get(configuration);
            return value instanceof Enum<?> constant ? constant.name() : value;
        } catch (IllegalAccessException e) {
            throw new AssertionError("Cannot read " + field, e);
        }
    }

    @SuppressWarnings("unchecked")
    private static Class<org.apache.plc4x.java.spi.config.Configuration> asConfiguration(Class<?> type) {
        assertTrue(org.apache.plc4x.java.spi.config.Configuration.class.isAssignableFrom(type), type + " is no Configuration");
        return (Class<org.apache.plc4x.java.spi.config.Configuration>) type;
    }

    private static String decoded(String written) {
        return URLDecoder.decode(written, StandardCharsets.UTF_8);
    }

    /** Marks the expectation "the default", which is read from the class rather than written here. */
    private static final Object EMPTY = new Object();

    /**
     * One value offered for an option.
     *
     * @param written  as written in the connection string (URL-encoded)
     * @param accepted whether it is taken
     * @param expected what the field holds when it is taken (an enum by its name)
     */
    private record Probe(String written, boolean accepted, Object expected) {
        static Probe takes(String written, Object expected) {
            return new Probe(written, true, expected);
        }

        static Probe refuses(String written) {
            return new Probe(written, false, null);
        }
    }

    private static List<Probe> probesOf(Field field, Specified specified) {
        Class<?> type = ClassUtils.primitiveToWrapper(field.getType());
        List<Probe> probes = new ArrayList<>();
        // No value is no value, as in PLC4Go.
        probes.add(Probe.takes("", EMPTY));
        if (type == Boolean.class) {
            probes.add(Probe.takes("true", true));
            probes.add(Probe.takes("TRUE", true));
            probes.add(Probe.takes("False", false));
            for (String refused : List.of("1", "0", "yes", "no", "on", "off", "t", "f", "%20true", "false%20")) {
                probes.add(Probe.refuses(refused));
            }
        } else if (type == Byte.class || type == Short.class || type == Integer.class || type == Long.class) {
            long typeMin = type == Byte.class ? Byte.MIN_VALUE : type == Short.class ? Short.MIN_VALUE
                : type == Integer.class ? Integer.MIN_VALUE : Long.MIN_VALUE;
            long typeMax = type == Byte.class ? Byte.MAX_VALUE : type == Short.class ? Short.MAX_VALUE
                : type == Integer.class ? Integer.MAX_VALUE : Long.MAX_VALUE;
            long min = Math.max(specified.min(), typeMin);
            long max = Math.min(specified.max(), typeMax);
            assertTrue(min <= max, field + ": the range " + min + ".." + max + " is empty");
            probes.add(Probe.takes(String.valueOf(min), number(type, min)));
            probes.add(Probe.takes(String.valueOf(max), number(type, max)));
            if (max >= 0) {
                // A leading zero is still the number.
                probes.add(Probe.takes("0" + max, number(type, max)));
            }
            if (min > typeMin) {
                probes.add(Probe.refuses(String.valueOf(min - 1)));
            }
            if (max < typeMax) {
                probes.add(Probe.refuses(String.valueOf(max + 1)));
            }
            if (min >= 0) {
                // strconv.ParseUint takes no sign.
                probes.add(Probe.refuses("%2B" + min));
                probes.add(Probe.refuses("-0"));
            } else if (max >= 0) {
                probes.add(Probe.takes("%2B" + max, number(type, max)));
            }
            for (String refused : List.of("abc", "1.5", "0x1", "1e3", "%20" + max, max + "%20", "99999999999999999999")) {
                probes.add(Probe.refuses(refused));
            }
        } else if (type == Double.class || type == Float.class) {
            probes.add(Probe.takes("1.5", type == Float.class ? (Object) 1.5f : (Object) 1.5));
            probes.add(Probe.takes("-0.25", type == Float.class ? (Object) (-0.25f) : (Object) (-0.25)));
            probes.add(Probe.takes("3", type == Float.class ? (Object) 3.0f : (Object) 3.0));
            for (String refused : List.of("1e5", "NaN", "Infinity", "0x1p3", "%201.5", ".5")) {
                probes.add(Probe.refuses(refused));
            }
        } else if (type == String.class && specified.values().length > 0) {
            for (String value : specified.values()) {
                probes.add(Probe.takes(encoded(value), value));
                probes.add(Probe.takes(encoded(value.toUpperCase(Locale.ROOT)), value));
                probes.add(Probe.takes(encoded(value.toLowerCase(Locale.ROOT)), value));
                probes.add(Probe.refuses(encoded("x" + value)));
                probes.add(Probe.refuses("%20" + encoded(value)));
            }
        } else if (field.getType().isEnum()) {
            assertTrue(specified.values().length > 0, field + " is an enum option without values");
            for (String value : specified.values()) {
                probes.add(Probe.takes(encoded(value), value));
                for (String otherCase : List.of(value.toLowerCase(Locale.ROOT), value.toUpperCase(Locale.ROOT))) {
                    if (!otherCase.equals(value)) {
                        probes.add(Probe.refuses(encoded(otherCase)));
                    }
                }
                probes.add(Probe.refuses("%20" + encoded(value)));
            }
            probes.add(Probe.refuses("NOT_A_VALUE"));
            // A constant of the Java enum the specification does not list is not a value of the option.
            List<String> values = List.of(specified.values());
            for (Object constant : field.getType().getEnumConstants()) {
                if (!values.contains(((Enum<?>) constant).name())) {
                    probes.add(Probe.refuses(((Enum<?>) constant).name()));
                }
            }
        } else if (type == String.class) {
            assertFalse(specified.values().length > 0, field + " cannot have values");
            probes.add(Probe.takes("any%20text%20", "any text "));
        } else if (type == File.class) {
            probes.add(Probe.takes("some%2Fpath", new File("some/path")));
        } else {
            fail(field + " has a type an options specification does not generate: " + field.getType());
        }
        return probes;
    }

    private static Object number(Class<?> type, long value) {
        if (type == Byte.class) {
            return (byte) value;
        }
        if (type == Short.class) {
            return (short) value;
        }
        if (type == Integer.class) {
            return (int) value;
        }
        return value;
    }

    private static String encoded(String value) {
        return Objects.requireNonNull(java.net.URLEncoder.encode(value, StandardCharsets.UTF_8));
    }
}
