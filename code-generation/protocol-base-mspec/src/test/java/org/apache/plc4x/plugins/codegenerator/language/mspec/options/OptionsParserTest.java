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

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Deviation;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Type;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.tuple;
import static org.junit.jupiter.api.Assertions.assertThrows;

class OptionsParserTest {

    final OptionsParser SUT = new OptionsParser();

    private static final String SPEC = """
        /* A header comment. */
        // A line comment.
        [languages plc4j plc4go]

        [options demo-tcp default-transport tcp
            [option 'request-timeout-ms' duration default '5000' range '1..'
                doc 'The timeout.'
            ]
            [option 'unit' int default '1' range '0..255' since '0.13.0'
                doc 'First line.' 'Second line.' ''
            ]
            [option 'order' enum DemoOrder values 'BIG' 'LITTLE' default 'BIG' doc 'The order.']
            [option 'password' string secret doc 'The driver''s password.']
            [option 'host' string required doc 'The host.' [not-in plc4go reason 'not needed there']]
            [option 'flag' boolean default 'false' doc 'A flag.'
                [in plc4go reason 'refuses anything but true and false']
            ]
            [transport tcp port '502']
            [transport tls port '802' [not-in plc4go reason 'no TLS transport']]
        ]

        [options demo-serial extends demo-tcp default-transport serial
            [override 'request-timeout-ms' doc 'The timeout, queueing included.']
            [option 'baud' long default '9600' doc 'Bits per second.']
            [transport serial]
        ]
        """;

    @Test
    void readsEveryPartOfADeclaration() {
        OptionsSpec spec = SUT.parse(SPEC, "demo.options");

        assertThat(spec.languages()).containsExactly("plc4j", "plc4go");
        Driver tcp = spec.driver("demo-tcp").orElseThrow();
        assertThat(tcp.defaultTransport()).isEqualTo("tcp");
        assertThat(tcp.options()).extracting(Option::name)
            .containsExactly("request-timeout-ms", "unit", "order", "password", "host", "flag");

        Option timeout = tcp.options().get(0);
        assertThat(timeout.type()).isEqualTo(Type.DURATION);
        assertThat(timeout.defaultValue()).isEqualTo("5000");
        assertThat(timeout.minimum()).isEqualTo(1);
        assertThat(timeout.maximum()).isEqualTo(Integer.MAX_VALUE);
        assertThat(timeout.identifier()).isEqualTo("requestTimeout");

        Option unit = tcp.options().get(1);
        assertThat(unit.since()).isEqualTo("0.13.0");
        assertThat(unit.docText()).isEqualTo("First line.\nSecond line.\n");
        assertThat(unit.maximum()).isEqualTo(255);

        Option order = tcp.options().get(2);
        assertThat(order.type()).isEqualTo(Type.ENUM);
        assertThat(order.enumName()).isEqualTo("DemoOrder");
        assertThat(order.values()).containsExactly("BIG", "LITTLE");

        Option password = tcp.options().get(3);
        assertThat(password.secret()).isTrue();
        assertThat(password.docText()).isEqualTo("The driver's password.");

        Option host = tcp.options().get(4);
        assertThat(host.required()).isTrue();
        assertThat(host.isIn("plc4j")).isTrue();
        assertThat(host.isIn("plc4go")).isFalse();
        assertThat(host.notInReason("plc4go")).contains("not needed there");
        assertThat(tcp.optionsIn("plc4go")).extracting(Option::name).doesNotContain("host");

        Option flag = tcp.options().get(5);
        assertThat(flag.isIn("plc4go")).isTrue();
        assertThat(flag.deviationIn("plc4go")).map(Deviation::changesValues).contains(false);

        assertThat(tcp.transports()).extracting(OptionsSpec.Transport::code, OptionsSpec.Transport::port)
            .containsExactly(tuple("tcp", 502), tuple("tls", 802));
        assertThat(tcp.transportsIn("plc4go")).extracting(OptionsSpec.Transport::code).containsExactly("tcp");
    }

    @Test
    void anExtendingDriverInheritsTheOptionsButNotTheTransports() {
        Driver serial = SUT.parse(SPEC, "demo.options").driver("demo-serial").orElseThrow();

        assertThat(serial.options()).extracting(Option::name)
            .containsExactly("request-timeout-ms", "unit", "order", "password", "host", "flag", "baud");
        assertThat(serial.options().get(0).docText()).isEqualTo("The timeout, queueing included.");
        assertThat(serial.options().get(0).defaultValue()).isEqualTo("5000");
        assertThat(serial.transports()).extracting(OptionsSpec.Transport::code).containsExactly("serial");
        assertThat(serial.camelName()).isEqualTo("DemoSerial");
    }

    @Test
    void aSyntaxErrorNamesFileLineAndColumn() {
        String spec = """
            [languages plc4j]
            [options demo
                [option 'a' int default '1' doc 'A.'
                [option 'b' int doc 'B.']
            ]
            """;
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "broken.options"));

        assertThat(exception.getSourceName()).isEqualTo("broken.options");
        assertThat(exception.getProblems())
            .extracting(OptionsSpecException.Problem::line, OptionsSpecException.Problem::column)
            .containsExactly(tuple(4, 6));
        assertThat(exception.getMessage()).contains("broken.options:4:6: ").contains("'option'");
    }

    @Test
    void anUnclosedStringIsASyntaxError() {
        String spec = """
            [languages plc4j]
            [options demo
                [option 'a int doc 'A.']
            ]
            """;
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "broken.options"));

        assertThat(exception.getMessage()).contains("broken.options:3:27: string is not closed on its line");
    }

    @Test
    void reportsEveryProblemOfADeclarationAtOnce() {
        String spec = """
            [languages plc4j plc4go]
            [options demo
                [option 'a' int default 'x' doc 'A.']
                [option 'b' boolean default 'yes' doc 'B.']
            ]
            """;
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "two.options"));

        assertThat(exception.getProblems())
            .extracting(OptionsSpecException.Problem::line, OptionsSpecException.Problem::column)
            .containsExactly(tuple(3, 29), tuple(4, 33));
        assertThat(exception.getMessage()).startsWith("2 problems in two.options");
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', textBlock = """
        a default outside the range        | [option 'a' int default '300' range '0..255' doc 'A.']                   | not a whole number from 0 to 255
        a default that is no enum value    | [option 'a' enum E values 'X' default 'Y' doc 'A.']                      | is not one of
        a required option with a default   | [option 'a' int required default '1' doc 'A.']                           | a required option has no default
        an option without doc              | [option 'a' int default '1']                                             | has no 'doc'
        a duration not in milliseconds     | [option 'timeout' duration default '1' doc 'A.']                         | ends in '-ms'
        a range on a string                | [option 'a' string range '1..2' doc 'A.']                                | only an int, a long or a duration has a range
        a deviation without a reason       | [option 'a' int doc 'A.' [not-in plc4go reason '']]                      | every deviation says why
        a deviation for an unlisted lang   | [option 'a' int doc 'A.' [not-in plc4py reason 'no']]                    | is not in the 'languages' of this file
        only and not-in on one option      | [option 'a' int doc 'A.' [only plc4j reason 'x'] [not-in plc4go reason 'y']] | do not mix
        an option no language has          | [option 'a' int doc 'A.' [not-in plc4j plc4go reason 'x']]               | no language is left that has it
        an in for a language without it    | [option 'a' int doc 'A.' [only plc4j reason 'x'] [in plc4go reason 'y']] | describes a language that does not have it
        an unknown type                    | [option 'a' integer doc 'A.']                                            | unknown type 'integer'
        an option name in camel case       | [option 'requestTimeout' int doc 'A.']                                   | is not lower case words
        an override without extends        | [override 'a' doc 'A.']                                                  | only possible in a driver that extends another
        a port out of range                | [transport tcp port '70000']                                             | is not a number from 1 to 65535
        an option name with a leading digit | [option '2nd-try' int doc 'A.']                                         | is not lower case words
        an enum value that is no name      | [option 'a' enum E values 'big-endian' doc 'A.']                         | enum value 'big-endian' is not a name
        two options with one identifier    | [option 'a-b' int doc 'A.'] [option 'a.b' int doc 'B.']                  | would get the same name 'aB'
        a Java keyword as a field          | [option 'class' string doc 'A.']                                            | would get the name 'class'
        the name of the Go String() method | [option 'string' string doc 'A.']                                           | would get the name 'string'
        a leading zero in a default        | [option 'a' int default '010' doc 'A.']                                     | '010' is not a whole number
        a leading zero in a double default | [option 'a' double default '01.5' doc 'A.']                                 | '01.5' is not a decimal number
        a string default spelled otherwise | [option 'a' string values 'low' 'high' default 'LOW' doc 'A.']              | 'LOW' is not one of [low, high], written as listed
        a language default when required   | [option 'a' string required doc 'A.' [in plc4j default 'x' reason 'r']]     | a required option has no default
        a language default for a file      | [option 'a' file doc 'A.' [in plc4go default '/x' reason 'r']]              | a file option has no default
        values given twice in a language   | [option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go values 'X' values 'Y' reason 'r']] | 'values' is given twice
        a declared test transport          | [transport test]                                                         | the 'test' transport is supported by every driver
        other values for an option without | [option 'a' int doc 'A.' [in plc4go values '1' reason 'x']]              | only an option with values
        other values without the default   | [option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go values 'Y' reason 'x']] | give that language its own 'default'
        another default outside the values | [option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go default 'Z' reason 'x']] | is not one of
        a driver that is in a language     | [in plc4go reason 'x']                                                   | a driver can only be 'not-in' or 'only' a language
        a driver default for a language    | [transport tcp] [in plc4go default-transport tcp default '1' reason 'x'] | a driver has no 'values' or 'default'
        an option with a default transport | [transport tcp] [option 'a' int doc 'A.' [in plc4go default-transport tcp reason 'x']] | only a driver has a default transport
        an own default transport undeclared | [transport tcp] [in plc4go default-transport udp reason 'x']            | default transport 'udp' of plc4go is not one of the transports of 'demo'
        an own default transport not there | [transport tls [not-in plc4go reason 'y']] [in plc4go default-transport tls reason 'x'] | default transport 'tls' of plc4go is not available in plc4go
        an own default transport elsewhere | [not-in plc4go reason 'y'] [transport tcp] [in plc4go default-transport tcp reason 'x'] | describes a language that does not have it
        an own default transport not only  | [only plc4j reason 'y'] [transport tcp] [in plc4go default-transport tcp reason 'x'] | describes a language that does not have it
        a driver no language has           | [not-in plc4j plc4go reason 'x']                                         | no language is left that has it
        a driver deviation without reason  | [only plc4j reason '']                                                   | every deviation says why
        a transport where the driver isn't | [only plc4j reason 'x'] [transport tcp [not-in plc4go reason 'y']]       | 'plc4go' does not have driver 'demo'
        an option where the driver isn't   | [not-in plc4go reason 'x'] [option 'a' int doc 'A.' [in plc4go reason 'y']] | 'plc4go' does not have driver 'demo'
        """)
    void refusesAContradictoryDeclaration(String description, String declaration, String expectedMessage) {
        String spec = "[languages plc4j plc4go]\n[options demo\n    " + declaration + "\n]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:3:").contains(expectedMessage);
    }

    @Test
    void aDriverCanBeMissingFromALanguage() {
        String spec = """
            [languages plc4j plc4go]
            [options demo-tcp default-transport tcp
                [option 'a' int default '1' doc 'A.']
                [transport tcp port '1']
            ]
            [options demo-serial extends demo-tcp default-transport serial
                [not-in plc4go reason 'plc4go has no serial driver']
                [transport serial]
                [transport udp [only plc4j reason 'only plc4j has it']]
            ]
            [options demo-ascii extends demo-serial default-transport serial
                [transport serial]
            ]
            """;
        OptionsSpec parsed = SUT.parse(spec, "demo.options");

        Driver serial = parsed.driver("demo-serial").orElseThrow();
        assertThat(serial.isIn("plc4j")).isTrue();
        assertThat(serial.isIn("plc4go")).isFalse();
        assertThat(serial.notInReason("plc4go")).contains("plc4go has no serial driver");
        assertThat(serial.options()).extracting(Option::name).containsExactly("a");
        // Like the transports, which languages have a driver is not inherited.
        assertThat(parsed.driver("demo-ascii").orElseThrow().isIn("plc4go")).isTrue();
        assertThat(parsed.driversIn("plc4go")).extracting(Driver::code).containsExactly("demo-tcp", "demo-ascii");
        assertThat(parsed.driversIn("plc4j")).extracting(Driver::code).containsExactly("demo-tcp", "demo-serial", "demo-ascii");
    }

    @Test
    void theDefaultTransportOnlyHasToBeInTheLanguagesThatHaveTheDriver() {
        String spec = """
            [languages plc4j plc4go]
            [options demo default-transport tls
                [only plc4j reason 'plc4go has no such driver']
                [transport tls [only plc4j reason 'plc4go has no TLS transport']]
            ]
            """;

        assertThat(SUT.parse(spec, "demo.options").driver("demo").orElseThrow().defaultTransport()).isEqualTo("tls");

        String otherwise = spec.replace("[only plc4j reason 'plc4go has no such driver']", "");
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(otherwise, "bad.options"));
        assertThat(exception.getMessage()).contains("default transport 'tls' is not available in every language that has 'demo'");
    }

    @Test
    void aLanguageCanHaveADefaultTransportOfItsOwn() {
        String spec = """
            [languages plc4j plc4go]
            [options demo default-transport cotp
                [in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']
                [transport cotp port '102' [not-in plc4go reason 'plc4go has no cotp transport']]
                [transport tcp port '102' [not-in plc4j reason 'plc4j reaches the device through cotp']]
            ]
            """;
        Driver demo = SUT.parse(spec, "demo.options").driver("demo").orElseThrow();

        assertThat(demo.defaultTransport()).isEqualTo("cotp");
        assertThat(demo.defaultTransportIn("plc4j")).isEqualTo("cotp");
        assertThat(demo.defaultTransportIn("plc4go")).isEqualTo("tcp");
        // The 'in' says nothing about which languages have the driver.
        assertThat(demo.isIn("plc4go")).isTrue();

        // Without it, the shared default is one plc4go does not have.
        String without = spec.replace("[in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']", "");
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(without, "bad.options"));
        assertThat(exception.getMessage()).contains("bad.options:2:33: default transport 'cotp' is not available in every language that has 'demo'");

        String same = spec.replace("default-transport tcp reason", "default-transport cotp reason")
            .replace("[not-in plc4go reason 'plc4go has no cotp transport']", "");
        exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(same, "bad.options"));
        assertThat(exception.getMessage()).contains("bad.options:3:34: 'cotp' is the default transport of 'demo' anyway");

        String twice = spec.replace("[in plc4go default-transport tcp reason", "[in plc4go default-transport tcp default-transport tcp reason");
        exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(twice, "bad.options"));
        assertThat(exception.getMessage()).contains("'default-transport' is given twice");
    }

    // 'only' says which languages have the driver; the own default transport is one of them, and a language the
    // driver is not in needs no default transport, also not the shared one.
    @Test
    void aLanguageOfOnlyCanHaveADefaultTransportOfItsOwn() {
        String spec = """
            [languages plc4j plc4go plc4py]
            [options demo default-transport cotp
                [only plc4j plc4go reason 'plc4py has no demo driver']
                [in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']
                [transport cotp port '102' [not-in plc4go reason 'plc4go has no cotp transport']]
                [transport tcp port '102' [not-in plc4j reason 'plc4j reaches the device through cotp']]
            ]
            """;
        Driver demo = SUT.parse(spec, "demo.options").driver("demo").orElseThrow();

        assertThat(demo.defaultTransportIn("plc4j")).isEqualTo("cotp");
        assertThat(demo.defaultTransportIn("plc4go")).isEqualTo("tcp");
        assertThat(demo.isIn("plc4py")).isFalse();
    }

    @Test
    void theDigestDoesNotDependOnTheLineBreaks() {
        String spec = "[languages plc4j]\n[options demo\n    [option 'a' int doc 'A.']\n]\n";

        String digest = SUT.parse(spec, "demo.options").sha256();

        assertThat(digest).hasSize(64).isEqualTo(SUT.parse(spec.replace("\n", "\r\n"), "demo.options").sha256());
        assertThat(digest).isNotEqualTo(SUT.parse(spec.replace("'A.'", "'B.'"), "demo.options").sha256());
        // What other languages compute over the file: the SHA-256 of its UTF-8 bytes with LF line breaks.
        assertThat(OptionsParser.sha256("abc")).isEqualTo("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad");
    }

    @Test
    void refusesAnExtendsOfAnUnknownDriver() {
        String spec = "[languages plc4j]\n[options demo extends other\n]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:2:23: driver 'other' is not declared in this file");
    }

    @Test
    void refusesADefaultTransportThatIsNotSupported() {
        String spec = "[languages plc4j]\n[options demo default-transport udp [transport tcp]]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:2:33: default transport 'udp'");
    }

    @Test
    void refusesAFileWithoutLanguages() {
        OptionsSpecException exception = assertThrows(OptionsSpecException.class,
            () -> SUT.parse("[options demo]", "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:1:2: the file starts with a 'languages' block");
    }

    @ParameterizedTest(name = "{0}")
    @CsvSource(delimiter = '|', quoteCharacter = '"', textBlock = """
        a group                       | [group encoding [option 'a' int doc 'A.']]                                | 3:6: expected 'option', 'override', 'transport', 'not-in' or 'only', found 'group'
        an option under a transport   | [transport tcp [option 'a' int doc 'A.']]                                 | 3:21: expected 'not-in', 'only' or 'in', found 'option'
        an alias                      | [option 'a' int doc 'A.' [in plc4go alias 'b' reason 'x']]                | 3:41: expected 'values', 'default', 'default-transport' or 'reason', found 'alias'
        """)
    void refusesWhatIsNotPartOfTheFormat(String description, String declaration, String expectedMessage) {
        String spec = "[languages plc4j plc4go]\n[options demo\n    " + declaration + "\n]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:" + expectedMessage);
    }

    @Test
    void readsTheValuesAndTheDefaultOfALanguage() {
        String spec = """
            [languages plc4j plc4go]
            [options demo
                [option 'mode' enum Mode values 'FAST' 'SAFE' default 'SAFE' doc 'A.'
                    [in plc4go values 'FAST' 'SAFE' 'DEBUG' default 'FAST' reason 'plc4go can debug']]
                [option 'retries' int default '3' doc 'B.' [in plc4j default '5' reason 'Java retries more']]
            ]
            """;
        Driver demo = SUT.parse(spec, "demo.options").driver("demo").orElseThrow();

        Option mode = demo.options().get(0);
        assertThat(mode.valuesIn("plc4j")).containsExactly("FAST", "SAFE");
        assertThat(mode.valuesIn("plc4go")).containsExactly("FAST", "SAFE", "DEBUG");
        assertThat(mode.defaultValueIn("plc4j")).isEqualTo("SAFE");
        assertThat(mode.defaultValueIn("plc4go")).isEqualTo("FAST");
        Option retries = demo.options().get(1);
        assertThat(retries.defaultValueIn("plc4j")).isEqualTo("5");
        assertThat(retries.defaultValueIn("plc4go")).isEqualTo("3");
        assertThat(retries.valuesIn("plc4go")).isEmpty();
    }

    @Test
    void refusesADefaultTransportThatALanguageDoesNotHave() {
        String spec = "[languages plc4j plc4go]\n[options demo default-transport tls\n"
            + "    [transport tls [not-in plc4go reason 'no TLS']]\n]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:2:33: default transport 'tls' is not available in every language");
    }

    @Test
    void refusesADurationAndAnIntWithOneIdentifier() {
        String spec = "[languages plc4j]\n[options demo\n    [option 'timeout-ms' duration doc 'A.']\n"
            + "    [option 'timeout' int doc 'B.']\n]\n";
        OptionsSpecException exception = assertThrows(OptionsSpecException.class, () -> SUT.parse(spec, "bad.options"));

        assertThat(exception.getMessage()).contains("bad.options:4:13: option 'timeout' and option 'timeout-ms' would get the same name 'timeout'");
    }
}
