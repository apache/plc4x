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
package org.apache.plc4x.java.spi.config;

import org.apache.plc4x.java.spi.config.annotations.ComplexConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Required;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Specified;
import org.apache.plc4x.java.spi.config.annotations.defaults.BooleanDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.StringDefaultValue;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
import org.junit.jupiter.params.provider.ValueSource;

import java.io.File;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

/**
 * An option marked {@link Specified}, as the code generated from an options specification marks every option, is
 * read as PLC4Go's generated parser reads it ({@code plc4go/spi/options/Specification.go}): what PLC4Go refuses is
 * refused here, with the option, the value and what is allowed in the message, and what it takes is taken.
 */
class SpecifiedOptionTest {

    enum Mode {FAST, SAFE, DEBUG}

    public static class Options implements Configuration {
        @ConfigurationParameter("timeout-ms")
        @IntDefaultValue(10)
        @Specified(min = 1)
        int timeout;

        @ConfigurationParameter("unit")
        @Specified(min = 0, max = 255)
        int unit;

        @ConfigurationParameter("offset")
        @Specified(min = -100, max = 100)
        int offset;

        @ConfigurationParameter("plain")
        @Specified
        int plain;

        @ConfigurationParameter("counter")
        @Specified
        long counter;

        @ConfigurationParameter("big")
        @Specified(min = 0, max = 4294967295L)
        long big;

        @ConfigurationParameter("small")
        @Specified(min = 0)
        short small;

        @ConfigurationParameter("scale")
        @Specified
        double scale;

        @ConfigurationParameter("enabled")
        @BooleanDefaultValue(true)
        @Specified
        boolean enabled;

        @ConfigurationParameter("level")
        @StringDefaultValue("low")
        @Specified(values = {"low", "HIGH"})
        String level;

        @ConfigurationParameter("mode")
        @StringDefaultValue("SAFE")
        @Specified(values = {"FAST", "SAFE"})
        Mode mode;

        @ConfigurationParameter("name")
        @Specified
        String name;

        @ConfigurationParameter("key")
        @Secret
        @Specified(values = {"alpha", "beta"})
        String key;

        @ConfigurationParameter("path")
        @Specified
        File path;

        @ConfigurationParameter("loose")
        boolean loose;
    }

    public static class WithRequired implements Configuration {
        @ConfigurationParameter("id")
        @Required
        @Specified(min = 0, max = 65535)
        int id;
    }

    public static class Nested implements Configuration {
        @ConfigurationParameter("rack")
        @Specified(min = 0, max = 7)
        int rack;
    }

    public static class Outer implements Configuration {
        @ComplexConfigurationParameter(prefix = "inner", defaultOverrides = {}, requiredOverrides = {})
        Nested inner;
    }

    private static Options parse(String options) {
        return new ConfigurationFactory().createConfiguration(Options.class, options);
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        // The edges of a range, a leading zero, a sign where the range is signed.
        "unit=0          | unit   | 0",
        "unit=255        | unit   | 255",
        "unit=007        | unit   | 7",
        "offset=-100     | offset | -100",
        "offset=%2B100   | offset | 100",
        "offset=-0       | offset | 0",
        "plain=-2147483648 | plain | -2147483648",
        "plain=%2B5      | plain  | 5",
        // A connection string is URL-encoded, so a bare + is a blank, in PLC4Go (url.ParseQuery) too.
        "plain=%2B0      | plain  | 0",
        "timeout-ms=2147483647 | timeout | 2147483647",
        "counter=-9223372036854775808 | counter | -9223372036854775808",
        "big=4294967295  | big    | 4294967295",
        "small=32767     | small  | 32767",
    })
    void takesAWholeNumberInItsRange(String options, String field, String expected) throws Exception {
        Options parsed = parse(options);

        assertThat(String.valueOf(Options.class.getDeclaredField(field).get(parsed))).isEqualTo(expected);
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        "timeout-ms=0      | Option 'timeout-ms' must be a whole number from 1 to 2147483647, but was '0'",
        "timeout-ms=-1     | Option 'timeout-ms' must be a whole number from 1 to 2147483647, but was '-1'",
        "timeout-ms=2147483648 | Option 'timeout-ms' must be a whole number from 1 to 2147483647, but was '2147483648'",
        "unit=256          | Option 'unit' must be a whole number from 0 to 255, but was '256'",
        // ParseUint takes no sign, so neither does a range from 0.
        "unit=%2B1         | Option 'unit' must be a whole number from 0 to 255, but was '+1'",
        "unit=+1           | Option 'unit' must be a whole number from 0 to 255, but was ' 1'",
        "unit=-0           | Option 'unit' must be a whole number from 0 to 255, but was '-0'",
        "unit=0x10         | Option 'unit' must be a whole number from 0 to 255, but was '0x10'",
        "unit=1.0          | Option 'unit' must be a whole number from 0 to 255, but was '1.0'",
        "unit=1_0          | Option 'unit' must be a whole number from 0 to 255, but was '1_0'",
        "unit=%201         | Option 'unit' must be a whole number from 0 to 255, but was ' 1'",
        "unit=1%20         | Option 'unit' must be a whole number from 0 to 255, but was '1 '",
        // Integer.parseInt takes any Unicode digit; ParseUint only ASCII ones.
        "unit=%D9%A3       | Option 'unit' must be a whole number from 0 to 255, but was '\u0663'",
        "offset=101        | Option 'offset' must be a whole number from -100 to 100, but was '101'",
        "offset=-101       | Option 'offset' must be a whole number from -100 to 100, but was '-101'",
        "offset=%2B        | Option 'offset' must be a whole number from -100 to 100, but was '+'",
        "plain=2147483648  | Option 'plain' must be a whole number from -2147483648 to 2147483647, but was '2147483648'",
        "plain=abc         | Option 'plain' must be a whole number from -2147483648 to 2147483647, but was 'abc'",
        "counter=9223372036854775808 | Option 'counter' must be a whole number from -9223372036854775808 to 9223372036854775807, but was '9223372036854775808'",
        "big=4294967296    | Option 'big' must be a whole number from 0 to 4294967295, but was '4294967296'",
        "small=32768       | Option 'small' must be a whole number from 0 to 32767, but was '32768'",
    })
    void refusesAWholeNumberOutsideItsRangeOrSpelledOtherwise(String options, String message) {
        assertThatThrownBy(() -> parse(options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage(message);
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        "enabled=true  | true",
        "enabled=TRUE  | true",
        "enabled=False | false",
        "enabled=false | false",
    })
    void takesTrueOrFalseInAnyCase(String options, boolean expected) {
        assertThat(parse(options).enabled).isEqualTo(expected);
    }

    // Boolean.parseBoolean made every one of these false, so enabled=yes switched an option off.
    @ParameterizedTest(name = "{0}")
    @ValueSource(strings = {"enabled=1", "enabled=0", "enabled=yes", "enabled=no", "enabled=on", "enabled=t",
        "enabled=%20true", "enabled=true%20"})
    void refusesAnyOtherBoolean(String options) {
        String value = java.net.URLDecoder.decode(options.substring("enabled=".length()), java.nio.charset.StandardCharsets.UTF_8);
        assertThatThrownBy(() -> parse(options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage("Option 'enabled' must be true or false, but was '" + value + "'");
    }

    @Test
    void readsAnOptionThatIsNotSpecifiedAsBefore() {
        assertThat(parse("loose=yes").loose).isFalse();
        assertThat(parse("loose=TRUE").loose).isTrue();
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        "scale=1         | 1.0",
        "scale=-0.25     | -0.25",
        "scale=007.50    | 7.5",
    })
    void takesADecimalNumber(String options, double expected) {
        assertThat(parse(options).scale).isEqualTo(expected);
    }

    // Double.parseDouble takes all of these.
    @ParameterizedTest(name = "{0}")
    @ValueSource(strings = {"scale=1e5", "scale=NaN", "scale=Infinity", "scale=0x1p3", "scale=1.", "scale=.5",
        "scale=1.0d", "scale=%201.0", "scale=%2B1.0"})
    void refusesADecimalNumberSpelledOtherwise(String options) {
        assertThatThrownBy(() -> parse(options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessageStartingWith("Option 'scale' must be a decimal number, but was '");
    }

    @Test
    void refusesADecimalNumberTooLargeForADouble() {
        assertThatThrownBy(() -> parse("scale=1" + "0".repeat(400)))
            .isInstanceOf(ConfigurationException.class)
            .hasMessageStartingWith("Option 'scale' must be a decimal number");
    }

    @Test
    void takesTheValuesOfAStringInAnyCaseAndStoresThemAsSpecified() {
        assertThat(parse("level=low").level).isEqualTo("low");
        assertThat(parse("level=LOW").level).isEqualTo("low");
        assertThat(parse("level=high").level).isEqualTo("HIGH");
        assertThat(parse("level=HiGh").level).isEqualTo("HIGH");
    }

    @ParameterizedTest(name = "{0}")
    @ValueSource(strings = {"level=mid", "level=%20low", "level=low%20", "level=lo"})
    void refusesAnyOtherValueOfAString(String options) {
        assertThatThrownBy(() -> parse(options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessageStartingWith("Option 'level' must be one of low, HIGH, but was '");
    }

    @Test
    void takesTheValuesOfAnEnumExactlyAsWritten() {
        assertThat(parse("mode=FAST").mode).isEqualTo(Mode.FAST);
        assertThat(parse("mode=SAFE").mode).isEqualTo(Mode.SAFE);
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', value = {
        "mode=fast  | Option 'mode' must be one of FAST, SAFE, but was 'fast'",
        // The Java enum has DEBUG, the specification does not allow it.
        "mode=DEBUG | Option 'mode' must be one of FAST, SAFE, but was 'DEBUG'",
        "mode=SLOW  | Option 'mode' must be one of FAST, SAFE, but was 'SLOW'",
    })
    void refusesAnyOtherValueOfAnEnum(String options, String message) {
        assertThatThrownBy(() -> parse(options))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage(message);
    }

    @Test
    void neverShowsASecretInTheMessage() {
        assertThat(parse("key=ALPHA").key).isEqualTo("alpha");
        assertThatThrownBy(() -> parse("key=hunter2"))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage("Option 'key' must be one of alpha, beta, but was '<redacted>'")
            .hasMessageNotContaining("hunter2");
    }

    @Test
    void takesAnyTextAndAnyPath() {
        Options parsed = parse("name=%20line%201%20&path=/etc/key.pem");

        assertThat(parsed.name).isEqualTo(" line 1 ");
        assertThat(parsed.path).isEqualTo(new File("/etc/key.pem"));
    }

    // PLC4Go takes an empty value as no value; PLC4J failed with a NullPointerException.
    @ParameterizedTest(name = "{0}")
    @ValueSource(strings = {"timeout-ms=", "timeout-ms", "timeout-ms=&timeout-ms=5", "enabled=&level=&mode=&timeout-ms"})
    void takesTheDefaultForAnEmptyValue(String options) {
        Options parsed = parse(options);

        assertThat(parsed.timeout).isEqualTo(10);
        assertThat(parsed.enabled).isTrue();
        assertThat(parsed.level).isEqualTo("low");
        assertThat(parsed.mode).isEqualTo(Mode.SAFE);
    }

    @Test
    void anEmptyValueOfARequiredOptionIsMissing() {
        assertThatThrownBy(() -> new ConfigurationFactory().createConfiguration(WithRequired.class, "id="))
            .isInstanceOf(IllegalArgumentException.class)
            .hasMessageContaining("Missing required fields: [id]");
        assertThat(new ConfigurationFactory().createConfiguration(WithRequired.class, "id=65535").id).isEqualTo(65535);
    }

    @Test
    void namesTheOptionWithItsPrefix() {
        ConfigurationFactory factory = new ConfigurationFactory();

        assertThatThrownBy(() -> factory.createPrefixedConfiguration(Nested.class, "cotp", "cotp.rack=8"))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage("Option 'cotp.rack' must be a whole number from 0 to 7, but was '8'");
        assertThatThrownBy(() -> factory.createConfiguration(Outer.class, "inner.rack=-1"))
            .isInstanceOf(ConfigurationException.class)
            .hasMessage("Option 'inner.rack' must be a whole number from 0 to 7, but was '-1'");
        assertThat(factory.createPrefixedConfiguration(Nested.class, "cotp.", "cotp.rack=7").rack).isEqualTo(7);
    }
}
