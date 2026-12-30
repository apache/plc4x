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

// Code generated from modbus.options by plc4net-code-gen. DO NOT EDIT.

using System;
using System.Collections.Generic;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers.options;

namespace org.apache.plc4net.drivers.modbus
{
    /// <summary>What modbus.options declares beyond the options of one driver.</summary>
    public static class ModbusOptionsSpecification
    {
        /// <summary>The SHA-256 of modbus.options (UTF-8, LF line breaks) this code was generated from.</summary>
        public const string Sha256 = "31cf654ca2943d4dcb0db6e0248fe3fba6fd9cc63f7c247a6c177f5ad5f40922";

        /// <summary>The drivers of the specification plc4net does not have, with the reason.</summary>
        public static readonly IReadOnlyDictionary<string, string> DriversNotHere = new Dictionary<string, string>
        {
        };
    }

    /// <summary>A value of an option of type enum ModbusByteOrder.</summary>
    public enum ModbusByteOrder
    {
        /// <summary><c>BIG_ENDIAN</c></summary>
        BigEndian,
        /// <summary><c>LITTLE_ENDIAN</c></summary>
        LittleEndian,
        /// <summary><c>BIG_ENDIAN_BYTE_SWAP</c></summary>
        BigEndianByteSwap,
        /// <summary><c>LITTLE_ENDIAN_BYTE_SWAP</c></summary>
        LittleEndianByteSwap,
    }

    /// <summary>The names of the values of ModbusByteOrder in a connection string.</summary>
    public static class ModbusByteOrderNames
    {
        /// <summary>The values as the specification writes them, in its order.</summary>
        public static readonly IReadOnlyList<string> All = new[] { "BIG_ENDIAN", "LITTLE_ENDIAN", "BIG_ENDIAN_BYTE_SWAP", "LITTLE_ENDIAN_BYTE_SWAP" };

        /// <summary>The value as a connection string writes it.</summary>
        public static string Name(this ModbusByteOrder value) => value switch
        {
            ModbusByteOrder.BigEndian => "BIG_ENDIAN",
            ModbusByteOrder.LittleEndian => "LITTLE_ENDIAN",
            ModbusByteOrder.BigEndianByteSwap => "BIG_ENDIAN_BYTE_SWAP",
            ModbusByteOrder.LittleEndianByteSwap => "LITTLE_ENDIAN_BYTE_SWAP",
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };

        /// <summary>The value a connection string names, exactly as the specification writes it.</summary>
        public static ModbusByteOrder Parse(string option, string value) => OptionParsers.ParseEnum(option, value, "BIG_ENDIAN", "LITTLE_ENDIAN", "BIG_ENDIAN_BYTE_SWAP", "LITTLE_ENDIAN_BYTE_SWAP") switch
        {
            "BIG_ENDIAN" => ModbusByteOrder.BigEndian,
            "LITTLE_ENDIAN" => ModbusByteOrder.LittleEndian,
            "BIG_ENDIAN_BYTE_SWAP" => ModbusByteOrder.BigEndianByteSwap,
            "LITTLE_ENDIAN_BYTE_SWAP" => ModbusByteOrder.LittleEndianByteSwap,
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };
    }

    /// <summary>The connection options of modbus-tcp.</summary>
    public sealed record ModbusTcpOptions
    {
        /// <summary>
        /// <c>request-timeout-ms</c>:
        /// Default timeout for all types of requests.
        /// </summary>
        public TimeSpan RequestTimeout { get; init; } = TimeSpan.FromMilliseconds(5000);

        /// <summary>
        /// <c>default-unit-identifier</c>:
        /// Unit-identifier or slave-id that identifies the target PLC (On RS485 multiple Modbus Devices can be listening). Defaults to 1.
        /// </summary>
        public byte DefaultUnitIdentifier { get; init; } = 1;

        /// <summary>
        /// <c>ping-address</c>:
        /// Simple address, that the driver will use to check, if the connection to a given device is active (Defaults to reading holding-register 1).
        /// </summary>
        public string PingAddress { get; init; } = "4x00001:BOOL";

        /// <summary>
        /// <c>default-payload-byte-order</c> (since 0.13.0):
        /// Default encoding used for transporting register values (Defaults to BIG_ENDIAN).<br/>
        /// Allowed values are: <br/>
        ///  - BIG_ENDIAN<br/>
        ///  - LITTLE_ENDIAN<br/>
        ///  - BIG_ENDIAN_BYTE_SWAP<br/>
        ///  - LITTLE_ENDIAN_BYTE_SWAP
        /// </summary>
        public ModbusByteOrder DefaultPayloadByteOrder { get; init; } = ModbusByteOrder.BigEndian;

        /// <summary>
        /// <c>max-coils-per-request</c> (since 0.13.0):
        /// Maximum number of coils addressable in one request (Defaults to 2000)
        /// plc4net: uses the default for 0 and 2000 for anything above 2000, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxCoilsPerRequest { get; init; } = 2000;

        /// <summary>
        /// <c>max-registers-per-request</c> (since 0.13.0):
        /// Maximum number of registers addressable in one request (Defaults to 125)
        /// plc4net: uses the default for 0 and 125 for anything above 125, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxRegistersPerRequest { get; init; } = 125;

        /// <summary>
        /// <c>single-coil-write</c> (since 1.1.0):
        /// Write a single coil with function code 0x05 (write single coil) instead of 0x0F (write multiple coils), for devices that do not support 0x0F. A write of several coils still uses 0x0F (Defaults to false).
        /// </summary>
        public bool SingleCoilWrite { get; init; } = false;

        /// <summary>
        /// <c>subscription-polling-interval-ms</c>:
        /// How often a change-of-state subscription reads its tags, in milliseconds (Defaults to 1000).
        /// </summary>
        public TimeSpan SubscriptionPollingInterval { get; init; } = TimeSpan.FromMilliseconds(1000);

        /// <summary>Reads the options of modbus-tcp through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static ModbusTcpOptions Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new ModbusTcpOptions();
            string? value;
            value = reader.Get("request-timeout-ms");
            if (value != null)
            {
                result = result with { RequestTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("request-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("default-unit-identifier");
            if (value != null)
            {
                result = result with { DefaultUnitIdentifier = (byte)OptionParsers.ParseUnsigned("default-unit-identifier", value, 0, 255) };
            }
            value = reader.Get("ping-address");
            if (value != null)
            {
                result = result with { PingAddress = value };
            }
            value = reader.Get("default-payload-byte-order");
            if (value != null)
            {
                result = result with { DefaultPayloadByteOrder = ModbusByteOrderNames.Parse("default-payload-byte-order", value) };
            }
            value = reader.Get("max-coils-per-request");
            if (value != null)
            {
                result = result with { MaxCoilsPerRequest = (ushort)OptionParsers.ParseUnsigned("max-coils-per-request", value, 0, 65535) };
            }
            value = reader.Get("max-registers-per-request");
            if (value != null)
            {
                result = result with { MaxRegistersPerRequest = (ushort)OptionParsers.ParseUnsigned("max-registers-per-request", value, 0, 65535) };
            }
            value = reader.Get("single-coil-write");
            if (value != null)
            {
                result = result with { SingleCoilWrite = OptionParsers.ParseBoolean("single-coil-write", value) };
            }
            value = reader.Get("subscription-polling-interval-ms");
            if (value != null)
            {
                result = result with { SubscriptionPollingInterval = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("subscription-polling-interval-ms", value, 1, 2147483647)) };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"ModbusTcpOptions {{ RequestTimeout = {RequestTimeout}, DefaultUnitIdentifier = {DefaultUnitIdentifier}, PingAddress = {PingAddress}, DefaultPayloadByteOrder = {DefaultPayloadByteOrder}, MaxCoilsPerRequest = {MaxCoilsPerRequest}, MaxRegistersPerRequest = {MaxRegistersPerRequest}, SingleCoilWrite = {SingleCoilWrite}, SubscriptionPollingInterval = {SubscriptionPollingInterval} }}";

        /// <summary>The options the specification declares for modbus-tcp, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("request-timeout-ms", "duration", Default: "5000"),
            new OptionDeclaration("default-unit-identifier", "int", Default: "1"),
            new OptionDeclaration("ping-address", "string", Default: "4x00001:BOOL"),
            new OptionDeclaration("default-payload-byte-order", "enum", Default: "BIG_ENDIAN"),
            new OptionDeclaration("max-coils-per-request", "int", Default: "2000"),
            new OptionDeclaration("max-registers-per-request", "int", Default: "125"),
            new OptionDeclaration("single-coil-write", "boolean", Default: "false"),
            new OptionDeclaration("subscription-polling-interval-ms", "duration", Default: "1000"),
        };

        /// <summary>The transports the specification declares for modbus-tcp, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("tcp", Port: 502),
            new TransportDeclaration("tls", Port: 802),
            new TransportDeclaration("tls-psk", Port: 802, NotHere: "plc4net has no TLS-PSK transport"),
            new TransportDeclaration("udp", Port: 502),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "tcp";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["tcp"] = 502,
            ["tls"] = 802,
            ["udp"] = 502,
        };
    }

    /// <summary>The connection options of modbus-rtu.</summary>
    public sealed record ModbusRtuOptions
    {
        /// <summary>
        /// <c>request-timeout-ms</c>:
        /// Default timeout for all types of requests. The timeout covers the full time from submission including queueing; queued requests whose remaining budget falls below a small dispatch margin (at most a quarter of the timeout, capped at 50 ms) fail fast instead of being sent.
        /// </summary>
        public TimeSpan RequestTimeout { get; init; } = TimeSpan.FromMilliseconds(5000);

        /// <summary>
        /// <c>default-unit-identifier</c>:
        /// Unit-identifier or slave-id that identifies the target PLC (On RS485 multiple Modbus Devices can be listening). Defaults to 1.
        /// </summary>
        public byte DefaultUnitIdentifier { get; init; } = 1;

        /// <summary>
        /// <c>ping-address</c>:
        /// Simple address, that the driver will use to check, if the connection to a given device is active (Defaults to reading holding-register 1).
        /// </summary>
        public string PingAddress { get; init; } = "4x00001:BOOL";

        /// <summary>
        /// <c>default-payload-byte-order</c> (since 0.13.0):
        /// Default encoding used for transporting register values (Defaults to BIG_ENDIAN).<br/>
        /// Allowed values are: <br/>
        ///  - BIG_ENDIAN<br/>
        ///  - LITTLE_ENDIAN<br/>
        ///  - BIG_ENDIAN_BYTE_SWAP<br/>
        ///  - LITTLE_ENDIAN_BYTE_SWAP
        /// </summary>
        public ModbusByteOrder DefaultPayloadByteOrder { get; init; } = ModbusByteOrder.BigEndian;

        /// <summary>
        /// <c>max-coils-per-request</c> (since 0.13.0):
        /// Maximum number of coils addressable in one request (Defaults to 2000)
        /// plc4net: uses the default for 0 and 2000 for anything above 2000, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxCoilsPerRequest { get; init; } = 2000;

        /// <summary>
        /// <c>max-registers-per-request</c> (since 0.13.0):
        /// Maximum number of registers addressable in one request (Defaults to 125)
        /// plc4net: uses the default for 0 and 125 for anything above 125, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxRegistersPerRequest { get; init; } = 125;

        /// <summary>
        /// <c>single-coil-write</c> (since 1.1.0):
        /// Write a single coil with function code 0x05 (write single coil) instead of 0x0F (write multiple coils), for devices that do not support 0x0F. A write of several coils still uses 0x0F (Defaults to false).
        /// </summary>
        public bool SingleCoilWrite { get; init; } = false;

        /// <summary>
        /// <c>subscription-polling-interval-ms</c>:
        /// How often a change-of-state subscription reads its tags, in milliseconds (Defaults to 1000).
        /// </summary>
        public TimeSpan SubscriptionPollingInterval { get; init; } = TimeSpan.FromMilliseconds(1000);

        /// <summary>Reads the options of modbus-rtu through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static ModbusRtuOptions Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new ModbusRtuOptions();
            string? value;
            value = reader.Get("request-timeout-ms");
            if (value != null)
            {
                result = result with { RequestTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("request-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("default-unit-identifier");
            if (value != null)
            {
                result = result with { DefaultUnitIdentifier = (byte)OptionParsers.ParseUnsigned("default-unit-identifier", value, 0, 255) };
            }
            value = reader.Get("ping-address");
            if (value != null)
            {
                result = result with { PingAddress = value };
            }
            value = reader.Get("default-payload-byte-order");
            if (value != null)
            {
                result = result with { DefaultPayloadByteOrder = ModbusByteOrderNames.Parse("default-payload-byte-order", value) };
            }
            value = reader.Get("max-coils-per-request");
            if (value != null)
            {
                result = result with { MaxCoilsPerRequest = (ushort)OptionParsers.ParseUnsigned("max-coils-per-request", value, 0, 65535) };
            }
            value = reader.Get("max-registers-per-request");
            if (value != null)
            {
                result = result with { MaxRegistersPerRequest = (ushort)OptionParsers.ParseUnsigned("max-registers-per-request", value, 0, 65535) };
            }
            value = reader.Get("single-coil-write");
            if (value != null)
            {
                result = result with { SingleCoilWrite = OptionParsers.ParseBoolean("single-coil-write", value) };
            }
            value = reader.Get("subscription-polling-interval-ms");
            if (value != null)
            {
                result = result with { SubscriptionPollingInterval = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("subscription-polling-interval-ms", value, 1, 2147483647)) };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"ModbusRtuOptions {{ RequestTimeout = {RequestTimeout}, DefaultUnitIdentifier = {DefaultUnitIdentifier}, PingAddress = {PingAddress}, DefaultPayloadByteOrder = {DefaultPayloadByteOrder}, MaxCoilsPerRequest = {MaxCoilsPerRequest}, MaxRegistersPerRequest = {MaxRegistersPerRequest}, SingleCoilWrite = {SingleCoilWrite}, SubscriptionPollingInterval = {SubscriptionPollingInterval} }}";

        /// <summary>The options the specification declares for modbus-rtu, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("request-timeout-ms", "duration", Default: "5000"),
            new OptionDeclaration("default-unit-identifier", "int", Default: "1"),
            new OptionDeclaration("ping-address", "string", Default: "4x00001:BOOL"),
            new OptionDeclaration("default-payload-byte-order", "enum", Default: "BIG_ENDIAN"),
            new OptionDeclaration("max-coils-per-request", "int", Default: "2000"),
            new OptionDeclaration("max-registers-per-request", "int", Default: "125"),
            new OptionDeclaration("single-coil-write", "boolean", Default: "false"),
            new OptionDeclaration("subscription-polling-interval-ms", "duration", Default: "1000"),
        };

        /// <summary>The transports the specification declares for modbus-rtu, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("serial"),
            new TransportDeclaration("tcp", Port: 502),
            new TransportDeclaration("tls", Port: 802),
            new TransportDeclaration("tls-psk", Port: 802, NotHere: "plc4net has no TLS-PSK transport"),
            new TransportDeclaration("udp", Port: 502),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "serial";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["tcp"] = 502,
            ["tls"] = 802,
            ["udp"] = 502,
        };
    }

    /// <summary>The connection options of modbus-ascii.</summary>
    public sealed record ModbusAsciiOptions
    {
        /// <summary>
        /// <c>request-timeout-ms</c>:
        /// Default timeout for all types of requests. The timeout covers the full time from submission including queueing; queued requests whose remaining budget falls below a small dispatch margin (at most a quarter of the timeout, capped at 50 ms) fail fast instead of being sent.
        /// </summary>
        public TimeSpan RequestTimeout { get; init; } = TimeSpan.FromMilliseconds(5000);

        /// <summary>
        /// <c>default-unit-identifier</c>:
        /// Unit-identifier or slave-id that identifies the target PLC (On RS485 multiple Modbus Devices can be listening). Defaults to 1.
        /// </summary>
        public byte DefaultUnitIdentifier { get; init; } = 1;

        /// <summary>
        /// <c>ping-address</c>:
        /// Simple address, that the driver will use to check, if the connection to a given device is active (Defaults to reading holding-register 1).
        /// </summary>
        public string PingAddress { get; init; } = "4x00001:BOOL";

        /// <summary>
        /// <c>default-payload-byte-order</c> (since 0.13.0):
        /// Default encoding used for transporting register values (Defaults to BIG_ENDIAN).<br/>
        /// Allowed values are: <br/>
        ///  - BIG_ENDIAN<br/>
        ///  - LITTLE_ENDIAN<br/>
        ///  - BIG_ENDIAN_BYTE_SWAP<br/>
        ///  - LITTLE_ENDIAN_BYTE_SWAP
        /// </summary>
        public ModbusByteOrder DefaultPayloadByteOrder { get; init; } = ModbusByteOrder.BigEndian;

        /// <summary>
        /// <c>max-coils-per-request</c> (since 0.13.0):
        /// Maximum number of coils addressable in one request (Defaults to 2000)
        /// plc4net: uses the default for 0 and 2000 for anything above 2000, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxCoilsPerRequest { get; init; } = 2000;

        /// <summary>
        /// <c>max-registers-per-request</c> (since 0.13.0):
        /// Maximum number of registers addressable in one request (Defaults to 125)
        /// plc4net: uses the default for 0 and 125 for anything above 125, with a warning, as plc4go does; plc4j passes the value on unchecked
        /// </summary>
        public ushort MaxRegistersPerRequest { get; init; } = 125;

        /// <summary>
        /// <c>single-coil-write</c> (since 1.1.0):
        /// Write a single coil with function code 0x05 (write single coil) instead of 0x0F (write multiple coils), for devices that do not support 0x0F. A write of several coils still uses 0x0F (Defaults to false).
        /// </summary>
        public bool SingleCoilWrite { get; init; } = false;

        /// <summary>
        /// <c>subscription-polling-interval-ms</c>:
        /// How often a change-of-state subscription reads its tags, in milliseconds (Defaults to 1000).
        /// </summary>
        public TimeSpan SubscriptionPollingInterval { get; init; } = TimeSpan.FromMilliseconds(1000);

        /// <summary>Reads the options of modbus-ascii through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static ModbusAsciiOptions Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new ModbusAsciiOptions();
            string? value;
            value = reader.Get("request-timeout-ms");
            if (value != null)
            {
                result = result with { RequestTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("request-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("default-unit-identifier");
            if (value != null)
            {
                result = result with { DefaultUnitIdentifier = (byte)OptionParsers.ParseUnsigned("default-unit-identifier", value, 0, 255) };
            }
            value = reader.Get("ping-address");
            if (value != null)
            {
                result = result with { PingAddress = value };
            }
            value = reader.Get("default-payload-byte-order");
            if (value != null)
            {
                result = result with { DefaultPayloadByteOrder = ModbusByteOrderNames.Parse("default-payload-byte-order", value) };
            }
            value = reader.Get("max-coils-per-request");
            if (value != null)
            {
                result = result with { MaxCoilsPerRequest = (ushort)OptionParsers.ParseUnsigned("max-coils-per-request", value, 0, 65535) };
            }
            value = reader.Get("max-registers-per-request");
            if (value != null)
            {
                result = result with { MaxRegistersPerRequest = (ushort)OptionParsers.ParseUnsigned("max-registers-per-request", value, 0, 65535) };
            }
            value = reader.Get("single-coil-write");
            if (value != null)
            {
                result = result with { SingleCoilWrite = OptionParsers.ParseBoolean("single-coil-write", value) };
            }
            value = reader.Get("subscription-polling-interval-ms");
            if (value != null)
            {
                result = result with { SubscriptionPollingInterval = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("subscription-polling-interval-ms", value, 1, 2147483647)) };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"ModbusAsciiOptions {{ RequestTimeout = {RequestTimeout}, DefaultUnitIdentifier = {DefaultUnitIdentifier}, PingAddress = {PingAddress}, DefaultPayloadByteOrder = {DefaultPayloadByteOrder}, MaxCoilsPerRequest = {MaxCoilsPerRequest}, MaxRegistersPerRequest = {MaxRegistersPerRequest}, SingleCoilWrite = {SingleCoilWrite}, SubscriptionPollingInterval = {SubscriptionPollingInterval} }}";

        /// <summary>The options the specification declares for modbus-ascii, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("request-timeout-ms", "duration", Default: "5000"),
            new OptionDeclaration("default-unit-identifier", "int", Default: "1"),
            new OptionDeclaration("ping-address", "string", Default: "4x00001:BOOL"),
            new OptionDeclaration("default-payload-byte-order", "enum", Default: "BIG_ENDIAN"),
            new OptionDeclaration("max-coils-per-request", "int", Default: "2000"),
            new OptionDeclaration("max-registers-per-request", "int", Default: "125"),
            new OptionDeclaration("single-coil-write", "boolean", Default: "false"),
            new OptionDeclaration("subscription-polling-interval-ms", "duration", Default: "1000"),
        };

        /// <summary>The transports the specification declares for modbus-ascii, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("serial"),
            new TransportDeclaration("tcp", Port: 502),
            new TransportDeclaration("tls", Port: 802),
            new TransportDeclaration("tls-psk", Port: 802, NotHere: "plc4net has no TLS-PSK transport"),
            new TransportDeclaration("udp", Port: 502),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "serial";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["tcp"] = 502,
            ["tls"] = 802,
            ["udp"] = 502,
        };
    }

}
