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
using System.Collections.Generic;
using System.IO;
using System.Linq;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers.options;
using org.apache.plc4net.test.codegen.options;
using org.apache.plc4net.tools.codegen.options;
using Xunit;

namespace org.apache.plc4net.test.codegen
{
    /// <summary>
    /// The C# options code generated from test.options (generated/TestOptions.cs), which uses every part of the
    /// format: what it accepts, refuses and declares. The Java, Go and Python generators have the same test on
    /// the same file.
    /// </summary>
    public class GeneratedOptionsTests
    {
        // Too large for a double: Go refuses it, .NET would read infinity.
        private const string Zeros400 = "0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000";

        private static TestDeviceOptions Parse(string parameters) =>
            TestDeviceOptions.Parse(new OptionReader(Parameters(parameters)));

        private static Dictionary<string, string> Parameters(string parameters) =>
            parameters.Split('&', StringSplitOptions.RemoveEmptyEntries)
                .Select(pair => pair.Split('=', 2))
                .ToDictionary(pair => pair[0], pair => pair.Length > 1 ? pair[1] : "", StringComparer.OrdinalIgnoreCase);

        [Fact]
        public void The_defaults_are_those_of_the_specification()
        {
            var options = Parse("host=h");

            Assert.Equal(TimeSpan.FromMilliseconds(2000), options.RequestTimeout);
            Assert.Equal((byte)1, options.Unit);
            Assert.Equal(-5, options.Offset);
            Assert.Equal(10000000000L, options.Counter);
            Assert.Equal(1.5, options.Scale);
            Assert.Equal(3000000000.0, options.Limit);
            Assert.True(options.Enabled);
            Assert.Null(options.Name);
            Assert.Null(options.Password);
            Assert.Null(options.KeyFile);
            Assert.Equal("low", options.Level);
            // plc4go is fast by default; plc4net has the shared default.
            Assert.Equal(TestMode.Safe, options.Mode);
            // plc4j has its own default; plc4net has the shared one.
            Assert.Equal((byte)3, options.Retries);
            Assert.Null(options.Legacy);
        }

        [Fact]
        public void Every_type_is_read()
        {
            var options = Parse("host=h&request-timeout-ms=10&unit=255&offset=-100&counter=-9223372036854775808"
                + "&scale=-0.25&limit=7&enabled=FALSE&name=n&password=p&key-file=/k&level=HIGH&mode=FAST&retries=10"
                + "&legacy=l");

            Assert.Equal(TimeSpan.FromMilliseconds(10), options.RequestTimeout);
            Assert.Equal((byte)255, options.Unit);
            Assert.Equal(-100, options.Offset);
            Assert.Equal(long.MinValue, options.Counter);
            Assert.Equal(-0.25, options.Scale);
            Assert.Equal(7.0, options.Limit);
            Assert.False(options.Enabled);
            Assert.Equal("n", options.Name);
            Assert.Equal("p", options.Password);
            Assert.Equal("/k", options.KeyFile);
            // A choice is matched without regard to case and kept as the specification writes it.
            Assert.Equal("high", options.Level);
            Assert.Equal(TestMode.Fast, options.Mode);
            Assert.Equal("FAST", options.Mode.Name());
            Assert.Equal((byte)10, options.Retries);
            Assert.Equal("l", options.Legacy);
        }

        [Theory]
        [InlineData("request-timeout-ms=0", "request-timeout-ms must be a whole number from 1 to 2147483647. Was 0")]
        [InlineData("unit=256", "unit must be a whole number from 0 to 255. Was 256")]
        [InlineData("unit=-1", "unit must be a whole number from 0 to 255. Was -1")]
        [InlineData("unit=+1", "unit must be a whole number from 0 to 255. Was +1")]
        [InlineData("unit= 1", "unit must be a whole number from 0 to 255. Was  1")]
        [InlineData("offset=101", "offset must be a whole number from -100 to 100. Was 101")]
        [InlineData("counter=9223372036854775808", "counter must be a whole number from -9223372036854775808 to 9223372036854775807. Was 9223372036854775808")]
        [InlineData("scale=1e3", "scale must be a decimal number. Was 1e3")]
        [InlineData("scale=NaN", "scale must be a decimal number. Was NaN")]
        [InlineData("scale=1" + Zeros400, "scale must be a decimal number. Was 1" + Zeros400)]
        [InlineData("enabled=yes", "enabled must be true or false. Was yes")]
        [InlineData("enabled=1", "enabled must be true or false. Was 1")]
        [InlineData("level=mid", "level must be one of low, high. Was mid")]
        [InlineData("mode=fast", "mode must be one of FAST, SAFE. Was fast")]
        [InlineData("mode=DEBUG", "mode must be one of FAST, SAFE. Was DEBUG")]
        [InlineData("retries=11", "retries must be a whole number from 0 to 10. Was 11")]
        public void A_value_the_option_does_not_accept_is_refused_with_the_message_of_plc4go(
            string parameter, string message)
        {
            var exception = Assert.Throws<PlcConnectionException>(() => Parse("host=h&" + parameter));

            Assert.Equal(message, exception.Message);
        }

        [Fact]
        public void A_required_option_must_be_set()
        {
            Assert.Equal("host is required", Assert.Throws<PlcConnectionException>(() => Parse("")).Message);
            Assert.Equal("host is required", Assert.Throws<PlcConnectionException>(() => Parse("host=")).Message);
        }

        [Fact]
        public void An_empty_value_is_the_default()
        {
            Assert.Equal((byte)1, Parse("host=h&unit=").Unit);
        }

        [Fact]
        public void Only_the_options_plc4net_has_are_read()
        {
            var reader = new OptionReader(Parameters("host=h&java-only=1&go-only=true"));

            TestDeviceOptions.Parse(reader);

            Assert.Equal(
                TestDeviceOptions.Declarations.Where(declaration => declaration.NotHere == null)
                    .Select(declaration => declaration.Name).OrderBy(name => name),
                reader.Read.OrderBy(name => name));
        }

        [Fact]
        public void A_secret_is_not_shown()
        {
            var text = Parse("host=h&password=hunter2").ToString();

            Assert.DoesNotContain("hunter2", text);
            Assert.Contains("Password = <redacted>", text);
            Assert.Contains("Host = h", text);
        }

        [Fact]
        public void The_declarations_carry_every_option_and_why_plc4net_lacks_one()
        {
            Assert.Equal(
                new OptionDeclaration("java-only", "int", Default: "7", NotHere: "only the Java runtime needs it"),
                TestDeviceOptions.Declarations.Single(declaration => declaration.Name == "java-only"));
            Assert.Equal(
                new OptionDeclaration("password", "string", Secret: true),
                TestDeviceOptions.Declarations.Single(declaration => declaration.Name == "password"));
            Assert.Equal(
                new OptionDeclaration("host", "string", Required: true),
                TestDeviceOptions.Declarations.Single(declaration => declaration.Name == "host"));
            Assert.Equal(17, TestDeviceOptions.Declarations.Count);
        }

        [Fact]
        public void The_transports_ports_and_default_transport_are_declared()
        {
            Assert.Equal("tcp", TestDeviceOptions.DefaultTransport);
            Assert.Equal(new Dictionary<string, int> { ["tcp"] = 1234, ["udp"] = 1235 }, TestDeviceOptions.DefaultPorts);
            Assert.Equal("only plc4j has a TLS transport",
                TestDeviceOptions.Transports.Single(transport => transport.Code == "tls").NotHere);
            Assert.Equal("serial", TestSerialOptions.DefaultTransport);
            Assert.Equal(new Dictionary<string, int> { ["udp"] = 1235 }, TestSerialOptions.DefaultPorts);
        }

        [Fact]
        public void An_extending_driver_has_the_inherited_options_and_its_own()
        {
            var options = TestSerialOptions.Parse(new OptionReader(Parameters("host=h&baud-rate=19200&unit=3")));

            Assert.Equal(19200, options.BaudRate);
            Assert.Equal((byte)3, options.Unit);
            Assert.Equal(9600, new TestSerialOptions().BaudRate);
            Assert.Empty(TestOptionsSpecification.DriversNotHere);
        }

        [Fact]
        public void The_checked_in_code_is_what_the_generator_makes_of_test_options()
        {
            var root = RepoPaths.FindRepoRoot();
            Assert.NotNull(root);
            var file = Path.Combine(root!, "code-generation", "protocol-test", "src", "main", "resources", "protocols",
                "test", "test.options");
            var spec = new OptionsParser().Parse(File.ReadAllText(file), "test.options");

            Assert.Equal(TestOptionsSpecification.Sha256, spec.Sha256);
            var generated = new CSharpOptionsGenerator(spec, "org.apache.plc4net.test.codegen.options").Generate();
            var checkedIn = File.ReadAllText(Path.Combine(root!, "plc4net", "test", "code-gen-test", "generated",
                "TestOptions.cs")).Replace("\r\n", "\n");
            Assert.Equal(generated, checkedIn);
        }

        [Fact]
        public void A_specification_that_does_not_list_plc4net_is_refused()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4j]\n[options demo\n    [option 'a' int doc 'A.']\n]\n", "demo.options");

            var exception = Assert.Throws<InvalidOperationException>(
                () => new CSharpOptionsGenerator(spec, "demo").Generate());

            Assert.Contains("'plc4net' is not in its 'languages'", exception.Message);
        }

        [Theory]
        [InlineData("parse", "Parse")]
        [InlineData("declarations", "Declarations")]
        [InlineData("demo-options", "DemoOptions")]
        [InlineData("option-parsers", "OptionParsers")]
        [InlineData("time-span", "TimeSpan")]
        public void An_option_named_like_a_member_of_the_record_is_refused(string option, string name)
        {
            var spec = new OptionsParser().Parse(
                $"[languages plc4net]\n[options demo\n    [option '{option}' int doc 'A.']\n]\n", "demo.options");

            var exception = Assert.Throws<InvalidOperationException>(
                () => new CSharpOptionsGenerator(spec, "demo").Generate());

            Assert.Contains($"would get the name '{name}'", exception.Message);
        }

        [Fact]
        public void An_option_named_like_another_options_enum_is_refused()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4net]\n[options demo\n    [option 'mode' enum Level values 'A' doc 'A.']\n"
                + "    [option 'level' int doc 'A.']\n]\n", "demo.options");

            var exception = Assert.Throws<InvalidOperationException>(
                () => new CSharpOptionsGenerator(spec, "demo").Generate());

            Assert.Contains("would get the name 'Level'", exception.Message);
        }

        [Fact]
        public void Two_drivers_with_one_csharp_class_name_are_refused()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4net]\n[options x-1\n    [option 'a' int doc 'A.']\n]\n"
                + "[options x1\n    [option 'a' int doc 'A.']\n]\n", "demo.options");

            var exception = Assert.Throws<InvalidOperationException>(
                () => new CSharpOptionsGenerator(spec, "demo").Generate());

            Assert.Contains("driver 'x1' would get the class name 'X1Options', which driver 'x-1' already has",
                exception.Message);
        }

        // An untyped "new[] { }" does not compile; a driver without transports is valid (they are not inherited).
        [Fact]
        public void A_driver_without_transports_gets_a_typed_empty_array()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4net]\n[options demo\n    [option 'a' int doc 'A.']\n]\n", "demo.options");

            var code = new CSharpOptionsGenerator(spec, "demo").Generate();

            Assert.Contains("Transports = new TransportDeclaration[]\n        {\n        };", code);
            Assert.Contains("Declarations = new OptionDeclaration[]", code);
        }

        // Both are line breaks to C#: raw in a string or a doc comment they end it.
        [Fact]
        public void Unicode_line_separators_are_escaped()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4net]\n[options demo\n    [option 'a' string default 'x\u2028y' doc 'A\u2029B.']\n]\n",
                "demo.options");

            var code = new CSharpOptionsGenerator(spec, "demo").Generate();

            Assert.Contains("\"x\\u2028y\"", code);
            Assert.Contains("A&#x2029;B.", code);
            Assert.DoesNotContain("\u2028", code);
            Assert.DoesNotContain("\u2029", code);
        }

        [Fact]
        public void Plc4net_values_and_default_of_its_own_are_generated()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4j plc4net]\n[options demo\n"
                + "    [option 'mode' enum Mode values 'FAST' 'SAFE' default 'SAFE' doc 'A.'\n"
                + "        [in plc4net values 'FAST' 'SAFE' 'DEBUG' default 'FAST' reason 'it debugs']]\n"
                + "    [option 'retries' int range '0..10' default '3' doc 'B.'\n"
                + "        [in plc4net default '5' reason 'it retries more']]\n]\n", "demo.options");

            var code = new CSharpOptionsGenerator(spec, "demo").Generate();

            Assert.Contains("public enum Mode\n    {\n        /// <summary><c>FAST</c></summary>\n        Fast,", code);
            Assert.Contains("Debug,", code);
            Assert.Contains("public Mode Mode { get; init; } = Mode.Fast;", code);
            Assert.Contains("public byte Retries { get; init; } = 5;", code);
            Assert.Contains("new OptionDeclaration(\"mode\", \"enum\", Default: \"FAST\")", code);
            Assert.Contains("new OptionDeclaration(\"retries\", \"int\", Default: \"5\")", code);
            Assert.Contains("/// plc4net: it debugs", code);
        }

        [Fact]
        public void Two_enum_values_with_one_csharp_name_are_refused()
        {
            var spec = new OptionsParser().Parse(
                "[languages plc4net]\n[options demo\n    [option 'a' enum E values 'A_B' 'A__B' doc 'A.']\n]\n",
                "demo.options");

            var exception = Assert.Throws<InvalidOperationException>(
                () => new CSharpOptionsGenerator(spec, "demo").Generate());

            Assert.Contains("two values of enum 'E' would get the C# name 'AB'", exception.Message);
        }
    }
}
