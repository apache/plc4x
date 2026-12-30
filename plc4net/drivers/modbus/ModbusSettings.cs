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

namespace org.apache.plc4net.drivers.modbus
{
    /// <summary>
    /// The options of modbus.options that every Modbus connection uses, whichever driver parsed them:
    /// <see cref="ModbusTcpOptions"/>, <see cref="ModbusRtuOptions"/> and <see cref="ModbusAsciiOptions"/> are
    /// generated one per driver and have the same options.
    /// </summary>
    internal sealed record ModbusSettings(
        byte DefaultUnitIdentifier,
        TimeSpan RequestTimeout,
        string PingAddress,
        ModbusByteOrder DefaultPayloadByteOrder,
        ushort MaxCoilsPerRequest,
        ushort MaxRegistersPerRequest,
        bool SingleCoilWrite,
        TimeSpan SubscriptionPollingInterval)
    {
        /// <summary>The request timeout in whole milliseconds; the option is a number of milliseconds.</summary>
        public int RequestTimeoutMs => checked((int)RequestTimeout.TotalMilliseconds);

        public static ModbusSettings From(ModbusTcpOptions options) => new(
            options.DefaultUnitIdentifier, options.RequestTimeout, options.PingAddress,
            options.DefaultPayloadByteOrder, options.MaxCoilsPerRequest, options.MaxRegistersPerRequest,
            options.SingleCoilWrite, options.SubscriptionPollingInterval);

        public static ModbusSettings From(ModbusRtuOptions options) => new(
            options.DefaultUnitIdentifier, options.RequestTimeout, options.PingAddress,
            options.DefaultPayloadByteOrder, options.MaxCoilsPerRequest, options.MaxRegistersPerRequest,
            options.SingleCoilWrite, options.SubscriptionPollingInterval);

        public static ModbusSettings From(ModbusAsciiOptions options) => new(
            options.DefaultUnitIdentifier, options.RequestTimeout, options.PingAddress,
            options.DefaultPayloadByteOrder, options.MaxCoilsPerRequest, options.MaxRegistersPerRequest,
            options.SingleCoilWrite, options.SubscriptionPollingInterval);
    }
}
