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
import org.apache.plc4x.plugins.codegenerator.types.definitions.EnumTypeDefinition;
import org.apache.plc4x.plugins.codegenerator.types.definitions.TypeDefinition;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import javax.lang.model.element.Modifier;
import java.io.File;
import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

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
        "serial", new TransportBase(ClassName.get("org.apache.plc4x.java.transport.serial.config", "SerialTransportConfiguration"), false));

    private final File outputRootDir;
    private final String protocolName;
    private final Map<String, TypeDefinition> types;
    private final Map<String, String> externalTypes;
    private final Map<String, String> packages;

    /**
     * @param outputRootDir the source root to write to
     * @param protocolName  the protocol's name
     * @param types         the protocol's mspec types, to find the enums the options use
     * @param externalTypes hand-written types by name, for enums the mspec does not declare
     * @param packages      the package of each driver's classes, by driver code
     */
    public ConfigurationGenerator(File outputRootDir, String protocolName, Map<String, TypeDefinition> types,
                                  Map<String, String> externalTypes, Map<String, String> packages) {
        this.outputRootDir = outputRootDir;
        this.protocolName = protocolName;
        this.types = types;
        this.externalTypes = externalTypes == null ? Map.of() : externalTypes;
        this.packages = packages == null ? Map.of() : packages;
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
        for (Driver driver : spec.drivers()) {
            String targetPackage = packages.getOrDefault(driver.code(),
                "org.apache.plc4x.java." + protocolName.replace("-", "") + ".configuration");
            LOGGER.info("Generating the configuration of {} into {}", driver.code(), targetPackage);
            write(targetPackage, configurationClass(spec, driver));
            List<Transport> transports = driver.transportsIn(LANGUAGE);
            for (Transport transport : transports) {
                write(targetPackage, transportConfigurationClass(driver, transport));
            }
            write(targetPackage, transportsClass(targetPackage, driver, transports));
        }
    }

    private TypeSpec configurationClass(OptionsSpec spec, Driver driver) throws GenerationException {
        String className = configurationClassName(driver);
        TypeSpec.Builder builder = TypeSpec.classBuilder(className)
            .addModifiers(Modifier.PUBLIC)
            .addSuperinterface(CONFIGURATION)
            .addJavadoc("The connection options of {@code $L}.\n\n", driver.code())
            .addJavadoc("Code generated by code-generation from $L. DO NOT EDIT.\n", fileName(spec));
        CodeBlock.Builder toString = CodeBlock.builder().add("return $S", className + "{");
        boolean first = true;
        for (Option option : driver.options()) {
            if (!option.isIn(LANGUAGE)) {
                continue;
            }
            Optional<OptionsSpec.Deviation> deviation = option.deviationIn(LANGUAGE);
            if (deviation.isPresent() && deviation.get().changesValues()) {
                throw new GenerationException(spec.sourceName() + ": option '" + option.name() + "' has other "
                    + "values, another default or an alias in " + LANGUAGE + ", which this generator does not support yet");
            }
            TypeName type = javaType(option);
            FieldSpec.Builder field = FieldSpec.builder(type, option.identifier(), Modifier.PRIVATE)
                .addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "ConfigurationParameter"))
                    .addMember("value", "$S", option.name()).build());
            if (option.required()) {
                field.addAnnotation(ClassName.get(ANNOTATIONS, "Required"));
            }
            if (option.secret()) {
                field.addAnnotation(ClassName.get(ANNOTATIONS, "Secret"));
            }
            if (option.defaultValue() != null) {
                field.addAnnotation(defaultValue(option));
            }
            field.addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "Description"))
                .addMember("value", "$S", description(spec, option)).build());
            if (option.since() != null) {
                field.addAnnotation(AnnotationSpec.builder(ClassName.get(ANNOTATIONS, "Since"))
                    .addMember("value", "$S", option.since()).build());
            }
            builder.addField(field.build());
            if (option.type() == OptionsSpec.Type.ENUM) {
                // The values the specification allows. The enum may be hand-written (externalTypes), so the driver's
                // tests compare its constants with this list.
                builder.addField(FieldSpec.builder(ParameterizedTypeName.get(List.class, String.class),
                        option.name().toUpperCase(Locale.ROOT).replace('-', '_').replace('.', '_') + "_VALUES",
                        Modifier.PUBLIC, Modifier.STATIC, Modifier.FINAL)
                    .addJavadoc("The values {@code $L} allows, as the specification lists them.\n", option.name())
                    .initializer("$T.of($L)", List.class, CodeBlock.join(
                        option.values().stream().map(value -> CodeBlock.of("$S", value)).toList(), ", "))
                    .build());
            }

            String getterPrefix = option.type() == OptionsSpec.Type.BOOLEAN ? "is" : "get";
            builder.addMethod(MethodSpec.methodBuilder(getterPrefix + option.upperIdentifier())
                .addModifiers(Modifier.PUBLIC)
                .returns(type)
                .addStatement("return $N", option.identifier())
                .build());
            builder.addMethod(MethodSpec.methodBuilder("set" + option.upperIdentifier())
                .addModifiers(Modifier.PUBLIC)
                .addParameter(type, option.identifier())
                .addStatement("this.$N = $N", option.identifier(), option.identifier())
                .build());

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

    private TypeSpec transportConfigurationClass(Driver driver, Transport transport) throws GenerationException {
        TransportBase base = transportBase(transport);
        TypeSpec.Builder builder = TypeSpec.classBuilder(transportConfigurationClassName(driver, transport))
            .addModifiers(Modifier.PUBLIC)
            .superclass(base.configurationClass())
            .addJavadoc("The $L transport of {@code $L}.\n\n", transport.code(), driver.code())
            .addJavadoc("Code generated by code-generation. DO NOT EDIT.\n");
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
        TypeSpec.Builder builder = TypeSpec.classBuilder(driver.camelName() + "Transports")
            .addModifiers(Modifier.PUBLIC, Modifier.FINAL)
            .addJavadoc("The transports {@code $L} supports.\n\n", driver.code())
            .addJavadoc("Code generated by code-generation. DO NOT EDIT.\n")
            .addMethod(MethodSpec.constructorBuilder().addModifiers(Modifier.PRIVATE).build());

        MethodSpec.Builder defaultTransport = MethodSpec.methodBuilder("defaultTransportCode")
            .addJavadoc("The transport used when the connection string names none.\n")
            .addModifiers(Modifier.PUBLIC, Modifier.STATIC)
            .returns(ParameterizedTypeName.get(Optional.class, String.class));
        if (driver.defaultTransport() != null
            && transports.stream().anyMatch(transport -> transport.code().equals(driver.defaultTransport()))) {
            defaultTransport.addStatement("return $T.of($S)", Optional.class, driver.defaultTransport());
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
            .returns(ParameterizedTypeName.get(Set.class, Integer.class))
            .addStatement("$T code = transportCode.toLowerCase($T.ROOT)", String.class, Locale.class);
        for (Transport transport : transports) {
            if (transport.port() != null) {
                defaultPorts.beginControlFlow("if ($S.equals(code))", transport.code())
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
        TypeDefinition mspecType = types.get(option.enumName());
        if (mspecType instanceof EnumTypeDefinition) {
            return ClassName.get("org.apache.plc4x.java." + protocolName.replace("-", "") + ".readwrite", option.enumName());
        }
        String external = externalTypes.get(option.enumName());
        if (external != null) {
            return ClassName.bestGuess(external);
        }
        throw new GenerationException("Option '" + option.name() + "' uses the enum " + option.enumName()
            + ", which the mspec does not declare; name the Java enum in the externalTypes option of the generator");
    }

    private AnnotationSpec defaultValue(Option option) {
        String value = option.defaultValue();
        return switch (option.type()) {
            case BOOLEAN -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "BooleanDefaultValue"))
                .addMember("value", "$L", value.toLowerCase(Locale.ROOT)).build();
            case INT, DURATION -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "IntDefaultValue"))
                .addMember("value", "$L", value).build();
            case LONG -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "LongDefaultValue"))
                .addMember("value", "$LL", value).build();
            case DOUBLE -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "DoubleDefaultValue"))
                .addMember("value", "$L", value).build();
            case STRING, FILE, ENUM -> AnnotationSpec.builder(ClassName.get(DEFAULTS, "StringDefaultValue"))
                .addMember("value", "$S", value).build();
        };
    }

    /**
     * The description, followed by the languages that do not implement the option, so the docs table, which is
     * generated from the Java annotations, shows it.
     */
    private static String description(OptionsSpec spec, Option option) {
        StringBuilder description = new StringBuilder(option.docText());
        for (String language : spec.languages()) {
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

    private static String configurationClassName(Driver driver) {
        return driver.camelName() + "Configuration";
    }

    private String transportConfigurationClassName(Driver driver, Transport transport) throws GenerationException {
        // Named after the transport's own class (ModbusTcp + PskTlsTransportConfiguration), as the hand-written
        // classes were.
        return driver.camelName() + transportBase(transport).configurationClass().simpleName();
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
