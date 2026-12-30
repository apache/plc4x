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
package org.apache.plc4x.codegeneration.language.java.generators;

import com.palantir.javapoet.AnnotationSpec;
import com.palantir.javapoet.ClassName;
import com.palantir.javapoet.CodeBlock;
import com.palantir.javapoet.FieldSpec;
import com.palantir.javapoet.JavaFile;
import com.palantir.javapoet.MethodSpec;
import com.palantir.javapoet.ParameterizedTypeName;
import com.palantir.javapoet.TypeName;
import com.palantir.javapoet.TypeSpec;
import com.palantir.javapoet.WildcardTypeName;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Transport;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import javax.lang.model.element.Modifier;
import java.io.File;
import java.io.IOException;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;

import static org.apache.plc4x.codegeneration.language.java.generators.BaseGenerator.APACHE_LICENSE_HEADER;

/**
 * Generates a driver's configuration classes from its protocol's options specification: the class
 * {@code ConfigurationFactory} fills from a connection string, one transport configuration per supported
 * transport, and a class that says which transports the driver supports and on which ports.
 *
 * <p>The configuration class carries the same annotations a hand-written one does ({@code @ConfigurationParameter},
 * {@code @Description}, the default value, {@code @Required}, {@code @Secret}, {@code @Since}), so everything that
 * reads them - {@code ConfigurationFactory}, the option metadata, the redaction of secrets, the website tables -
 * works unchanged.</p>
 */
public class ConfigurationGenerator {

    private static final Logger LOGGER = LoggerFactory.getLogger(ConfigurationGenerator.class);

    public static final String LANGUAGE = "plc4j";

    private static final String ANNOTATIONS = "org.apache.plc4x.java.spi.config.annotations";
    private static final String DEFAULTS = ANNOTATIONS + ".defaults";
    private static final ClassName CONFIGURATION = ClassName.get("org.apache.plc4x.java.spi.config", "Configuration");
    private static final ClassName TRANSPORT_CONFIGURATION =
        ClassName.get("org.apache.plc4x.java.spi.transports.api.config", "TransportConfiguration");

    /**
     * The configuration class of every transport a specification can name, and whether it has a default port.
     */
    private record TransportBase(ClassName configurationClass, boolean hasPort) {
    }

    private static final Map<String, TransportBase> TRANSPORTS = Map.of(
        "tcp", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.tcp.config", "TcpTransportConfiguration"), true),
        "udp", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.udp.config", "UdpTransportConfiguration"), true),
        "tls", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.tls.config", "TlsTransportConfiguration"), true),
        "tls-psk", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.tls.config", "PskTlsTransportConfiguration"), true),
        "cotp", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.cotp.config", "CotpTransportConfiguration"), true),
        "serial", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.serial.config", "SerialTransportConfiguration"), false));

    private final File outputRootDir;
    private final String protocolName;
    private final Map<String, String> externalTypes;
    private final Map<String, String> packages;
    private final Map<String, String> classNames;
    private final Map<String, String> transportBases;
    private final Map<String, String> superclasses;
    private final Map<String, String> valueTypes;
    private final Map<String, String> converters;
    private final Map<String, String> classPrefixes;

    /**
     * @param outputRootDir  the source root to write to
     * @param protocolName   the protocol's name
     * @param externalTypes  the Java class of each enum the options use, by enum name
     * @param packages       the package of each driver's classes, by driver code
     * @param classNames     the simple name of each driver's configuration class, by driver code, where it is
     *                       not {@code <Code>Configuration}. Drivers that name the same class in the same package
     *                       share it, which they may only when it comes out the same for each of them.
     * @param transportBases a hand-written class the transport configuration of a transport extends instead of the
     *                       transport's own configuration class, by transport code; it extends that class itself
     *                       (S7 derives its TSAPs from the generated rack and slot in one)
     */
    public ConfigurationGenerator(File outputRootDir, String protocolName, Map<String, String> externalTypes,
                                  Map<String, String> packages, Map<String, String> classNames,
                                  Map<String, String> transportBases) {
        this(outputRootDir, protocolName, externalTypes, packages, classNames, transportBases, null, null, null, null);
    }

    /**
     * @param superclasses the hand-written class a driver's configuration class extends, by driver code: where the
     *                     driver keeps what the specification cannot say (helpers, old accessors), so the generated
     *                     class keeps the public API of the hand-written one it replaces
     * @param valueTypes   the Java type of a {@code string} option whose value a converter turns into that type, by
     *                     option name (ADS: an AMS net id)
     * @param converters   the {@code ConfigurationParameterConverter} of each option in {@code valueTypes}, by option
     *                     name
     * @param classPrefixes the prefix of each driver's transport configuration classes and of its
     *                     {@code <Prefix>Transports} class, by driver code, where it is not {@code <Code>}
     */
    public ConfigurationGenerator(File outputRootDir, String protocolName, Map<String, String> externalTypes,
                                  Map<String, String> packages, Map<String, String> classNames,
                                  Map<String, String> transportBases, Map<String, String> superclasses,
                                  Map<String, String> valueTypes, Map<String, String> converters,
                                  Map<String, String> classPrefixes) {
        this.outputRootDir = outputRootDir;
        this.protocolName = protocolName;
        this.externalTypes = externalTypes == null ? Map.of() : externalTypes;
        this.packages = packages == null ? Map.of() : packages;
        this.classNames = classNames == null ? Map.of() : classNames;
        this.transportBases = transportBases == null ? Map.of() : transportBases;
        this.superclasses = superclasses == null ? Map.of() : superclasses;
        this.valueTypes = valueTypes == null ? Map.of() : valueTypes;
        this.converters = converters == null ? Map.of() : converters;
        this.classPrefixes = classPrefixes == null ? Map.of() : classPrefixes;
    }

    public void generate(OptionsSpec spec) throws GenerationException {
        if (!spec.languages().contains(LANGUAGE)) {
            throw new GenerationException(spec.sourceName() + " does not list " + LANGUAGE + " in its 'languages'");
        }
        for (String code : packages.keySet()) {
            if (spec.driver(code).isEmpty()) {
                throw new GenerationException("configurationPackages names driver '" + code + "', which "
                    + spec.sourceName() + " does not declare");
            }
        }
        for (String code : transportBases.keySet()) {
            if (spec.driversIn(LANGUAGE).stream().noneMatch(driver -> driver.transportsIn(LANGUAGE).stream()
                .anyMatch(transport -> transport.code().equals(code)))) {
                throw new GenerationException("transportConfigurationBases names transport '" + code + "', which no "
                    + LANGUAGE + " driver of " + spec.sourceName() + " has");
            }
        }
        for (String code : classNames.keySet()) {
            if (spec.driver(code).isEmpty()) {
                throw new GenerationException("configurationClassNames names driver '" + code + "', which "
                    + spec.sourceName() + " does not declare");
            }
        }
        for (String code : superclasses.keySet()) {
            if (spec.driver(code).isEmpty()) {
                throw new GenerationException("configurationSuperclasses names driver '" + code + "', which "
                    + spec.sourceName() + " does not declare");
            }
        }
        for (String code : classPrefixes.keySet()) {
            if (spec.driver(code).isEmpty()) {
                throw new GenerationException("configurationClassPrefixes names driver '" + code + "', which "
                    + spec.sourceName() + " does not declare");
            }
        }
        checkValueTypes(spec);
        // The drivers of each configuration class, in file order: usually one, more where drivers share a class.
        Map<String, List<Driver>> driversByClass = new LinkedHashMap<>();
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            driversByClass.computeIfAbsent(targetPackage(driver) + "." + configurationClassName(driver),
                key -> new ArrayList<>()).add(driver);
        }
        for (List<Driver> sharing : driversByClass.values()) {
            Driver first = sharing.get(0);
            TypeSpec configurationClass = configurationClass(spec, first, sharing);
            for (Driver other : sharing.subList(1, sharing.size())) {
                if (!configurationClass.toString().equals(configurationClass(spec, other, sharing).toString())) {
                    throw new GenerationException("Drivers '" + first.code() + "' and '" + other.code() + "' share the "
                        + "configuration class " + configurationClassName(first) + ", but their options differ");
                }
            }
            write(targetPackage(first), configurationClass);
        }
        for (Driver driver : spec.driversIn(LANGUAGE)) {
            String targetPackage = targetPackage(driver);
            LOGGER.info("Generating the configuration of {} into {}", driver.code(), targetPackage);
            List<Transport> transports = driver.transportsIn(LANGUAGE);
            for (Transport transport : transports) {
                write(targetPackage, transportConfigurationClass(spec, driver, transport));
            }
            write(targetPackage, transportsClass(targetPackage, driver, transports));
        }
    }

    private String targetPackage(Driver driver) {
        return packages.getOrDefault(driver.code(),
            "org.apache.plc4x.java." + protocolName.replace("-", "") + ".configuration");
    }

    /**
     * The transport an option belongs to in Java: an option named {@code <transport>.<name>} after a transport the
     * driver has here is read by that transport's configuration, which {@code ConfigurationFactory} fills with the
     * options under the transport's prefix ({@code cotp.remote-slot} is {@code remote-slot} of the {@code cotp}
     * transport). Any other option is the driver's.
     */
    private static Optional<Transport> transportOf(Option option, List<Transport> transports) {
        return transports.stream()
            .filter(transport -> option.name().startsWith(transport.code() + "."))
            .findFirst();
    }

    /**
     * The option as the configuration of its transport declares it: without the transport's prefix.
     */
    private static Option withoutPrefix(Option option, Transport transport) {
        return new Option(option.name().substring(transport.code().length() + 1), option.type(), option.enumName(),
            option.values(), option.defaultValue(), option.required(), option.secret(), option.since(), option.range(),
            option.doc(), option.deviations());
    }

    /**
     * The configuration class of a driver.
     *
     * @param sharing the drivers that share the class, the driver among them
     */
    private TypeSpec configurationClass(OptionsSpec spec, Driver driver, List<Driver> sharing) throws GenerationException {
        List<Transport> transports = driver.transportsIn(LANGUAGE);
        String className = configurationClassName(driver);
        TypeSpec.Builder builder = TypeSpec.classBuilder(className)
            .addModifiers(Modifier.PUBLIC)
            .addSuperinterface(CONFIGURATION)
            .addJavadoc("The connection options of $L.\n\n", String.join(" and ",
                sharing.stream().map(each -> "{@code " + each.code() + "}").toList()))
            .addJavadoc("Code generated by code-generation from $L. DO NOT EDIT.\n", fileName(spec));
        if (superclasses.containsKey(driver.code())) {
            builder.superclass(ClassName.bestGuess(superclasses.get(driver.code())));
        }
        CodeBlock.Builder toString = CodeBlock.builder().add("return $S", className + "{");
        boolean first = true;
        for (Option option : driver.options()) {
            if (!option.isIn(LANGUAGE) || transportOf(option, transports).isPresent()) {
                continue;
            }
            addOption(builder, spec, driver, option, option);
            String label = (first ? "" : ", ") + option.identifier() + "=";
            if (option.secret()) {
                // A secret never reaches a log line, also not through toString(); see @Secret.
                toString.add("\n+ $S", label + "<redacted>");
            } else {
                toString.add("\n+ $S + $N", label, option.identifier());
            }
            first = false;
        }
        toString.add("\n+ $S", "}");
        builder.addMethod(MethodSpec.methodBuilder("toString")
            .addAnnotation(Override.class)
            .addModifiers(Modifier.PUBLIC)
            .returns(String.class)
            .addStatement(toString.build())
            .build());
        return builder.build();
    }

    /**
     * Adds an option's field, with its annotations, the list of the values of an enum, a getter and a setter.
     *
     * @param declared the option as the class declares it: the option itself, or for an option of a transport the
     *                 option without the transport's prefix
     * @return the Java type of the field
     */
    private TypeName addOption(TypeSpec.Builder builder, OptionsSpec spec, Driver driver, Option option, Option declared)
        throws GenerationException {
        TypeName type = valueTypes.containsKey(option.name())
            ? ClassName.bestGuess(valueTypes.get(option.name())) : javaType(declared);
        FieldSpec.Builder field = FieldSpec.builder(type, declared.identifier(), Modifier.PRIVATE)
            .addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "ConfigurationParameter"))
                .addMember("value", "$S", declared.name()).build());
        if (converters.containsKey(option.name())) {
            field.addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "ParameterConverter"))
                .addMember("value", "$T.class", ClassName.bestGuess(converters.get(option.name()))).build());
        }
        field.addAnnotation(specified(declared));
        if (declared.required()) {
            field.addAnnotation(ClassName.get(ANNOTATIONS, "Required"));
        }
        if (declared.secret()) {
            field.addAnnotation(ClassName.get(ANNOTATIONS, "Secret"));
        }
        if (declared.defaultValueIn(LANGUAGE) != null) {
            field.addAnnotation(defaultValue(declared));
            // ConfigurationFactory sets the default from the annotation; the initializer gives a configuration
            // created with 'new' the same values, as a hand-written one with initializers has.
            field.initializer(initializer(declared, type));
        }
        field.addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "Description"))
            .addMember("value", "$S", description(spec, driver, option)).build());
        if (declared.since() != null) {
            field.addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "Since"))
                .addMember("value", "$S", declared.since()).build());
        }
        builder.addField(field.build());
        if (declared.type() == OptionsSpec.Type.ENUM) {
            // The values the specification allows. The enum may be hand-written (externalTypes), so the driver's
            // tests compare its constants with this list.
            builder.addField(FieldSpec.builder(ParameterizedTypeName.get(List.class, String.class),
                    declared.name().toUpperCase(Locale.ROOT).replace('-', '_').replace('.', '_') + "_VALUES",
                    Modifier.PUBLIC, Modifier.STATIC, Modifier.FINAL)
                .addJavadoc("The values {@code $L} allows, as the specification lists them.\n", option.name())
                .initializer("$T.of($L)", List.class, CodeBlock.join(
                    declared.valuesIn(LANGUAGE).stream().map(value -> CodeBlock.of("$S", value)).toList(), ", "))
                .build());
        }

        String getterPrefix = declared.type() == OptionsSpec.Type.BOOLEAN ? "is" : "get";
        builder.addMethod(MethodSpec.methodBuilder(getterPrefix + declared.upperIdentifier())
            .addModifiers(Modifier.PUBLIC)
            .returns(type)
            .addStatement("return $N", declared.identifier())
            .build());
        builder.addMethod(MethodSpec.methodBuilder("set" + declared.upperIdentifier())
            .addModifiers(Modifier.PUBLIC)
            .addParameter(type, declared.identifier())
            .addStatement("this.$N = $N", declared.identifier(), declared.identifier())
            .build());
        return type;
    }

    private TypeSpec transportConfigurationClass(OptionsSpec spec, Driver driver, Transport transport) throws GenerationException {
        TransportBase base = transportBase(transport);
        String hand = transportBases.get(transport.code());
        TypeSpec.Builder builder = TypeSpec.classBuilder(transportConfigurationClassName(driver, transport))
            .addModifiers(Modifier.PUBLIC)
            .superclass(hand != null ? ClassName.bestGuess(hand) : base.configurationClass())
            .addJavadoc("The $L transport of {@code $L}.\n\n", transport.code(), driver.code())
            .addJavadoc("Code generated by code-generation. DO NOT EDIT.\n");
        // The options the driver reads through this transport's configuration (written '<transport>.<name>').
        for (Option option : driver.options()) {
            if (option.isIn(LANGUAGE) && transportOf(option, List.of(transport)).isPresent()) {
                addOption(builder, spec, driver, option, withoutPrefix(option, transport));
            }
        }
        if (transport.port() != null) {
            if (!base.hasPort()) {
                throw new GenerationException("Transport '" + transport.code() + "' of '" + driver.code()
                    + "' has no port, so it cannot have a default port");
            }
            builder.addMethod(MethodSpec.methodBuilder("getDefaultPort")
                .addAnnotation(Override.class)
                .addModifiers(Modifier.PUBLIC)
                .returns(int.class)
                .addStatement("return $L", transport.port())
                .build());
        }
        return builder.build();
    }

    private TypeSpec transportsClass(String targetPackage, Driver driver, List<Transport> transports) throws GenerationException {
        ParameterizedTypeName configurationClassType = ParameterizedTypeName.get(ClassName.get(Class.class),
            WildcardTypeName.subtypeOf(TRANSPORT_CONFIGURATION));
        TypeSpec.Builder builder = TypeSpec.classBuilder(classPrefix(driver) + "Transports")
            .addModifiers(Modifier.PUBLIC, Modifier.FINAL)
            .addJavadoc("The transports {@code $L} supports.\n\n", driver.code())
            .addJavadoc("Code generated by code-generation. DO NOT EDIT.\n")
            .addMethod(MethodSpec.constructorBuilder().addModifiers(Modifier.PRIVATE).build());

        MethodSpec.Builder defaultTransport = MethodSpec.methodBuilder("defaultTransportCode")
            .addJavadoc("The transport used when the connection string names none.\n")
            .addModifiers(Modifier.PUBLIC, Modifier.STATIC)
            .returns(ParameterizedTypeName.get(Optional.class, String.class));
        String defaultTransportCode = driver.defaultTransportIn(LANGUAGE);
        if (defaultTransportCode != null
            && transports.stream().anyMatch(transport -> transport.code().equals(defaultTransportCode))) {
            defaultTransport.addStatement("return $T.of($S)", Optional.class, defaultTransportCode);
        } else {
            defaultTransport.addStatement("return $T.empty()", Optional.class);
        }
        builder.addMethod(defaultTransport.build());

        // Every Java driver also accepts the "test" transport, which its unit tests run on.
        List<CodeBlock> codes = new ArrayList<>();
        for (Transport transport : transports) {
            codes.add(CodeBlock.of("$S", transport.code()));
        }
        codes.add(CodeBlock.of("$S", "test"));
        builder.addMethod(MethodSpec.methodBuilder("supportedTransportCodes")
            .addJavadoc("The transports the driver supports, in the order the specification lists them, and {@code test}.\n")
            .addModifiers(Modifier.PUBLIC, Modifier.STATIC)
            .returns(ParameterizedTypeName.get(List.class, String.class))
            .addStatement("return $T.of($L)", List.class, CodeBlock.join(codes, ", "))
            .build());

        MethodSpec.Builder defaultPorts = MethodSpec.methodBuilder("defaultPorts")
            .addJavadoc("The port used for a transport when the connection string names none, empty if it has none.\n")
            .addModifiers(Modifier.PUBLIC, Modifier.STATIC)
            .addParameter(String.class, "transportCode")
            .returns(ParameterizedTypeName.get(Set.class, Integer.class));
        for (Transport transport : transports) {
            if (transport.port() != null) {
                defaultPorts.beginControlFlow("if ($S.equalsIgnoreCase(transportCode))", transport.code())
                    .addStatement("return $T.of($L)", Set.class, transport.port())
                    .endControlFlow();
            }
        }
        builder.addMethod(defaultPorts.addStatement("return $T.of()", Set.class).build());

        MethodSpec.Builder configurationClass = MethodSpec.methodBuilder("configurationClass")
            .addJavadoc("The configuration class of a transport, or {@code null} for a transport the driver does not declare.\n")
            .addModifiers(Modifier.PUBLIC, Modifier.STATIC)
            .addParameter(String.class, "transportCode")
            .returns(configurationClassType);
        for (Transport transport : transports) {
            configurationClass.beginControlFlow("if ($S.equals(transportCode))", transport.code())
                .addStatement("return $T.class", ClassName.get(targetPackage, transportConfigurationClassName(driver, transport)))
                .endControlFlow();
        }
        builder.addMethod(configurationClass.addStatement("return null").build());
        return builder.build();
    }

    /**
     * A converted option is a {@code string} without values and without a default in the specification (its value
     * is text in every language), named in both {@code configurationValueTypes} and {@code configurationConverters}.
     */
    private void checkValueTypes(OptionsSpec spec) throws GenerationException {
        Set<String> named = new TreeSet<>(valueTypes.keySet());
        named.addAll(converters.keySet());
        for (String name : named) {
            if (!valueTypes.containsKey(name) || !converters.containsKey(name)) {
                throw new GenerationException("Option '" + name + "' needs both a configurationValueTypes and a "
                    + "configurationConverters entry");
            }
            List<Option> options = spec.drivers().stream()
                .flatMap(driver -> driver.options().stream())
                .filter(option -> option.name().equals(name))
                .toList();
            if (options.isEmpty()) {
                throw new GenerationException("configurationValueTypes names option '" + name + "', which "
                    + spec.sourceName() + " does not declare");
            }
            for (Option option : options) {
                if (option.type() != OptionsSpec.Type.STRING || !option.valuesIn(LANGUAGE).isEmpty()
                    || option.defaultValueIn(LANGUAGE) != null) {
                    throw new GenerationException("Option '" + name + "' is converted to "
                        + valueTypes.get(name) + ", so it has to be a string without values and without a default");
                }
            }
        }
    }

    private TypeName javaType(Option option) throws GenerationException {
        return switch (option.type()) {
            case BOOLEAN -> TypeName.BOOLEAN;
            case INT, DURATION -> TypeName.INT;
            case LONG -> TypeName.LONG;
            case DOUBLE -> TypeName.DOUBLE;
            case STRING -> ClassName.get(String.class);
            case FILE -> ClassName.get(File.class);
            case ENUM -> enumType(option);
        };
    }

    private TypeName enumType(Option option) throws GenerationException {
        // The Java enum is hand-written, or generated from the mspec; either way the generator is told which
        // class it is, and a test of the driver compares its constants with the generated list of values.
        String external = externalTypes.get(option.enumName());
        if (external != null) {
            return ClassName.bestGuess(external);
        }
        throw new GenerationException("Option '" + option.name() + "' uses the enum " + option.enumName()
            + ": name its Java class in the externalTypes option of the generator");
    }

    /**
     * {@code @Specified}, which every option of a specification carries: {@code ConfigurationFactory} then reads its
     * value as the specification spells it (a boolean is {@code true} or {@code false}, a number has no exponent) and
     * refuses one outside its range or values, as PLC4Go's generated parser does. A range end is written only where
     * the specification has one; without it the field's type is the limit, as it is Go's.
     */
    private static AnnotationSpec specified(Option option) {
        AnnotationSpec.Builder specified = AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "Specified"));
        if (option.range() != null && option.range().min() != null) {
            specified.addMember("min", longLiteral(option.range().min()));
        }
        if (option.range() != null && option.range().max() != null) {
            specified.addMember("max", longLiteral(option.range().max()));
        }
        if (option.type() == OptionsSpec.Type.ENUM
            || (option.type() == OptionsSpec.Type.STRING && !option.valuesIn(LANGUAGE).isEmpty())) {
            List<String> values = option.valuesIn(LANGUAGE);
            if (values.size() == 1) {
                specified.addMember("values", "$S", values.get(0));
            } else {
                specified.addMember("values", "{$L}", CodeBlock.join(
                    values.stream().map(value -> CodeBlock.of("$S", value)).toList(), ", "));
            }
        }
        return specified.build();
    }

    private static CodeBlock longLiteral(long value) {
        return (value >= Integer.MIN_VALUE && value <= Integer.MAX_VALUE)
            ? CodeBlock.of("$L", value) : CodeBlock.of("$LL", value);
    }

    private AnnotationSpec defaultValue(Option option) {
        String value = option.defaultValueIn(LANGUAGE);
        return switch (option.type()) {
            case BOOLEAN -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "BooleanDefaultValue"))
                .addMember("value", "$L", value.toLowerCase(Locale.ROOT)).build();
            case INT, DURATION -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "IntDefaultValue"))
                .addMember("value", "$L", value).build();
            case LONG -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "LongDefaultValue"))
                .addMember("value", "$LL", value).build();
            // '3000000000' is not an int literal: a whole number is written as a double one.
            case DOUBLE -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "DoubleDefaultValue"))
                .addMember("value", "$L", value.contains(".") ? value : value + ".0").build();
            case STRING, FILE, ENUM -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "StringDefaultValue"))
                .addMember("value", "$S", value).build();
        };
    }

    private static CodeBlock initializer(Option option, TypeName type) {
        String value = option.defaultValueIn(LANGUAGE);
        return switch (option.type()) {
            case BOOLEAN -> CodeBlock.of("$L", value.toLowerCase(Locale.ROOT));
            case INT, DURATION -> CodeBlock.of("$L", value);
            case LONG -> CodeBlock.of("$LL", value);
            case DOUBLE -> CodeBlock.of("$L", value.contains(".") ? value : value + ".0");
            case STRING -> CodeBlock.of("$S", value);
            case FILE -> CodeBlock.of("new $T($S)", File.class, value);
            case ENUM -> CodeBlock.of("$T.$L", type, value);
        };
    }

    /**
     * The description, followed by the languages that have the driver but do not implement the option, so the
     * docs table, which is generated from the Java annotations, shows it.
     */
    private static String description(OptionsSpec spec, Driver driver, Option option) {
        StringBuilder description = new StringBuilder(option.docText());
        for (String language : spec.languages().stream().filter(driver::isIn).toList()) {
            option.notInReason(language).ifPresent(reason ->
                description.append("\nNot available in ").append(language).append(": ").append(reason));
        }
        return description.toString();
    }

    private TransportBase transportBase(Transport transport) throws GenerationException {
        TransportBase base = TRANSPORTS.get(transport.code());
        if (base == null) {
            throw new GenerationException("Transport '" + transport.code() + "' has no known Java configuration "
                + "class; the generator knows " + new ArrayList<>(TRANSPORTS.keySet()));
        }
        return base;
    }

    private String configurationClassName(Driver driver) {
        return classNames.getOrDefault(driver.code(), driver.camelName() + "Configuration");
    }

    private String transportConfigurationClassName(Driver driver, Transport transport) throws GenerationException {
        // Named after the transport's own class (ModbusTcp + PskTlsTransportConfiguration), as the hand-written
        // classes were.
        return classPrefix(driver) + transportBase(transport).configurationClass().simpleName();
    }

    /**
     * The prefix of a driver's transport configuration classes and its {@code Transports} class: the code in upper
     * camel case, unless {@code configurationClassPrefixes} names another (KNXnet/IP keeps {@code KnxNetIp}, where
     * its code {@code knxnet-ip} gives {@code KnxnetIp}).
     */
    private String classPrefix(Driver driver) {
        return classPrefixes.getOrDefault(driver.code(), driver.camelName());
    }

    private static String fileName(OptionsSpec spec) {
        String name = spec.sourceName();
        return name.substring(name.lastIndexOf('/') + 1);
    }

    private void write(String targetPackage, TypeSpec type) throws GenerationException {
        try {
            JavaFile.builder(targetPackage, type)
                .addFileComment(APACHE_LICENSE_HEADER)
                .skipJavaLangImports(true)
                .build()
                .writeTo(outputRootDir);
        } catch (IOException e) {
            throw new GenerationException("Error writing " + targetPackage + "." + type.name(), e);
        }
    }

}
