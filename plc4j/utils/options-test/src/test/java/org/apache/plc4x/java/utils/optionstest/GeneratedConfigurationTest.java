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
package org.apache.plc4x.java.utils.optionstest;

import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Description;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Since;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;
import org.apache.plc4x.java.utils.testutils.options.SpecifiedOptionsTester;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Arrays;
import java.util.List;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

/**
 * The configuration classes generated from the test protocol's test.options, which uses every part of the
 * options format, used the way a driver uses them: through {@link ConfigurationFactory}.
 */
class GeneratedConfigurationTest {

    private static TestDeviceConfiguration parse(String connectionOptions) {
        return new ConfigurationFactory().createConfiguration(TestDeviceConfiguration.class, connectionOptions);
    }

    @Test
    void aConnectionStringThatSetsOnlyTheRequiredOptionGetsTheDefaults() {
        TestDeviceConfiguration configuration = parse("host=plc");

        assertThat(configuration.getHost()).isEqualTo("plc");
        assertThat(configuration.getRequestTimeout()).isEqualTo(2000);
        assertThat(configuration.getUnit()).isEqualTo(1);
        assertThat(configuration.getOffset()).isEqualTo(-5);
        assertThat(configuration.getCounter()).isEqualTo(10_000_000_000L);
        assertThat(configuration.getScale()).isEqualTo(1.5);
        assertThat(configuration.getLimit()).isEqualTo(3_000_000_000.0);
        assertThat(configuration.isEnabled()).isTrue();
        assertThat(configuration.getName()).isNull();
        assertThat(configuration.getPassword()).isNull();
        assertThat(configuration.getKeyFile()).isNull();
        assertThat(configuration.getLevel()).isEqualTo("low");
        assertThat(configuration.getMode()).isEqualTo(TestMode.SAFE);
        // 'in plc4j default' gives Java its own default; the shared one is 3.
        assertThat(configuration.getRetries()).isEqualTo(5);
        assertThat(configuration.getJavaOnly()).isEqualTo(7);
        assertThat(configuration.getLegacy()).isNull();
    }

    // A configuration created with 'new' instead of by ConfigurationFactory starts from the same defaults.
    @Test
    void aConfigurationCreatedDirectlyHasTheDefaults() {
        TestDeviceConfiguration configuration = new TestDeviceConfiguration();

        assertThat(configuration.getRequestTimeout()).isEqualTo(2000);
        assertThat(configuration.getOffset()).isEqualTo(-5);
        assertThat(configuration.getCounter()).isEqualTo(10000000000L);
        assertThat(configuration.getLimit()).isEqualTo(3000000000.0);
        assertThat(configuration.isEnabled()).isTrue();
        assertThat(configuration.getLevel()).isEqualTo("low");
        assertThat(configuration.getMode()).isEqualTo(TestMode.SAFE);
        assertThat(configuration.getRetries()).isEqualTo(5);
        assertThat(configuration.getName()).isNull();
        assertThat(configuration.getHost()).isNull();
    }

    @Test
    void readsEveryTypeFromAConnectionString() {
        TestDeviceConfiguration configuration = parse("host=plc&request-timeout-ms=250&unit=200&offset=-42"
            + "&counter=12345678901&scale=-0.25&enabled=false&name=line-1&password=hunter2&key-file=/etc/key.pem"
            + "&level=high&mode=FAST&retries=0&java-only=8&legacy=old");

        assertThat(configuration.getRequestTimeout()).isEqualTo(250);
        assertThat(configuration.getUnit()).isEqualTo(200);
        assertThat(configuration.getOffset()).isEqualTo(-42);
        assertThat(configuration.getCounter()).isEqualTo(12_345_678_901L);
        assertThat(configuration.getScale()).isEqualTo(-0.25);
        assertThat(configuration.isEnabled()).isFalse();
        assertThat(configuration.getName()).isEqualTo("line-1");
        assertThat(configuration.getPassword()).isEqualTo("hunter2");
        assertThat(configuration.getKeyFile()).isEqualTo(new File("/etc/key.pem"));
        assertThat(configuration.getLevel()).isEqualTo("high");
        assertThat(configuration.getMode()).isEqualTo(TestMode.FAST);
        assertThat(configuration.getRetries()).isZero();
        assertThat(configuration.getJavaOnly()).isEqualTo(8);
        assertThat(configuration.getLegacy()).isEqualTo("old");
    }

    @Test
    void refusesAConnectionStringWithoutTheRequiredOption() {
        assertThatThrownBy(() -> parse("unit=2"))
            .isInstanceOf(IllegalArgumentException.class)
            .hasMessageContaining("Missing required fields: [host]");
    }

    // What PLC4Go's generated parser refuses (code-generation/language/go/src/test/resources/plc4go), with the
    // option, the value and what is allowed.
    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        "request-timeout-ms=0 | Option 'request-timeout-ms' must be a whole number from 1 to 2147483647, but was '0'",
        "unit=256             | Option 'unit' must be a whole number from 0 to 255, but was '256'",
        "unit=-1              | Option 'unit' must be a whole number from 0 to 255, but was '-1'",
        "offset=-101          | Option 'offset' must be a whole number from -100 to 100, but was '-101'",
        "counter=x            | Option 'counter' must be a whole number from -9223372036854775808 to 9223372036854775807, but was 'x'",
        "scale=1e5            | Option 'scale' must be a decimal number, but was '1e5'",
        "enabled=yes          | Option 'enabled' must be true or false, but was 'yes'",
        "enabled=1            | Option 'enabled' must be true or false, but was '1'",
        "level=medium         | Option 'level' must be one of low, high, max, but was 'medium'",
        // 'mid' and 'DEBUG' are values of plc4go only ('in plc4go values').
        "level=mid            | Option 'level' must be one of low, high, max, but was 'mid'",
        "mode=DEBUG           | Option 'mode' must be one of FAST, SAFE, but was 'DEBUG'",
        "mode=fast            | Option 'mode' must be one of FAST, SAFE, but was 'fast'",
        "retries=11           | Option 'retries' must be a whole number from 0 to 10, but was '11'",
    })
    void refusesAValueTheSpecificationDoesNotAllow(String options, String message) {
        assertThatThrownBy(() -> parse("host=plc&" + options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage(message);
    }

    // 'in plc4j values' gives Java a value plc4go does not have; a string takes its values in any case and keeps them
    // as the specification writes them.
    @Test
    void takesTheValuesOfItsOwnLanguage() throws Exception {
        assertThat(parse("host=plc&level=max").getLevel()).isEqualTo("max");
        assertThat(parse("host=plc&level=HIGH").getLevel()).isEqualTo("high");
        assertThat(field(TestDeviceConfiguration.class, "level").getAnnotation(Specified.class).values())
            .containsExactly("low", "high", "max");
    }

    // Every option, from the generated declarations: a new option of test.options is covered without a new case.
    @Test
    void everyOptionRefusesWhatTheSpecificationForbids() {
        SpecifiedOptionsTester.assertEnforced(TestDeviceConfiguration.class, "", "host=plc");
        SpecifiedOptionsTester.assertEnforced(TestSerialConfiguration.class, "", "host=plc");
        SpecifiedOptionsTester.assertTransportsEnforced(TestDeviceTransports.supportedTransportCodes(),
            TestDeviceTransports::configurationClass);
        SpecifiedOptionsTester.assertTransportsEnforced(TestSerialTransports.supportedTransportCodes(),
            TestSerialTransports::configurationClass);
    }

    @Test
    void neverShowsASecret() throws Exception {
        TestDeviceConfiguration configuration = parse("host=plc&password=hunter2");

        assertThat(configuration.toString())
            .startsWith("TestDeviceConfiguration{")
            .contains("host=plc", "password=<redacted>")
            .doesNotContain("hunter2");
        assertThat(TestDeviceConfiguration.class.getDeclaredField("password").getAnnotation(Secret.class)).isNotNull();
    }

    @Test
    void carriesTheDeclarationsInItsAnnotations() throws Exception {
        assertThat(field(TestDeviceConfiguration.class, "requestTimeout").getAnnotation(ConfigurationParameter.class).value())
            .isEqualTo("request-timeout-ms");
        assertThat(field(TestDeviceConfiguration.class, "requestTimeout").getAnnotation(Since.class).value())
            .isEqualTo("1.1.0");
        assertThat(description(TestDeviceConfiguration.class, "level"))
            .isEqualTo("A string with values, compared without regard to case.\nSecond line of the description.");
        // An option another language lacks says so in the docs, which are generated from this text.
        assertThat(description(TestDeviceConfiguration.class, "javaOnly"))
            .isEqualTo("An option only plc4j has.\nNot available in plc4go: only the Java runtime needs it"
                + "\nNot available in plc4py: only the Java runtime needs it"
                + "\nNot available in plc4net: only the Java runtime needs it");
        assertThat(description(TestDeviceConfiguration.class, "legacy"))
            .isEqualTo("An option plc4go does not have.\nNot available in plc4go: plc4go never had it");
        // An option only Go has is not generated for Java at all.
        assertThat(Arrays.stream(TestDeviceConfiguration.class.getDeclaredFields()).map(Field::getName))
            .doesNotContain("goOnly");
    }

    @Test
    void listsTheValuesOfAnEnumOptionAsTheHandWrittenEnumHasThem() {
        // 'in plc4go values' adds DEBUG for Go only; the Java list is the shared one.
        assertThat(TestDeviceConfiguration.MODE_VALUES).containsExactly("FAST", "SAFE");
        assertThat(Arrays.stream(TestMode.values()).map(Enum::name).toList())
            .isEqualTo(TestDeviceConfiguration.MODE_VALUES);
    }

    @Test
    void anExtendingDriverHasTheInheritedOptionsWithItsOwnDescriptions() throws Exception {
        TestSerialConfiguration configuration = new ConfigurationFactory()
            .createConfiguration(TestSerialConfiguration.class, "host=plc&baud-rate=19200");

        assertThat(configuration.getHost()).isEqualTo("plc");
        assertThat(configuration.getRequestTimeout()).isEqualTo(2000);
        assertThat(configuration.getBaudRate()).isEqualTo(19200);
        assertThat(description(TestSerialConfiguration.class, "requestTimeout"))
            .isEqualTo("How long a request may take, queueing included.");
        List<String> inherited = Arrays.stream(TestDeviceConfiguration.class.getDeclaredFields())
            .filter(field -> field.getAnnotation(ConfigurationParameter.class) != null).map(Field::getName).toList();
        assertThat(Arrays.stream(TestSerialConfiguration.class.getDeclaredFields())
            .filter(field -> field.getAnnotation(ConfigurationParameter.class) != null).map(Field::getName).toList())
            .containsSubsequence(inherited).endsWith("baudRate");
    }

    @Test
    void saysWhichTransportsTheDriverSupportsAndOnWhichPorts() {
        assertThat(TestDeviceTransports.defaultTransportCode()).contains("tcp");
        assertThat(TestDeviceTransports.supportedTransportCodes()).containsExactly("tcp", "udp", "tls", "test");
        assertThat(TestDeviceTransports.defaultPorts("tcp")).containsExactly(1234);
        assertThat(TestDeviceTransports.defaultPorts("UDP")).containsExactly(1235);
        assertThat(TestDeviceTransports.defaultPorts("tls")).containsExactly(1236);
        assertThat(TestDeviceTransports.defaultPorts("serial")).isEmpty();
        assertThat(TestDeviceTransports.defaultPorts(null)).isEmpty();
        assertThat(TestDeviceTransports.configurationClass("tcp")).isEqualTo(TestDeviceTcpTransportConfiguration.class);
        assertThat(TestDeviceTransports.configurationClass("udp")).isEqualTo(TestDeviceUdpTransportConfiguration.class);
        assertThat(TestDeviceTransports.configurationClass("tls")).isEqualTo(TestDeviceTlsTransportConfiguration.class);
        assertThat(TestDeviceTransports.configurationClass("serial")).isNull();
        assertThat(new TestDeviceTcpTransportConfiguration().getDefaultPort()).isEqualTo(1234);
        assertThat(new TestDeviceUdpTransportConfiguration().getDefaultPort()).isEqualTo(1235);
        assertThat(new TestDeviceTlsTransportConfiguration().getDefaultPort()).isEqualTo(1236);

        // Transports are not inherited: the extending driver states its own.
        assertThat(TestSerialTransports.defaultTransportCode()).contains("serial");
        assertThat(TestSerialTransports.supportedTransportCodes()).containsExactly("serial", "udp", "test");
        assertThat(TestSerialTransports.defaultPorts("serial")).isEmpty();
        assertThat(TestSerialTransports.defaultPorts("udp")).containsExactly(1235);
        assertThat(TestSerialTransports.configurationClass("serial")).isEqualTo(TestSerialSerialTransportConfiguration.class);
        assertThat(TestSerialTransports.configurationClass("udp")).isEqualTo(TestSerialUdpTransportConfiguration.class);
        assertThat(TestSerialTransports.configurationClass("tcp")).isNull();
        assertThat(new TestSerialSerialTransportConfiguration()).isNotNull();
        assertThat(new TestSerialUdpTransportConfiguration().getDefaultPort()).isEqualTo(1235);
    }

    @Test
    void everyOptionHasAGetterAndASetterOfItsType() throws Exception {
        for (Class<?> type : List.of(TestDeviceConfiguration.class, TestSerialConfiguration.class)) {
            Object configuration = type.getDeclaredConstructor().newInstance();
            for (Field field : type.getDeclaredFields()) {
                if (field.getAnnotation(ConfigurationParameter.class) == null) {
                    continue;
                }
                String upper = Character.toUpperCase(field.getName().charAt(0)) + field.getName().substring(1);
                Object value = sampleOf(field.getType());
                type.getMethod("set" + upper, field.getType()).invoke(configuration, value);
                Method getter = type.getMethod((field.getType() == boolean.class ? "is" : "get") + upper);
                assertThat(getter.getReturnType()).isEqualTo(field.getType());
                assertThat(getter.invoke(configuration)).as(type.getSimpleName() + "." + field.getName()).isEqualTo(value);
            }
        }
    }

    private static Object sampleOf(Class<?> type) {
        if (type == int.class) {
            return 42;
        }
        if (type == long.class) {
            return 42L;
        }
        if (type == double.class) {
            return 4.2;
        }
        if (type == boolean.class) {
            return true;
        }
        if (type == File.class) {
            return new File("sample");
        }
        if (type == TestMode.class) {
            return TestMode.FAST;
        }
        return "sample";
    }

    private static Field field(Class<?> type, String name) throws NoSuchFieldException {
        return type.getDeclaredField(name);
    }

    private static String description(Class<?> type, String name) throws NoSuchFieldException {
        return field(type, name).getAnnotation(Description.class).value();
    }
}
