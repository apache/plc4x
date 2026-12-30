/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.spi.config;

import org.apache.commons.lang3.ClassUtils;
import org.apache.commons.lang3.StringUtils;
import org.apache.commons.lang3.reflect.FieldUtils;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.spi.config.annotations.ComplexConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.ParameterConverter;
import org.apache.plc4x.java.spi.config.annotations.Required;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.annotations.defaults.*;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.ParameterizedType;
import java.lang.reflect.Type;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.function.Function;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

import static java.util.stream.Collectors.mapping;
import static java.util.stream.Collectors.toList;

/**
 * A query contains for our cases mostly of three parts
 * - protocol identifier
 * - (optional) transport identifier
 * - connection address (ip/port), serial port, path (depending on the type of transport) ...
 * - (optional) path parameters
 */
public class ConfigurationFactory {

    private static final Logger LOGGER = LoggerFactory.getLogger(ConfigurationFactory.class);

    /**
     * A whole number of a {@link Specified} option whose range allows a negative value, as PLC4Go's
     * {@code ParseSigned} ({@code strconv.ParseInt}) reads it: ASCII digits, optionally signed.
     */
    private static final Pattern SIGNED = Pattern.compile("[+-]?[0-9]+");

    /**
     * A whole number of a {@link Specified} option whose range starts at 0 or above, as PLC4Go's
     * {@code ParseUnsigned} ({@code strconv.ParseUint}) reads it: ASCII digits, no sign.
     */
    private static final Pattern UNSIGNED = Pattern.compile("[0-9]+");

    /**
     * A decimal number of a {@link Specified} option, as PLC4Go's {@code ParseDouble} reads it: no exponent, no
     * {@code NaN}, no {@code Infinity}, no surrounding blanks (all of which {@link Double#parseDouble} takes).
     */
    private static final Pattern DECIMAL = Pattern.compile("-?[0-9]+(\\.[0-9]+)?");

    public <T extends Configuration> T createConfiguration(Class<T> pClazz, String paramString) {
        // Get a map of all parameters in the connection string.
        Map<String, List<String>> paramStringValues = splitQuery(paramString);

        return createConfiguration(pClazz, paramStringValues);
    }

    public <T extends Configuration> T createPrefixedConfiguration(Class<T> pClazz, String prefix, String paramString) {
        // Get a map of all parameters in the connection string.
        Map<String, List<String>> paramStringValues = splitQuery(paramString);

        // Sanitize the prefix.
        prefix = prefix.endsWith(".") ? prefix : prefix + ".";

        // Filter out the properties that don't have the current prefix.
        Map<String, List<String>> filteredParamStringValues = new HashMap<>();
        for (String paramName : paramStringValues.keySet()) {
            if(paramName.startsWith(prefix)) {
                filteredParamStringValues.put(paramName.substring(prefix.length()), paramStringValues.get(paramName));
            }
        }

        return createConfiguration(pClazz, filteredParamStringValues, prefix);
    }

    public <T> T createConfiguration(Class<T> pClazz, Map<String, List<String>> paramStringValues) {
        return createConfiguration(pClazz, paramStringValues, "");
    }

    /**
     * @param namePrefix the prefix the options of the class carry in the connection string ({@code cotp.} for a
     *                   transport's), so an error names the option as the user wrote it
     */
    private <T> T createConfiguration(Class<T> pClazz, Map<String, List<String>> paramStringValues, String namePrefix) {
        // Get a map of all configuration parameter fields.
        // - Get a list of all fields in the given class.
        Map<String, Field> fields = Arrays.stream(FieldUtils.getAllFields(pClazz))
            // - Filter out only the ones annotated with the ConfigurationParameter annotation.
            .filter(field -> (field.getAnnotation(ConfigurationParameter.class) != null) || (field.getAnnotation(ComplexConfigurationParameter.class) != null))
            // - Create a map with the field-name as a key and the field itself as the value.
            .collect(Collectors.toMap(
                ConfigurationFactory::getConfigurationName,
                Function.identity()
            ));

        // Get a list of all required configuration parameters.
        // TODO: Check for the complex-fields with required annotations.
        List<String> missingFieldNames = fields.values().stream()
            .filter(field -> field.getAnnotation(Required.class) != null)
            .map(ConfigurationFactory::getConfigurationName)
            .collect(toList());

        // Create a new instance of the configuration object.
        T instance;
        try {
            instance = pClazz.getDeclaredConstructor().newInstance();
        } catch (InvocationTargetException | InstantiationException |
                 IllegalAccessException | NoSuchMethodException e) {
            throw new IllegalArgumentException("Unable to Instantiate Configuration Class", e);
        }

        // Process the parameters passed in with the connection string.
        try {
            // Iterate over all fields and set the values to either the values specified
            // in the param string or to defaults configured by annotations.
            for (Map.Entry<String, Field> entry : fields.entrySet()) {
                final String configName = entry.getKey();
                final Field field = fields.get(configName);
                if (field.getAnnotation(ComplexConfigurationParameter.class) != null) {
                    // Filter out only the parameters with the given prefix.
                    String prefix = field.getAnnotation(ComplexConfigurationParameter.class).prefix() + ".";
                    Map<String, List<String>> filteredParamStringValues = new HashMap<>();
                    for (String paramName : paramStringValues.keySet()) {
                        if(paramName.startsWith(prefix)) {
                            filteredParamStringValues.put(paramName.substring(prefix.length()), paramStringValues.get(paramName));
                        }
                    }
                    // TODO: Ensure the field type is of the right type.
                    Class<Configuration> configType = (Class<Configuration>) field.getType();
                    Configuration configValue = createConfiguration(configType, filteredParamStringValues,
                        namePrefix + prefix);
                    FieldUtils.writeField(instance, field.getName(), configValue, true);
                } else if (paramStringValues.containsKey(configName) && paramStringValues.get(configName).get(0) != null) {
                    String stringValue = paramStringValues.get(configName).get(0);
                    // As the arguments might be URL encoded, be sure it's decoded.
                    stringValue = URLDecoder.decode(stringValue, StandardCharsets.UTF_8);
                    FieldUtils.writeField(instance, field.getName(),
                        toFieldValue(field, namePrefix + configName, stringValue), true);
                    missingFieldNames.remove(configName);
                } else {
                    // Not given, or given without a value ("name" or "name="): the default, as in PLC4Go, where an
                    // empty value is no value. Before, an empty value failed with a NullPointerException.
                    Object defaultValue = getDefaultValueFromAnnotation(field);
                    // TODO: Check if the default values type matches.
                    if (defaultValue != null) {
                        FieldUtils.writeField(instance, field.getName(), defaultValue, true);
                        missingFieldNames.remove(configName);
                    }
                }
            }

            // If in the end still some required parameters are missing, output an error.
            if (!missingFieldNames.isEmpty()) {
                throw new IllegalArgumentException("Missing required fields: " + missingFieldNames);
            }
        } catch (IllegalAccessException e) {
            throw new IllegalArgumentException("Unable to access all fields from Configuration Class '" + pClazz.getSimpleName() + "'", e);
        }
        return instance;
    }

    public static <T> T configure(Configuration configuration, T obj) {
        // Check if in this object is configurable at all.
        if (ClassUtils.isAssignable(obj.getClass(), HasConfiguration.class)) {
            // Check if the type declared by the HasConfiguration interface is
            // compatible with the given configuration type.
            Optional<ParameterizedType> typeOptional = Arrays.stream(obj.getClass().getGenericInterfaces())
                // Check if the interface has a type parameter
                .filter(ParameterizedType.class::isInstance)
                .map(ParameterizedType.class::cast)
                .filter(type -> type.getRawType().equals(HasConfiguration.class))
                .findAny();
            if (typeOptional.isPresent()) {
                final ParameterizedType parameterizedType = typeOptional.get();
                final Type configType = parameterizedType.getActualTypeArguments()[0];
                if (configType instanceof Class<?> configClass) {
                    if (configClass.isAssignableFrom(configuration.getClass())) {
                        try {
                            ((HasConfiguration) obj).setConfiguration(configuration);
                        } catch (Throwable t) {
                            LOGGER.error("Error setting the configuration", t);
                            throw new PlcRuntimeException("Error setting the configuration", t);
                        }
                    }
                }
            }

        }
        return obj;
    }

    /**
     * Get the configuration parameter name for configuration parameters.
     * If an explicit name is provided in the annotation, use that else use the name of the field itself.
     *
     * @param field name of the field.
     * @return name of the configuration (either from the annotation or from the field itself)
     */
    public static String getConfigurationName(Field field) {
        if (field.getAnnotation(ComplexConfigurationParameter.class) != null) {
            return field.getAnnotation(ComplexConfigurationParameter.class).prefix();
        } else if (StringUtils.isBlank(field.getAnnotation(ConfigurationParameter.class).value())) {
            return field.getName();
        } else {
            return field.getAnnotation(ConfigurationParameter.class).value();
        }
    }

    /**
     * Convert the string value from the parameter string into the type the field requires.
     *
     * @param field       field that should be set
     * @param name        the option as the connection string names it
     * @param valueString string representation of the value
     * @return parsed value of the field in the type the field requires
     */
    private static Object toFieldValue(Field field, String name, String valueString) {
        if (field == null) {
            throw new IllegalArgumentException("Field not defined");
        }

        if (field.getAnnotation(ParameterConverter.class) != null) {
            Class<? extends ConfigurationParameterConverter<?>> converterClass = field.getAnnotation(ParameterConverter.class).value();

            try {
                ConfigurationParameterConverter<?> converter = converterClass.getDeclaredConstructor().newInstance();
                if (converter.getType().isAssignableFrom(field.getType())) {
                    return converter.convert(valueString);
                }
            } catch (InstantiationException | IllegalAccessException | InvocationTargetException |
                     NoSuchMethodException e) {
                throw new IllegalArgumentException("Could not initialize parameter converter", e);
            }
            throw new IllegalArgumentException("Unsupported field type " + field.getType() + " for converter " + converterClass);
        }
        if (field.getAnnotation(Specified.class) != null) {
            return toSpecifiedValue(field, name, valueString);
        }

        if (field.getType() == String.class) {
            return valueString;
        }
        if ((field.getType() == boolean.class) || (field.getType() == Boolean.class)) {
            return Boolean.parseBoolean(valueString);
        }
        if ((field.getType() == byte.class) || (field.getType() == Byte.class)) {
            return Byte.parseByte(valueString);
        }
        if ((field.getType() == short.class) || (field.getType() == Short.class)) {
            return Short.parseShort(valueString);
        }
        if ((field.getType() == int.class) || (field.getType() == Integer.class)) {
            return Integer.parseInt(valueString);
        }
        if ((field.getType() == long.class) || (field.getType() == Long.class)) {
            return Long.parseLong(valueString);
        }
        if ((field.getType() == float.class) || (field.getType() == Float.class)) {
            return Float.parseFloat(valueString);
        }
        if ((field.getType() == double.class) || (field.getType() == Double.class)) {
            return Double.parseDouble(valueString);
        }
        if (field.getType() == File.class) {
            return new File(valueString);
        }
        if (field.getType().isEnum()) {
            return parseEnumValue(field, valueString);
        }
        throw new IllegalArgumentException("Unsupported property type " + field.getType().getName());
    }

    /**
     * Reads the value of a {@link Specified} option the way its options specification spells it, and refuses
     * anything else; see {@link Specified}. The rules and the messages are those of PLC4Go's {@code spi/options}.
     */
    private static Object toSpecifiedValue(Field field, String name, String value) {
        Specified specified = field.getAnnotation(Specified.class);
        Class<?> type = ClassUtils.primitiveToWrapper(field.getType());
        // The value is part of the message, unless it is a secret.
        String shown = field.getAnnotation(Secret.class) != null ? "<redacted>" : value;
        if (type == Boolean.class) {
            if ("true".equalsIgnoreCase(value)) {
                return true;
            }
            if ("false".equalsIgnoreCase(value)) {
                return false;
            }
            throw invalid(name, "true or false", shown);
        }
        if (type == Byte.class || type == Short.class || type == Integer.class || type == Long.class) {
            long min = Math.max(specified.min(), typeMinimum(type));
            long max = Math.min(specified.max(), typeMaximum(type));
            long parsed;
            try {
                if (!(min < 0 ? SIGNED : UNSIGNED).matcher(value).matches()) {
                    throw new NumberFormatException(value);
                }
                parsed = Long.parseLong(value);
            } catch (NumberFormatException e) {
                throw invalid(name, "a whole number from " + min + " to " + max, shown);
            }
            if (parsed < min || parsed > max) {
                throw invalid(name, "a whole number from " + min + " to " + max, shown);
            }
            if (type == Byte.class) {
                return (byte) parsed;
            }
            if (type == Short.class) {
                return (short) parsed;
            }
            if (type == Integer.class) {
                return (int) parsed;
            }
            return parsed;
        }
        if (type == Double.class || type == Float.class) {
            if (!DECIMAL.matcher(value).matches()) {
                throw invalid(name, "a decimal number", shown);
            }
            double parsed = Double.parseDouble(value);
            if (type == Float.class ? Float.isInfinite((float) parsed) : Double.isInfinite(parsed)) {
                throw invalid(name, "a decimal number", shown);
            }
            return type == Float.class ? (Object) (float) parsed : (Object) parsed;
        }
        List<String> values = List.of(specified.values());
        if (type == String.class && !values.isEmpty()) {
            // A string with values takes them in any case, and is stored as the specification writes it.
            for (String candidate : values) {
                if (candidate.equalsIgnoreCase(value)) {
                    return candidate;
                }
            }
            throw invalid(name, "one of " + String.join(", ", values), shown);
        }
        if (field.getType().isEnum()) {
            // An enum takes its values exactly as written, as Enum.valueOf does.
            if (values.isEmpty()) {
                values = Arrays.stream(field.getType().getEnumConstants()).map(constant -> ((Enum<?>) constant).name())
                    .toList();
            }
            if (!values.contains(value)) {
                throw invalid(name, "one of " + String.join(", ", values), shown);
            }
            return parseEnumValue(field, value);
        }
        if (type == String.class) {
            return value;
        }
        if (type == File.class) {
            return new File(value);
        }
        throw new IllegalArgumentException("Unsupported property type " + field.getType().getName()
            + " of option '" + name + "'");
    }

    private static ConfigurationException invalid(String name, String allowed, String value) {
        return new ConfigurationException("Option '" + name + "' must be " + allowed + ", but was '" + value + "'");
    }

    private static long typeMinimum(Class<?> type) {
        if (type == Byte.class) {
            return Byte.MIN_VALUE;
        }
        if (type == Short.class) {
            return Short.MIN_VALUE;
        }
        return type == Integer.class ? Integer.MIN_VALUE : Long.MIN_VALUE;
    }

    private static long typeMaximum(Class<?> type) {
        if (type == Byte.class) {
            return Byte.MAX_VALUE;
        }
        if (type == Short.class) {
            return Short.MAX_VALUE;
        }
        return type == Integer.class ? Integer.MAX_VALUE : Long.MAX_VALUE;
    }

    public static Object getDefaultValueFromAnnotation(Field field) {
        ShortDefaultValue shortDefaultValue = field.getAnnotation(ShortDefaultValue.class);
        if (shortDefaultValue != null) {
            return shortDefaultValue.value();
        }
        IntDefaultValue intDefaultValue = field.getAnnotation(IntDefaultValue.class);
        if (intDefaultValue != null) {
            return intDefaultValue.value();
        }
        LongDefaultValue longDefaultValue = field.getAnnotation(LongDefaultValue.class);
        if(longDefaultValue != null) {
            return longDefaultValue.value();
        }
        BooleanDefaultValue booleanDefaultValue = field.getAnnotation(BooleanDefaultValue.class);
        if (booleanDefaultValue != null) {
            return booleanDefaultValue.value();
        }
        FloatDefaultValue floatDefaultValue = field.getAnnotation(FloatDefaultValue.class);
        if (floatDefaultValue != null) {
            return floatDefaultValue.value();
        }
        DoubleDefaultValue doubleDefaultValue = field.getAnnotation(DoubleDefaultValue.class);
        if (doubleDefaultValue != null) {
            return doubleDefaultValue.value();
        }
        StringDefaultValue stringDefaultValue = field.getAnnotation(StringDefaultValue.class);
        if (stringDefaultValue != null) {
            if (field.getType().isEnum()) {
                return parseEnumValue(field, stringDefaultValue.value());
            }
            return stringDefaultValue.value();
        }
        return null;
    }

    private static Enum<?> parseEnumValue(Field field, String valueString) {
        return Enum.valueOf((Class<Enum>) field.getType(), valueString);
    }

    /**
     * The parameter names a connection string carries, in the order they appear. Exposed so callers
     * can compare what was supplied against what the configurations actually declare - the factory
     * silently ignores anything it has no field for, which makes a typo look like it was accepted.
     *
     * @param paramString the parameter part of a connection string (may be null or blank).
     * @return the parameter names, never null.
     */
    public static Set<String> parameterNames(String paramString) {
        return splitQuery(paramString).keySet();
    }

    /**
     * <a href="https://stackoverflow.com/questions/13592236/parse-a-uri-string-into-name-value-collection/13592567#13592567">...</a>
     */
    private static Map<String, List<String>> splitQuery(String paramString) {
        if (StringUtils.isBlank(paramString)) {
            return Collections.emptyMap();
        }
        // Split the individual parameters which are separated by "&" characters.
        return Arrays.stream(paramString.split("&"))
            // Split the stream of parameters (Which can be "key=value", "key=" or just "key" into tuples of
            // "key & value"
            .map(ConfigurationFactory::splitQueryParameter)
            // Build a map of "key & List<value>" where the values of elements with equal "key" are
            // added to a list of values.
            .collect(Collectors.groupingBy(AbstractMap.SimpleImmutableEntry::getKey, LinkedHashMap::new,
                mapping(Map.Entry::getValue, toList())));
    }

    private static AbstractMap.SimpleImmutableEntry<String, String> splitQueryParameter(String it) {
        final int idx = it.indexOf('=');
        final String key = idx > 0 ? it.substring(0, idx) : it;
        final String value = idx > 0 && it.length() > idx + 1 ? it.substring(idx + 1) : null;
        return new AbstractMap.SimpleImmutableEntry<>(key, value);
    }

}
