//
// Licensed to the Apache Software Foundation (ASF) under one
// or more contributor license agreements.  See the NOTICE file
// distributed with this work for additional information
// regarding copyright ownership.  The ASF licenses this file
// to you under the Apache License, Version 2.0 (the
// "License"); you may not use this file except in compliance
// with the License.  You may obtain a copy of the License at
//
//      https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.
//

using System;
using System.IO;
using System.Linq;
using org.apache.plc4net.tools.codegen.options;
using Xunit;

namespace org.apache.plc4net.test.codegen
{
    /// <summary>
    /// The .NET reader of the options format accepts and refuses what the Java one
    /// (code-generation/protocol-base-mspec, OptionsParser) does. The cases and the expected messages are those of
    /// the Java OptionsParserTest; keep the two in step. The last tests read the repository's modbus.options and
    /// test.options and compare them with what the Java parser makes of them.
    /// </summary>
    public class OptionsParserTests
    {
        private readonly OptionsParser _sut = new();

        private const string Spec = @"/* A header comment. */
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
";

        [Fact]
        public void Reads_every_part_of_a_declaration()
        {
            var spec = _sut.Parse(Spec, "demo.options");

            Assert.Equal(new[] { "plc4j", "plc4go" }, spec.Languages);
            var tcp = spec.Driver("demo-tcp")!;
            Assert.Equal("tcp", tcp.DefaultTransport);
            Assert.Equal(new[] { "request-timeout-ms", "unit", "order", "password", "host", "flag" },
                tcp.Options.Select(option => option.Name));

            var timeout = tcp.Options[0];
            Assert.Equal(OptionType.Duration, timeout.Type);
            Assert.Equal("5000", timeout.DefaultValue);
            Assert.Equal(1, timeout.Minimum);
            Assert.Equal(int.MaxValue, timeout.Maximum);
            Assert.Equal("requestTimeout", timeout.Identifier);

            var unit = tcp.Options[1];
            Assert.Equal("0.13.0", unit.Since);
            Assert.Equal("First line.\nSecond line.\n", unit.DocText);
            Assert.Equal(255, unit.Maximum);

            var order = tcp.Options[2];
            Assert.Equal(OptionType.Enum, order.Type);
            Assert.Equal("DemoOrder", order.EnumName);
            Assert.Equal(new[] { "BIG", "LITTLE" }, order.Values);

            var password = tcp.Options[3];
            Assert.True(password.Secret);
            Assert.Equal("The driver's password.", password.DocText);

            var host = tcp.Options[4];
            Assert.True(host.Required);
            Assert.True(host.IsIn("plc4j"));
            Assert.False(host.IsIn("plc4go"));
            Assert.Equal("not needed there", host.NotInReason("plc4go"));
            Assert.DoesNotContain("host", tcp.OptionsIn("plc4go").Select(option => option.Name));

            var flag = tcp.Options[5];
            Assert.True(flag.IsIn("plc4go"));
            Assert.Empty(flag.DeviationIn("plc4go")!.Values);

            Assert.Equal(new (string, int?)[] { ("tcp", 502), ("tls", 802) },
                tcp.Transports.Select(transport => (transport.Code, transport.Port)));
            Assert.Equal(new[] { "tcp" }, tcp.TransportsIn("plc4go").Select(transport => transport.Code));
        }

        [Fact]
        public void An_extending_driver_inherits_the_options_but_not_the_transports()
        {
            var serial = _sut.Parse(Spec, "demo.options").Driver("demo-serial")!;

            Assert.Equal(new[] { "request-timeout-ms", "unit", "order", "password", "host", "flag", "baud" },
                serial.Options.Select(option => option.Name));
            Assert.Equal("The timeout, queueing included.", serial.Options[0].DocText);
            Assert.Equal("5000", serial.Options[0].DefaultValue);
            Assert.Equal(new[] { "serial" }, serial.Transports.Select(transport => transport.Code));
            Assert.Equal("DemoSerial", serial.CamelName);
        }

        [Fact]
        public void A_syntax_error_names_file_line_and_column()
        {
            const string spec = "[languages plc4j]\n[options demo\n    [option 'a' int default '1' doc 'A.'\n"
                + "    [option 'b' int doc 'B.']\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "broken.options"));

            Assert.Equal("broken.options", exception.SourceName);
            Assert.Equal(new[] { (4, 6) }, exception.Problems.Select(problem => (problem.Line, problem.Column)));
            Assert.Contains("broken.options:4:6: ", exception.Message);
            Assert.Contains("'option'", exception.Message);
        }

        [Fact]
        public void An_unclosed_string_is_a_syntax_error()
        {
            const string spec = "[languages plc4j]\n[options demo\n    [option 'a int doc 'A.']\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "broken.options"));

            Assert.Contains("broken.options:3:27: string is not closed on its line", exception.Message);
        }

        [Fact]
        public void Reports_every_problem_of_a_declaration_at_once()
        {
            const string spec = "[languages plc4j plc4go]\n[options demo\n    [option 'a' int default 'x' doc 'A.']\n"
                + "    [option 'b' boolean default 'yes' doc 'B.']\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "two.options"));

            Assert.Equal(new[] { (3, 29), (4, 33) },
                exception.Problems.Select(problem => (problem.Line, problem.Column)));
            Assert.StartsWith("2 problems in two.options", exception.Message);
        }

        [Theory]
        [InlineData("[option 'a' int default '300' range '0..255' doc 'A.']", "not a whole number from 0 to 255")]
        [InlineData("[option 'a' enum E values 'X' default 'Y' doc 'A.']", "is not one of")]
        [InlineData("[option 'a' int required default '1' doc 'A.']", "a required option has no default")]
        [InlineData("[option 'a' int default '1']", "has no 'doc'")]
        [InlineData("[option 'timeout' duration default '1' doc 'A.']", "ends in '-ms'")]
        [InlineData("[option 'a' string range '1..2' doc 'A.']", "only an int, a long or a duration has a range")]
        [InlineData("[option 'a' int doc 'A.' [not-in plc4go reason '']]", "every deviation says why")]
        [InlineData("[option 'a' int doc 'A.' [not-in plc4py reason 'no']]", "is not in the 'languages' of this file")]
        [InlineData("[option 'a' int doc 'A.' [only plc4j reason 'x'] [not-in plc4go reason 'y']]", "do not mix")]
        [InlineData("[option 'a' int doc 'A.' [not-in plc4j plc4go reason 'x']]", "no language is left that has it")]
        [InlineData("[option 'a' int doc 'A.' [only plc4j reason 'x'] [in plc4go reason 'y']]", "describes a language that does not have it")]
        [InlineData("[option 'a' integer doc 'A.']", "unknown type 'integer'")]
        [InlineData("[option 'requestTimeout' int doc 'A.']", "is not lower case words")]
        [InlineData("[override 'a' doc 'A.']", "only possible in a driver that extends another")]
        [InlineData("[transport tcp port '70000']", "is not a number from 1 to 65535")]
        [InlineData("[option '2nd-try' int doc 'A.']", "is not lower case words")]
        [InlineData("[option 'a' enum E values 'big-endian' doc 'A.']", "enum value 'big-endian' is not a name")]
        [InlineData("[option 'a-b' int doc 'A.'] [option 'a.b' int doc 'B.']", "would get the same name 'aB'")]
        [InlineData("[option 'class' string doc 'A.']", "would get the name 'class'")]
        [InlineData("[option 'string' string doc 'A.']", "would get the name 'string'")]
        [InlineData("[option 'a' int default '010' doc 'A.']", "'010' is not a whole number")]
        [InlineData("[option 'a' double default '01.5' doc 'A.']", "'01.5' is not a decimal number")]
        [InlineData("[option 'a' string values 'low' 'high' default 'LOW' doc 'A.']", "'LOW' is not one of [low, high], written as listed")]
        [InlineData("[option 'a' string required doc 'A.' [in plc4j default 'x' reason 'r']]", "a required option has no default")]
        [InlineData("[option 'a' file doc 'A.' [in plc4go default '/x' reason 'r']]", "a file option has no default")]
        [InlineData("[option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go values 'X' values 'Y' reason 'r']]", "'values' is given twice")]
        [InlineData("[transport test]", "the 'test' transport is supported by every driver")]
        [InlineData("[option 'a' int doc 'A.' [in plc4go values '1' reason 'x']]", "only an option with values")]
        [InlineData("[option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go values 'Y' reason 'x']]", "give that language its own 'default'")]
        [InlineData("[option 'a' enum E values 'X' 'Y' default 'X' doc 'A.' [in plc4go default 'Z' reason 'x']]", "is not one of")]
        [InlineData("[in plc4go reason 'x']", "a driver can only be 'not-in' or 'only' a language")]
        [InlineData("[transport tcp] [in plc4go default-transport tcp default '1' reason 'x']", "a driver has no 'values' or 'default'")]
        [InlineData("[transport tcp] [option 'a' int doc 'A.' [in plc4go default-transport tcp reason 'x']]", "only a driver has a default transport")]
        [InlineData("[transport tcp] [in plc4go default-transport udp reason 'x']", "default transport 'udp' of plc4go is not one of the transports of 'demo'")]
        [InlineData("[transport tls [not-in plc4go reason 'y']] [in plc4go default-transport tls reason 'x']", "default transport 'tls' of plc4go is not available in plc4go")]
        [InlineData("[not-in plc4go reason 'y'] [transport tcp] [in plc4go default-transport tcp reason 'x']", "describes a language that does not have it")]
        [InlineData("[only plc4j reason 'y'] [transport tcp] [in plc4go default-transport tcp reason 'x']", "describes a language that does not have it")]
        [InlineData("[not-in plc4j plc4go reason 'x']", "no language is left that has it")]
        [InlineData("[only plc4j reason '']", "every deviation says why")]
        [InlineData("[only plc4j reason 'x'] [transport tcp [not-in plc4go reason 'y']]", "'plc4go' does not have driver 'demo'")]
        [InlineData("[not-in plc4go reason 'x'] [option 'a' int doc 'A.' [in plc4go reason 'y']]", "'plc4go' does not have driver 'demo'")]
        public void Refuses_a_contradictory_declaration(string declaration, string expectedMessage)
        {
            var spec = "[languages plc4j plc4go]\n[options demo\n    " + declaration + "\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "bad.options"));

            Assert.Contains("bad.options:3:", exception.Message);
            Assert.Contains(expectedMessage, exception.Message);
        }

        // Java's isBlank counts only Character.isWhitespace as blank, so a non-breaking space is a reason; a tab is not.
        [Fact]
        public void A_reason_is_blank_as_java_counts_blank()
        {
            var spec = _sut.Parse("[languages plc4j plc4go]\n[options demo\n"
                + "    [option 'a' int doc 'A.' [not-in plc4go reason '\u00A0']]\n]\n", "nbsp.options");
            Assert.Equal("\u00A0", spec.Drivers[0].Options[0].NotInReason("plc4go"));

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(
                "[languages plc4j plc4go]\n[options demo\n    [option 'a' int doc 'A.' [not-in plc4go reason '\t']]\n]\n",
                "tab.options"));
            Assert.Contains("every deviation says why", exception.Message);
        }

        [Fact]
        public void A_driver_can_be_missing_from_a_language()
        {
            const string spec = @"[languages plc4j plc4go]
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
";
            var parsed = _sut.Parse(spec, "demo.options");

            var serial = parsed.Driver("demo-serial")!;
            Assert.True(serial.IsIn("plc4j"));
            Assert.False(serial.IsIn("plc4go"));
            Assert.Equal("plc4go has no serial driver", serial.NotInReason("plc4go"));
            Assert.Equal(new[] { "a" }, serial.Options.Select(option => option.Name));
            // Like the transports, which languages have a driver is not inherited.
            Assert.True(parsed.Driver("demo-ascii")!.IsIn("plc4go"));
            Assert.Equal(new[] { "demo-tcp", "demo-ascii" }, parsed.DriversIn("plc4go").Select(driver => driver.Code));
            Assert.Equal(new[] { "demo-tcp", "demo-serial", "demo-ascii" },
                parsed.DriversIn("plc4j").Select(driver => driver.Code));
        }

        [Fact]
        public void The_default_transport_only_has_to_be_in_the_languages_that_have_the_driver()
        {
            const string spec = @"[languages plc4j plc4go]
[options demo default-transport tls
    [only plc4j reason 'plc4go has no such driver']
    [transport tls [only plc4j reason 'plc4go has no TLS transport']]
]
";
            Assert.Equal("tls", _sut.Parse(spec, "demo.options").Driver("demo")!.DefaultTransport);

            var otherwise = spec.Replace("[only plc4j reason 'plc4go has no such driver']", "");
            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(otherwise, "bad.options"));
            Assert.Contains("default transport 'tls' is not available in every language that has 'demo'", exception.Message);
        }

        [Fact]
        public void A_language_can_have_a_default_transport_of_its_own()
        {
            const string spec = @"[languages plc4j plc4go]
[options demo default-transport cotp
    [in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']
    [transport cotp port '102' [not-in plc4go reason 'plc4go has no cotp transport']]
    [transport tcp port '102' [not-in plc4j reason 'plc4j reaches the device through cotp']]
]
";
            var demo = _sut.Parse(spec, "demo.options").Driver("demo")!;

            Assert.Equal("cotp", demo.DefaultTransport);
            Assert.Equal("cotp", demo.DefaultTransportIn("plc4j"));
            Assert.Equal("tcp", demo.DefaultTransportIn("plc4go"));
            // The 'in' says nothing about which languages have the driver.
            Assert.True(demo.IsIn("plc4go"));

            // Without it, the shared default is one plc4go does not have.
            var without = spec.Replace("[in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']", "");
            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(without, "bad.options"));
            Assert.Contains("bad.options:2:33: default transport 'cotp' is not available in every language that has 'demo'", exception.Message);

            var same = spec.Replace("default-transport tcp reason", "default-transport cotp reason")
                .Replace("[not-in plc4go reason 'plc4go has no cotp transport']", "");
            exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(same, "bad.options"));
            Assert.Contains("bad.options:3:34: 'cotp' is the default transport of 'demo' anyway", exception.Message);

            var twice = spec.Replace("[in plc4go default-transport tcp reason", "[in plc4go default-transport tcp default-transport tcp reason");
            exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(twice, "bad.options"));
            Assert.Contains("'default-transport' is given twice", exception.Message);
        }

        // 'only' says which languages have the driver; the own default transport is one of them, and a language the
        // driver is not in needs no default transport, also not the shared one.
        [Fact]
        public void A_language_of_only_can_have_a_default_transport_of_its_own()
        {
            const string spec = @"[languages plc4j plc4go plc4py]
[options demo default-transport cotp
    [only plc4j plc4go reason 'plc4py has no demo driver']
    [in plc4go default-transport tcp reason 'plc4go speaks COTP itself, over tcp']
    [transport cotp port '102' [not-in plc4go reason 'plc4go has no cotp transport']]
    [transport tcp port '102' [not-in plc4j reason 'plc4j reaches the device through cotp']]
]
";
            var demo = _sut.Parse(spec, "demo.options").Driver("demo")!;

            Assert.Equal("cotp", demo.DefaultTransportIn("plc4j"));
            Assert.Equal("tcp", demo.DefaultTransportIn("plc4go"));
            Assert.False(demo.IsIn("plc4py"));
        }

        [Fact]
        public void The_digest_does_not_depend_on_the_line_breaks()
        {
            const string spec = "[languages plc4j]\n[options demo\n    [option 'a' int doc 'A.']\n]\n";

            var digest = _sut.Parse(spec, "demo.options").Sha256;

            Assert.Equal(64, digest.Length);
            Assert.Equal(digest, _sut.Parse(spec.Replace("\n", "\r\n"), "demo.options").Sha256);
            Assert.NotEqual(digest, _sut.Parse(spec.Replace("'A.'", "'B.'"), "demo.options").Sha256);
            Assert.Equal("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", OptionsParser.Sha256("abc"));
        }

        [Fact]
        public void Refuses_an_extends_of_an_unknown_driver()
        {
            var exception = Assert.Throws<OptionsSpecException>(
                () => _sut.Parse("[languages plc4j]\n[options demo extends other\n]\n", "bad.options"));

            Assert.Contains("bad.options:2:23: driver 'other' is not declared in this file", exception.Message);
        }

        [Fact]
        public void Refuses_a_default_transport_that_is_not_supported()
        {
            var exception = Assert.Throws<OptionsSpecException>(
                () => _sut.Parse("[languages plc4j]\n[options demo default-transport udp [transport tcp]]\n", "bad.options"));

            Assert.Contains("bad.options:2:33: default transport 'udp'", exception.Message);
        }

        [Fact]
        public void Refuses_a_file_without_languages()
        {
            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse("[options demo]", "bad.options"));

            Assert.Contains("bad.options:1:2: the file starts with a 'languages' block", exception.Message);
        }

        [Theory]
        [InlineData("[group encoding [option 'a' int doc 'A.']]", "3:6: expected 'option', 'override', 'transport', 'not-in' or 'only', found 'group'")]
        [InlineData("[transport tcp [option 'a' int doc 'A.']]", "3:21: expected 'not-in', 'only' or 'in', found 'option'")]
        [InlineData("[option 'a' int doc 'A.' [in plc4go alias 'b' reason 'x']]", "3:41: expected 'values', 'default', 'default-transport' or 'reason', found 'alias'")]
        public void Refuses_what_is_not_part_of_the_format(string declaration, string expectedMessage)
        {
            var spec = "[languages plc4j plc4go]\n[options demo\n    " + declaration + "\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "bad.options"));

            Assert.Contains("bad.options:" + expectedMessage, exception.Message);
        }

        [Fact]
        public void Reads_the_values_and_the_default_of_a_language()
        {
            const string spec = @"[languages plc4j plc4go]
[options demo
    [option 'mode' enum Mode values 'FAST' 'SAFE' default 'SAFE' doc 'A.'
        [in plc4go values 'FAST' 'SAFE' 'DEBUG' default 'FAST' reason 'plc4go can debug']]
    [option 'retries' int default '3' doc 'B.' [in plc4j default '5' reason 'Java retries more']]
]
";
            var demo = _sut.Parse(spec, "demo.options").Driver("demo")!;

            var mode = demo.Options[0];
            Assert.Equal(new[] { "FAST", "SAFE" }, mode.ValuesIn("plc4j"));
            Assert.Equal(new[] { "FAST", "SAFE", "DEBUG" }, mode.ValuesIn("plc4go"));
            Assert.Equal("SAFE", mode.DefaultValueIn("plc4j"));
            Assert.Equal("FAST", mode.DefaultValueIn("plc4go"));
            var retries = demo.Options[1];
            Assert.Equal("5", retries.DefaultValueIn("plc4j"));
            Assert.Equal("3", retries.DefaultValueIn("plc4go"));
            Assert.Empty(retries.ValuesIn("plc4go"));
        }

        [Fact]
        public void Refuses_a_default_transport_that_a_language_does_not_have()
        {
            const string spec = "[languages plc4j plc4go]\n[options demo default-transport tls\n"
                + "    [transport tls [not-in plc4go reason 'no TLS']]\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "bad.options"));

            Assert.Contains("bad.options:2:33: default transport 'tls' is not available in every language", exception.Message);
        }

        [Fact]
        public void Refuses_a_duration_and_an_int_with_one_identifier()
        {
            const string spec = "[languages plc4j]\n[options demo\n    [option 'timeout-ms' duration doc 'A.']\n"
                + "    [option 'timeout' int doc 'B.']\n]\n";

            var exception = Assert.Throws<OptionsSpecException>(() => _sut.Parse(spec, "bad.options"));

            Assert.Contains("bad.options:4:13: option 'timeout' and option 'timeout-ms' would get the same name 'timeout'",
                exception.Message);
        }

        // ── The repository's files ─────────────────────────────

        [Fact]
        public void Reads_modbus_options_as_the_java_parser_does()
        {
            var spec = ParseRepositoryFile("protocols/modbus/src/main/resources/protocols/modbus/modbus.options");

            Assert.Equal(new[] { "plc4j", "plc4go", "plc4py", "plc4net", "plc4c" }, spec.Languages);
            Assert.Equal(new[] { "modbus-tcp", "modbus-rtu", "modbus-ascii" }, spec.Drivers.Select(driver => driver.Code));
            var options = new[]
            {
                ("request-timeout-ms", OptionType.Duration, "5000", 1L, (long)int.MaxValue),
                ("default-unit-identifier", OptionType.Int, "1", 0L, 255L),
                ("ping-address", OptionType.String, "4x00001:BOOL", int.MinValue, int.MaxValue),
                ("default-payload-byte-order", OptionType.Enum, "BIG_ENDIAN", int.MinValue, int.MaxValue),
                ("max-coils-per-request", OptionType.Int, "2000", 0L, 65535L),
                ("max-registers-per-request", OptionType.Int, "125", 0L, 65535L),
                ("single-coil-write", OptionType.Boolean, "false", int.MinValue, int.MaxValue),
                ("subscription-polling-interval-ms", OptionType.Duration, "1000", 1L, (long)int.MaxValue),
            };
            foreach (var driver in spec.Drivers)
            {
                Assert.Equal(options, driver.Options.Select(option =>
                    (option.Name, option.Type, option.DefaultValue!, option.Minimum, option.Maximum)));
            }
            var tcp = spec.Driver("modbus-tcp")!;
            Assert.Equal("tcp", tcp.DefaultTransport);
            Assert.Equal(new (string, int?)[] { ("tcp", 502), ("tls", 802), ("tls-psk", 802), ("udp", 502) },
                tcp.Transports.Select(transport => (transport.Code, transport.Port)));
            Assert.Equal("Default timeout for all types of requests.", tcp.Options[0].DocText);
            Assert.StartsWith("Default timeout for all types of requests. The timeout covers",
                spec.Driver("modbus-rtu")!.Options[0].DocText);
            Assert.Equal(new[] { "BIG_ENDIAN", "LITTLE_ENDIAN", "BIG_ENDIAN_BYTE_SWAP", "LITTLE_ENDIAN_BYTE_SWAP" },
                tcp.Options[3].Values);
            Assert.Equal("ModbusByteOrder", tcp.Options[3].EnumName);
            Assert.Equal("0.13.0", tcp.Options[3].Since);
            Assert.Equal("1.1.0", tcp.Options[6].Since);
            Assert.Equal("4x00001:BOOL", tcp.Options[2].DefaultValueIn("plc4net"));
            Assert.True(tcp.Options[7].IsIn("plc4net"));
            Assert.All(new[] { "plc4j", "plc4go", "plc4py", "plc4c" },
                language => Assert.False(tcp.Options[7].IsIn(language)));
            Assert.Equal("plc4py connections have no ping yet", tcp.Options[2].NotInReason("plc4py"));
            Assert.All(tcp.Options.Take(7), option => Assert.Equal(
                "plc4c passes no connection-string options to its drivers yet", option.NotInReason("plc4c")));
            Assert.Equal(new[] { "tcp" }, tcp.TransportsIn("plc4c").Select(transport => transport.Code));
            Assert.Equal("plc4c has no Modbus RTU driver", spec.Driver("modbus-rtu")!.NotInReason("plc4c"));
            Assert.Equal("plc4net has no TLS-PSK transport", tcp.Transports[2].NotInReason("plc4net"));
            Assert.Equal("plc4go has no TLS transport", tcp.Transports[1].NotInReason("plc4go"));
            foreach (var code in new[] { "modbus-rtu", "modbus-ascii" })
            {
                var serial = spec.Driver(code)!;
                Assert.Equal("serial", serial.DefaultTransport);
                Assert.False(serial.IsIn("plc4py"));
                Assert.True(serial.IsIn("plc4net"));
                Assert.Equal(new (string, int?)[] { ("serial", null), ("tcp", 502), ("tls", 802), ("tls-psk", 802), ("udp", 502) },
                    serial.Transports.Select(transport => (transport.Code, transport.Port)));
            }
            Assert.Equal(new[] { "modbus-tcp" }, spec.DriversIn("plc4py").Select(driver => driver.Code));
        }

        [Fact]
        public void Reads_s7_options_as_the_java_parser_does()
        {
            var spec = ParseRepositoryFile("protocols/s7/src/main/resources/protocols/s7/s7.options");

            Assert.Equal(new[] { "plc4j", "plc4go", "plc4net", "plc4c" }, spec.Languages);
            var s7 = spec.Driver("s7")!;
            Assert.Equal("cotp", s7.DefaultTransportIn("plc4j"));
            Assert.Equal("tcp", s7.DefaultTransportIn("plc4go"));
            Assert.Equal("cotp", s7.DefaultTransportIn("plc4net"));
            Assert.Equal("tcp", s7.DefaultTransportIn("plc4c"));
            Assert.Equal(new[] { "cotp" }, s7.TransportsIn("plc4net").Select(transport => transport.Code));
            Assert.Equal(new[] { "tcp" }, s7.TransportsIn("plc4c").Select(transport => transport.Code));
            Assert.Empty(s7.OptionsIn("plc4c"));
            Assert.Equal(new[]
                {
                    "pdu-size", "max-amq-caller", "max-amq-callee", "controller-type", "read-timeout-ms",
                    "subscription-polling-interval-ms", "ping-address", "cotp.local-rack", "cotp.local-slot",
                    "cotp.local-device-group", "cotp.remote-rack", "cotp.remote-slot", "cotp.remote-device-group"
                },
                s7.OptionsIn("plc4net").Select(option => option.Name));
            Assert.Equal(new[]
                {
                    "pdu-size", "max-amq-caller", "max-amq-callee", "controller-type", "read-timeout-ms",
                    "cotp.local-rack", "cotp.local-slot", "cotp.local-device-group", "cotp.remote-rack",
                    "cotp.remote-slot", "cotp.remote-device-group"
                },
                s7.OptionsIn("plc4go").Select(option => option.Name));
        }

        [Fact]
        public void Reads_test_options_as_the_java_parser_does()
        {
            var spec = ParseRepositoryFile("code-generation/protocol-test/src/main/resources/protocols/test/test.options");

            var device = spec.Driver("test-device")!;
            Assert.Equal(new[]
                {
                    "request-timeout-ms", "unit", "offset", "counter", "scale", "limit", "enabled", "name", "password",
                    "host", "key-file", "level", "mode", "retries", "java-only", "go-only", "legacy"
                },
                device.Options.Select(option => option.Name));
            Assert.Equal(new[] { OptionType.Duration, OptionType.Int, OptionType.Int, OptionType.Long, OptionType.Double,
                    OptionType.Double, OptionType.Boolean, OptionType.String, OptionType.String, OptionType.String,
                    OptionType.File, OptionType.String, OptionType.Enum, OptionType.Int, OptionType.Int,
                    OptionType.Boolean, OptionType.String },
                device.Options.Select(option => option.Type));
            Assert.Equal(-100, device.Options[2].Minimum);
            Assert.Equal("10000000000", device.Options[3].DefaultValue);
            Assert.True(device.Options[8].Secret);
            Assert.True(device.Options[9].Required);
            Assert.Equal(new[] { "low", "mid", "high" }, device.Options[11].ValuesIn("plc4go"));
            Assert.Equal(new[] { "low", "high" }, device.Options[11].ValuesIn("plc4net"));
            Assert.Equal("FAST", device.Options[12].DefaultValueIn("plc4go"));
            Assert.Equal("SAFE", device.Options[12].DefaultValueIn("plc4net"));
            Assert.Equal("5", device.Options[13].DefaultValueIn("plc4j"));
            Assert.False(device.Options[14].IsIn("plc4net"));
            Assert.False(device.Options[15].IsIn("plc4net"));
            Assert.True(device.Options[16].IsIn("plc4net"));
            Assert.Equal(new (string, int?)[] { ("tcp", 1234), ("udp", 1235), ("tls", 1236) },
                device.Transports.Select(transport => (transport.Code, transport.Port)));
            Assert.Equal(new[] { "tcp", "udp" }, device.TransportsIn("plc4net").Select(transport => transport.Code));

            var serial = spec.Driver("test-serial")!;
            Assert.False(serial.IsIn("plc4py"));
            Assert.True(serial.IsIn("plc4net"));
            Assert.Equal("How long a request may take, queueing included.", serial.Options[0].DocText);
            Assert.Equal("baud-rate", serial.Options.Last().Name);
            Assert.Equal("TestSerial", serial.CamelName);
            Assert.Equal("serial", serial.DefaultTransportIn("plc4net"));
            Assert.Equal("udp", serial.DefaultTransportIn("plc4go"));
        }

        private OptionsSpec ParseRepositoryFile(string path)
        {
            var root = RepoPaths.FindRepoRoot();
            Assert.NotNull(root);
            var file = Path.Combine(root!, path);
            return _sut.Parse(File.ReadAllText(file), Path.GetFileName(file));
        }
    }
}
