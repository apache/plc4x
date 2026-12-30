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

// Code generated from s7.options by plc4net-code-gen. DO NOT EDIT.

using System;
using System.Collections.Generic;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers.options;

namespace org.apache.plc4net.drivers.s7
{
    /// <summary>What s7.options declares beyond the options of one driver.</summary>
    public static class S7OptionsSpecification
    {
        /// <summary>The SHA-256 of s7.options (UTF-8, LF line breaks) this code was generated from.</summary>
        public const string Sha256 = "265c4718573260737dde0c1ab309c81b867d0a055d5de821acedf183582dc612";

        /// <summary>The drivers of the specification plc4net does not have, with the reason.</summary>
        public static readonly IReadOnlyDictionary<string, string> DriversNotHere = new Dictionary<string, string>
        {
        };
    }

    /// <summary>A value of an option of type enum ControllerType.</summary>
    public enum ControllerType
    {
        /// <summary><c>ANY</c></summary>
        Any,
        /// <summary><c>S7_200</c></summary>
        S7200,
        /// <summary><c>S7_300</c></summary>
        S7300,
        /// <summary><c>S7_400</c></summary>
        S7400,
        /// <summary><c>S7_1200</c></summary>
        S71200,
        /// <summary><c>S7_1500</c></summary>
        S71500,
        /// <summary><c>LOGO</c></summary>
        Logo,
    }

    /// <summary>The names of the values of ControllerType in a connection string.</summary>
    public static class ControllerTypeNames
    {
        /// <summary>The values as the specification writes them, in its order.</summary>
        public static readonly IReadOnlyList<string> All = new[] { "ANY", "S7_200", "S7_300", "S7_400", "S7_1200", "S7_1500", "LOGO" };

        /// <summary>The value as a connection string writes it.</summary>
        public static string Name(this ControllerType value) => value switch
        {
            ControllerType.Any => "ANY",
            ControllerType.S7200 => "S7_200",
            ControllerType.S7300 => "S7_300",
            ControllerType.S7400 => "S7_400",
            ControllerType.S71200 => "S7_1200",
            ControllerType.S71500 => "S7_1500",
            ControllerType.Logo => "LOGO",
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };

        /// <summary>The value a connection string names, exactly as the specification writes it.</summary>
        public static ControllerType Parse(string option, string value) => OptionParsers.ParseEnum(option, value, "ANY", "S7_200", "S7_300", "S7_400", "S7_1200", "S7_1500", "LOGO") switch
        {
            "ANY" => ControllerType.Any,
            "S7_200" => ControllerType.S7200,
            "S7_300" => ControllerType.S7300,
            "S7_400" => ControllerType.S7400,
            "S7_1200" => ControllerType.S71200,
            "S7_1500" => ControllerType.S71500,
            "LOGO" => ControllerType.Logo,
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };
    }

    /// <summary>A value of an option of type enum DeviceGroup.</summary>
    public enum DeviceGroup
    {
        /// <summary><c>PG_OR_PC</c></summary>
        PgOrPc,
        /// <summary><c>OS</c></summary>
        Os,
        /// <summary><c>OTHERS</c></summary>
        Others,
    }

    /// <summary>The names of the values of DeviceGroup in a connection string.</summary>
    public static class DeviceGroupNames
    {
        /// <summary>The values as the specification writes them, in its order.</summary>
        public static readonly IReadOnlyList<string> All = new[] { "PG_OR_PC", "OS", "OTHERS" };

        /// <summary>The value as a connection string writes it.</summary>
        public static string Name(this DeviceGroup value) => value switch
        {
            DeviceGroup.PgOrPc => "PG_OR_PC",
            DeviceGroup.Os => "OS",
            DeviceGroup.Others => "OTHERS",
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };

        /// <summary>The value a connection string names, exactly as the specification writes it.</summary>
        public static DeviceGroup Parse(string option, string value) => OptionParsers.ParseEnum(option, value, "PG_OR_PC", "OS", "OTHERS") switch
        {
            "PG_OR_PC" => DeviceGroup.PgOrPc,
            "OS" => DeviceGroup.Os,
            "OTHERS" => DeviceGroup.Others,
            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)
        };
    }

    /// <summary>The connection options of s7.</summary>
    public sealed record S7Options
    {
        /// <summary>
        /// <c>pdu-size</c>:
        /// Maximum size of an S7 data-packet sent to and received from the remote PLC.
        /// plc4net: asks for the PDU length plc4j and plc4go ask for (the TPDU size that holds it, 8192 at most, minus 16 bytes), but its cotp transport always asks for a TPDU size of 1024 bytes and splits a larger message into several TPDUs; it has no cotp.tpdu-size
        /// </summary>
        public ushort PduSize { get; init; } = 1024;

        /// <summary>
        /// <c>max-amq-caller</c>:
        /// Maximum number of unconfirmed requests the PLC will accept in parallel.
        /// </summary>
        public ushort MaxAmqCaller { get; init; } = 8;

        /// <summary>
        /// <c>max-amq-callee</c>:
        /// Maximum number of unconfirmed responses or requests PLC4X will accept in parallel.
        /// </summary>
        public ushort MaxAmqCallee { get; init; } = 8;

        /// <summary>
        /// <c>controller-type</c>:
        /// Skip controller-type detection and assume the given type.
        /// plc4net: plc4net does not identify the controller (it has no SZL probe): with ANY it offers the UserData services (block list, alarms, cyclic subscriptions) and leaves the answer to the PLC, where plc4j and plc4go turn them off when the probe fails
        /// </summary>
        public ControllerType ControllerType { get; init; } = ControllerType.Any;

        /// <summary>
        /// <c>read-timeout-ms</c>:
        /// Maximum waiting time (in milliseconds) for a single S7 request/response exchange.
        /// </summary>
        public TimeSpan ReadTimeout { get; init; } = TimeSpan.FromMilliseconds(10000);

        /// <summary>
        /// <c>subscription-polling-interval-ms</c>:
        /// How often a change-of-state subscription reads its tags, in milliseconds (Defaults to 1000).
        /// </summary>
        public TimeSpan SubscriptionPollingInterval { get; init; } = TimeSpan.FromMilliseconds(1000);

        /// <summary>
        /// <c>ping-address</c>:
        /// Address the driver reads to check that the connection is alive (Defaults to %M0:BYTE, one byte of the flags).
        /// </summary>
        public string PingAddress { get; init; } = "%M0:BYTE";

        /// <summary>
        /// <c>cotp.local-rack</c>:
        /// Rack value for the client (PLC4X device).
        /// </summary>
        public int CotpLocalRack { get; init; } = 1;

        /// <summary>
        /// <c>cotp.local-slot</c>:
        /// Slot value for the client (PLC4X device).
        /// </summary>
        public int CotpLocalSlot { get; init; } = 1;

        /// <summary>
        /// <c>cotp.local-device-group</c>:
        /// Local Device Group.
        /// </summary>
        public DeviceGroup CotpLocalDeviceGroup { get; init; } = DeviceGroup.Others;

        /// <summary>
        /// <c>cotp.remote-rack</c>:
        /// Rack value for the remote main CPU (PLC).
        /// </summary>
        public int CotpRemoteRack { get; init; } = 0;

        /// <summary>
        /// <c>cotp.remote-slot</c>:
        /// Slot value for the remote main CPU (PLC).
        /// </summary>
        public int CotpRemoteSlot { get; init; } = 0;

        /// <summary>
        /// <c>cotp.remote-device-group</c>:
        /// Remote Device Group.
        /// </summary>
        public DeviceGroup CotpRemoteDeviceGroup { get; init; } = DeviceGroup.PgOrPc;

        /// <summary>Reads the options of s7 through the reader, which records what was read.</summary>
        /// <exception cref="PlcConnectionException">A value the option does not accept, or a required option that is missing.</exception>
        public static S7Options Parse(OptionReader reader)
        {
            ArgumentNullException.ThrowIfNull(reader);
            var result = new S7Options();
            string? value;
            value = reader.Get("pdu-size");
            if (value != null)
            {
                result = result with { PduSize = (ushort)OptionParsers.ParseUnsigned("pdu-size", value, 0, 65535) };
            }
            value = reader.Get("max-amq-caller");
            if (value != null)
            {
                result = result with { MaxAmqCaller = (ushort)OptionParsers.ParseUnsigned("max-amq-caller", value, 0, 65535) };
            }
            value = reader.Get("max-amq-callee");
            if (value != null)
            {
                result = result with { MaxAmqCallee = (ushort)OptionParsers.ParseUnsigned("max-amq-callee", value, 0, 65535) };
            }
            value = reader.Get("controller-type");
            if (value != null)
            {
                result = result with { ControllerType = ControllerTypeNames.Parse("controller-type", value) };
            }
            value = reader.Get("read-timeout-ms");
            if (value != null)
            {
                result = result with { ReadTimeout = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("read-timeout-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("subscription-polling-interval-ms");
            if (value != null)
            {
                result = result with { SubscriptionPollingInterval = TimeSpan.FromMilliseconds(OptionParsers.ParseUnsigned("subscription-polling-interval-ms", value, 1, 2147483647)) };
            }
            value = reader.Get("ping-address");
            if (value != null)
            {
                result = result with { PingAddress = value };
            }
            value = reader.Get("cotp.local-rack");
            if (value != null)
            {
                result = result with { CotpLocalRack = (int)OptionParsers.ParseSigned("cotp.local-rack", value, -2147483648L, 2147483647L) };
            }
            value = reader.Get("cotp.local-slot");
            if (value != null)
            {
                result = result with { CotpLocalSlot = (int)OptionParsers.ParseSigned("cotp.local-slot", value, -2147483648L, 2147483647L) };
            }
            value = reader.Get("cotp.local-device-group");
            if (value != null)
            {
                result = result with { CotpLocalDeviceGroup = DeviceGroupNames.Parse("cotp.local-device-group", value) };
            }
            value = reader.Get("cotp.remote-rack");
            if (value != null)
            {
                result = result with { CotpRemoteRack = (int)OptionParsers.ParseSigned("cotp.remote-rack", value, -2147483648L, 2147483647L) };
            }
            value = reader.Get("cotp.remote-slot");
            if (value != null)
            {
                result = result with { CotpRemoteSlot = (int)OptionParsers.ParseSigned("cotp.remote-slot", value, -2147483648L, 2147483647L) };
            }
            value = reader.Get("cotp.remote-device-group");
            if (value != null)
            {
                result = result with { CotpRemoteDeviceGroup = DeviceGroupNames.Parse("cotp.remote-device-group", value) };
            }
            return result;
        }

        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>
        public override string ToString() =>
            $"S7Options {{ PduSize = {PduSize}, MaxAmqCaller = {MaxAmqCaller}, MaxAmqCallee = {MaxAmqCallee}, ControllerType = {ControllerType}, ReadTimeout = {ReadTimeout}, SubscriptionPollingInterval = {SubscriptionPollingInterval}, PingAddress = {PingAddress}, CotpLocalRack = {CotpLocalRack}, CotpLocalSlot = {CotpLocalSlot}, CotpLocalDeviceGroup = {CotpLocalDeviceGroup}, CotpRemoteRack = {CotpRemoteRack}, CotpRemoteSlot = {CotpRemoteSlot}, CotpRemoteDeviceGroup = {CotpRemoteDeviceGroup} }}";

        /// <summary>The options the specification declares for s7, including those plc4net does not read.</summary>
        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]
        {
            new OptionDeclaration("pdu-size", "int", Default: "1024"),
            new OptionDeclaration("max-amq-caller", "int", Default: "8"),
            new OptionDeclaration("max-amq-callee", "int", Default: "8"),
            new OptionDeclaration("controller-type", "enum", Default: "ANY"),
            new OptionDeclaration("read-timeout-ms", "duration", Default: "10000"),
            new OptionDeclaration("ha-heartbeat-interval-ms", "duration", Default: "4000", NotHere: "plc4net has no S7H dual-path connection (s7://primary/secondary), so there is no heartbeat to pace"),
            new OptionDeclaration("ha-failover-timeout-ms", "duration", Default: "2000", NotHere: "plc4net has no S7H dual-path connection (s7://primary/secondary), so there is nothing to fail over to"),
            new OptionDeclaration("subscription-polling-interval-ms", "duration", Default: "1000"),
            new OptionDeclaration("ping-address", "string", Default: "%M0:BYTE"),
            new OptionDeclaration("cotp.local-rack", "int", Default: "1"),
            new OptionDeclaration("cotp.local-slot", "int", Default: "1"),
            new OptionDeclaration("cotp.local-device-group", "enum", Default: "OTHERS"),
            new OptionDeclaration("cotp.remote-rack", "int", Default: "0"),
            new OptionDeclaration("cotp.remote-slot", "int", Default: "0"),
            new OptionDeclaration("cotp.remote-device-group", "enum", Default: "PG_OR_PC"),
        };

        /// <summary>The transports the specification declares for s7, including those plc4net does not have.</summary>
        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]
        {
            new TransportDeclaration("cotp", Port: 102),
            new TransportDeclaration("tcp", Port: 102, NotHere: "plc4net reaches an S7 through its cotp transport, which runs on tcp"),
        };

        /// <summary>The transport of a connection string that names none.</summary>
        public const string DefaultTransport = "cotp";

        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>
        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>
        {
            ["cotp"] = 102,
        };
    }

}
