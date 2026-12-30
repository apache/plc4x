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

// Code generated from test.options by plc4net-code-gen. DO NOT EDIT.

using System;
using System.Collections.Generic;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers.options;

namespace org.apache.plc4net.test.codegen.options
{
    /// <summary>What test.options declares beyond the options of one driver.</summary>
    public static class TestOptionsSpecification
    {
        /// <summary>The SHA-256 of test.options (UTF-8, LF line breaks) this code was generated from.</summary>
        public const string Sha256 = "c8656068711d08d487ae5bed4027d773f97a7545f24255da8ca861699ce88050";

        /// <summary>The drivers of the specification plc4net does not have, with the reason.</summary>
        public static readonly IReadOnlyDictionary<string, string> DriversNotHere = new Dictionary<string, string>
        {
        };
    }

    /// <summary>A value of an option of type enum TestMode.</summary>
    public enum TestMode
    {
        /// <summary><c>FAST</c></summary>
        Fast,
        /// <summary><c>SAFE</c></summary>
        Safe,
    }

    /// <summary>The names of the values of TestMode in a connection string.</summary>
    public static class TestModeNames
    {
        /// <summary>The values as the specification writes them, in its order.</summary>
        public static readonly IReadOnlyList<string> All = new[] { "FAST", "SAFE" };

        /// <summary>The value as a connection string writes it.</summary>
        public static string Name(this TestMode value) => value switch
        {
            TestMode.Fast => "FAST",
            TestMode.Safe => "SAFE",
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };

        /// <summary>The value a connection string names, exactly as the specification writes it.</summary>
        public static TestMode Parse(string option, string value) => OptionParsers.ParseEnum(option, value, "FAST", "SAFE") switch
        {
            "FAST" => TestMode.Fast,
            "SAFE" => TestMode.Safe,
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };
    }

    /// <summary>The connection options of test-device.</summary>
    public sealed record TestDeviceOptions
    {
        /// <summary>
        /// <c>request-timeout-ms</c> (since 1.1.0):
        /// How long a request may take.
        /// </summary>
        public TimeSpan RequestTimeout { get; init; } = TimeSpan.FromMilliseconds(2000);

        /// <summary>
        /// <c>unit</c>:
        /// An unsigned int: the generated Go field is the smallest type that holds the range.
        /// </summary>
        public byte Unit { get; init; } = 1;

        /// <summary>
        /// <c>offset</c>:
        /// A signed int.
        /// </summary>
        public int Offset { get; init; } = -5;

        /// <summary>
        /// <c>counter</c>:
        /// A long.
        /// </summary>
        public long Counter { get; init; } = 10000000000;

        /// <summary>
        /// <c>scale</c>:
        /// A double.
        /// </summary>
        public double Scale { get; init; } = 1.5;

        /// <summary>
        /// <c>limit</c>:
        /// A double with a whole default that is no int.
        /// </summary>
        public double Limit { get; init; } = 3000000000.0;

        /// <summary>
        /// <c>enabled</c>:
        /// A boolean.
        /// </summary>
        public bool Enabled { get; init; } = true;

        /// <summary>
        /// <c>name</c>:
        /// A string without a default.
        /// </summary>
        public string? Name { get; init; }

        /// <summary>
        /// <c>password</c>:
        /// A secret.
        /// </summary>
        public string? Password { get; init; }

        /// <summary>
        /// <c>host</c>:
        /// A required option.
        /// </summary>
        public string? Host { get; init; }

        /// <summary>
        /// <c>key-file</c>:
        /// A file.
        /// </summary>
        public string? KeyFile { get; init; }

        /// <summary>
        /// <c>level</c>:
        /// A string with values, compared without regard to case.<br/>
        /// Second line of the description.
        /// </summary>
        public string Level { get; init; } = "low";

        /// <summary>
        /// <c>mode</c>:
        /// An enum.
        /// </summary>
        public TestMode Mode { get; init; } = TestMode.Safe;

        /// <summary>
        /// <c>retries</c>:
        /// Another default in one language.
        /// </summary>
        public byte Retries { get; init; } = 3;

        /// <summary>
        /// <c>legacy</c>:
        /// An option plc4go does not have.
        /// </summary>
        public string? Legacy { get; init; }

        /// <summary>Reads the options of test-device through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static TestDeviceOptions Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new TestDeviceOptions();
            string? value;
            value = reader.Get("request-timeout-ms");
            if (value != null)
            {
                result = result with { RequestTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("request-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("unit");
            if (value != null)
            {
                result = result with { Unit = (byte)OptionParsers.ParseUnsigned("unit", value, 0, 255) };
            }
            value = reader.Get("offset");
            if (value != null)
            {
                result = result with { Offset = (int)OptionParsers.ParseSigned("offset", value, -100L, 100L) };
            }
            value = reader.Get("counter");
            if (value != null)
            {
                result = result with { Counter = (long)OptionParsers.ParseSigned("counter", value, -9223372036854775808L, 9223372036854775807L) };
            }
            value = reader.Get("scale");
            if (value != null)
            {
                result = result with { Scale = OptionParsers.ParseDouble("scale", value) };
            }
            value = reader.Get("limit");
            if (value != null)
            {
                result = result with { Limit = OptionParsers.ParseDouble("limit", value) };
            }
            value = reader.Get("enabled");
            if (value != null)
            {
                result = result with { Enabled = OptionParsers.ParseBoolean("enabled", value) };
            }
            value = reader.Get("name");
            if (value != null)
            {
                result = result with { Name = value };
            }
            value = reader.Get("password");
            if (value != null)
            {
                result = result with { Password = value };
            }
            value = reader.Get("host");
            if (value != null)
            {
                result = result with { Host = value };
            }
            else
            {
                throw new PlcConnectionException("host is required");
            }
            value = reader.Get("key-file");
            if (value != null)
            {
                result = result with { KeyFile = value };
            }
            value = reader.Get("level");
            if (value != null)
            {
                result = result with { Level = OptionParsers.ParseChoice("level", value, "low", "high") };
            }
            value = reader.Get("mode");
            if (value != null)
            {
                result = result with { Mode = TestModeNames.Parse("mode", value) };
            }
            value = reader.Get("retries");
            if (value != null)
            {
                result = result with { Retries = (byte)OptionParsers.ParseUnsigned("retries", value, 0, 10) };
            }
            value = reader.Get("legacy");
            if (value != null)
            {
                result = result with { Legacy = value };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"TestDeviceOptions {{ RequestTimeout = {RequestTimeout}, Unit = {Unit}, Offset = {Offset}, Counter = {Counter}, Scale = {Scale}, Limit = {Limit}, Enabled = {Enabled}, Name = {Name}, Password = <redacted>, Host = {Host}, KeyFile = {KeyFile}, Level = {Level}, Mode = {Mode}, Retries = {Retries}, Legacy = {Legacy} }}";

        /// <summary>The options the specification declares for test-device, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("request-timeout-ms", "duration", Default: "2000"),
            new OptionDeclaration("unit", "int", Default: "1"),
            new OptionDeclaration("offset", "int", Default: "-5"),
            new OptionDeclaration("counter", "long", Default: "10000000000"),
            new OptionDeclaration("scale", "double", Default: "1.5"),
            new OptionDeclaration("limit", "double", Default: "3000000000"),
            new OptionDeclaration("enabled", "boolean", Default: "true"),
            new OptionDeclaration("name", "string"),
            new OptionDeclaration("password", "string", Secret: true),
            new OptionDeclaration("host", "string", Required: true),
            new OptionDeclaration("key-file", "file"),
            new OptionDeclaration("level", "string", Default: "low"),
            new OptionDeclaration("mode", "enum", Default: "SAFE"),
            new OptionDeclaration("retries", "int", Default: "3"),
            new OptionDeclaration("java-only", "int", Default: "7", NotHere: "only the Java runtime needs it"),
            new OptionDeclaration("go-only", "boolean", Default: "false", NotHere: "only the Go runtime needs it"),
            new OptionDeclaration("legacy", "string"),
        };

        /// <summary>The transports the specification declares for test-device, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("tcp", Port: 1234),
            new TransportDeclaration("udp", Port: 1235),
            new TransportDeclaration("tls", Port: 1236, NotHere: "only plc4j has a TLS transport"),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "tcp";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["tcp"] = 1234,
            ["udp"] = 1235,
        };
    }

    /// <summary>The connection options of test-serial.</summary>
    public sealed record TestSerialOptions
    {
        /// <summary>
        /// <c>request-timeout-ms</c> (since 1.1.0):
        /// How long a request may take, queueing included.
        /// </summary>
        public TimeSpan RequestTimeout { get; init; } = TimeSpan.FromMilliseconds(2000);

        /// <summary>
        /// <c>unit</c>:
        /// An unsigned int: the generated Go field is the smallest type that holds the range.
        /// </summary>
        public byte Unit { get; init; } = 1;

        /// <summary>
        /// <c>offset</c>:
        /// A signed int.
        /// </summary>
        public int Offset { get; init; } = -5;

        /// <summary>
        /// <c>counter</c>:
        /// A long.
        /// </summary>
        public long Counter { get; init; } = 10000000000;

        /// <summary>
        /// <c>scale</c>:
        /// A double.
        /// </summary>
        public double Scale { get; init; } = 1.5;

        /// <summary>
        /// <c>limit</c>:
        /// A double with a whole default that is no int.
        /// </summary>
        public double Limit { get; init; } = 3000000000.0;

        /// <summary>
        /// <c>enabled</c>:
        /// A boolean.
        /// </summary>
        public bool Enabled { get; init; } = true;

        /// <summary>
        /// <c>name</c>:
        /// A string without a default.
        /// </summary>
        public string? Name { get; init; }

        /// <summary>
        /// <c>password</c>:
        /// A secret.
        /// </summary>
        public string? Password { get; init; }

        /// <summary>
        /// <c>host</c>:
        /// A required option.
        /// </summary>
        public string? Host { get; init; }

        /// <summary>
        /// <c>key-file</c>:
        /// A file.
        /// </summary>
        public string? KeyFile { get; init; }

        /// <summary>
        /// <c>level</c>:
        /// A string with values, compared without regard to case.<br/>
        /// Second line of the description.
        /// </summary>
        public string Level { get; init; } = "low";

        /// <summary>
        /// <c>mode</c>:
        /// An enum.
        /// </summary>
        public TestMode Mode { get; init; } = TestMode.Safe;

        /// <summary>
        /// <c>retries</c>:
        /// Another default in one language.
        /// </summary>
        public byte Retries { get; init; } = 3;

        /// <summary>
        /// <c>legacy</c>:
        /// An option plc4go does not have.
        /// </summary>
        public string? Legacy { get; init; }

        /// <summary>
        /// <c>baud-rate</c>:
        /// An option of the extending driver only.
        /// </summary>
        public int BaudRate { get; init; } = 9600;

        /// <summary>Reads the options of test-serial through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static TestSerialOptions Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new TestSerialOptions();
            string? value;
            value = reader.Get("request-timeout-ms");
            if (value != null)
            {
                result = result with { RequestTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("request-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("unit");
            if (value != null)
            {
                result = result with { Unit = (byte)OptionParsers.ParseUnsigned("unit", value, 0, 255) };
            }
            value = reader.Get("offset");
            if (value != null)
            {
                result = result with { Offset = (int)OptionParsers.ParseSigned("offset", value, -100L, 100L) };
            }
            value = reader.Get("counter");
            if (value != null)
            {
                result = result with { Counter = (long)OptionParsers.ParseSigned("counter", value, -9223372036854775808L, 9223372036854775807L) };
            }
            value = reader.Get("scale");
            if (value != null)
            {
                result = result with { Scale = OptionParsers.ParseDouble("scale", value) };
            }
            value = reader.Get("limit");
            if (value != null)
            {
                result = result with { Limit = OptionParsers.ParseDouble("limit", value) };
            }
            value = reader.Get("enabled");
            if (value != null)
            {
                result = result with { Enabled = OptionParsers.ParseBoolean("enabled", value) };
            }
            value = reader.Get("name");
            if (value != null)
            {
                result = result with { Name = value };
            }
            value = reader.Get("password");
            if (value != null)
            {
                result = result with { Password = value };
            }
            value = reader.Get("host");
            if (value != null)
            {
                result = result with { Host = value };
            }
            else
            {
                throw new PlcConnectionException("host is required");
            }
            value = reader.Get("key-file");
            if (value != null)
            {
                result = result with { KeyFile = value };
            }
            value = reader.Get("level");
            if (value != null)
            {
                result = result with { Level = OptionParsers.ParseChoice("level", value, "low", "high") };
            }
            value = reader.Get("mode");
            if (value != null)
            {
                result = result with { Mode = TestModeNames.Parse("mode", value) };
            }
            value = reader.Get("retries");
            if (value != null)
            {
                result = result with { Retries = (byte)OptionParsers.ParseUnsigned("retries", value, 0, 10) };
            }
            value = reader.Get("legacy");
            if (value != null)
            {
                result = result with { Legacy = value };
            }
            value = reader.Get("baud-rate");
            if (value != null)
            {
                result = result with { BaudRate = (int)OptionParsers.ParseUnsigned("baud-rate", value, 1, 2147483647) };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"TestSerialOptions {{ RequestTimeout = {RequestTimeout}, Unit = {Unit}, Offset = {Offset}, Counter = {Counter}, Scale = {Scale}, Limit = {Limit}, Enabled = {Enabled}, Name = {Name}, Password = <redacted>, Host = {Host}, KeyFile = {KeyFile}, Level = {Level}, Mode = {Mode}, Retries = {Retries}, Legacy = {Legacy}, BaudRate = {BaudRate} }}";

        /// <summary>The options the specification declares for test-serial, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("request-timeout-ms", "duration", Default: "2000"),
            new OptionDeclaration("unit", "int", Default: "1"),
            new OptionDeclaration("offset", "int", Default: "-5"),
            new OptionDeclaration("counter", "long", Default: "10000000000"),
            new OptionDeclaration("scale", "double", Default: "1.5"),
            new OptionDeclaration("limit", "double", Default: "3000000000"),
            new OptionDeclaration("enabled", "boolean", Default: "true"),
            new OptionDeclaration("name", "string"),
            new OptionDeclaration("password", "string", Secret: true),
            new OptionDeclaration("host", "string", Required: true),
            new OptionDeclaration("key-file", "file"),
            new OptionDeclaration("level", "string", Default: "low"),
            new OptionDeclaration("mode", "enum", Default: "SAFE"),
            new OptionDeclaration("retries", "int", Default: "3"),
            new OptionDeclaration("java-only", "int", Default: "7", NotHere: "only the Java runtime needs it"),
            new OptionDeclaration("go-only", "boolean", Default: "false", NotHere: "only the Go runtime needs it"),
            new OptionDeclaration("legacy", "string"),
            new OptionDeclaration("baud-rate", "int", Default: "9600"),
        };

        /// <summary>The transports the specification declares for test-serial, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("serial"),
            new TransportDeclaration("udp", Port: 1235),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "serial";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["udp"] = 1235,
        };
    }

}
