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
using System.Linq;
using System.IO.Ports;
using org.apache.plc4net.spi.transports;

namespace org.apache.plc4net.transports.serial
{
    /// <summary>
    /// The "serial" transport for RS-232 / RS-485 links.
    ///
    /// Connection string examples:
    /// <code>
    ///   modbus-rtu:serial://COM1?serial.baud-rate=19200&amp;serial.parity=even
    ///   modbus-rtu:serial:///dev/ttyUSB0?serial.baud-rate=115200
    /// </code>
    ///
    /// Options, with the names, values and defaults of plc4go's serial transport (plc4j's
    /// SerialTransportConfiguration has the same names and defaults): serial.baud-rate (9600),
    /// serial.data-bits (5 to 8, 8), serial.stop-bits (1 or 2, 1), serial.parity (none, odd, even, mark,
    /// space; none), serial.flow-control (none, rts-cts, xon-xoff; none), serial.read-timeout-ms and
    /// serial.write-timeout-ms (1000; 0 waits without a limit). A value that is not valid is an error.
    /// </summary>
    public class SerialTransport : ITransport
    {
        private const string Code = "serial";

        public string TransportCode => Code;

        public string TransportName => "Serial Port Transport (RS-232 / RS-485)";

        /// <inheritdoc />
        public IReadOnlyCollection<string> OptionNames { get; } = new[]
        {
            "baud-rate", "data-bits", "stop-bits", "parity", "flow-control", "read-timeout-ms", "write-timeout-ms"
        }.Select(option => TransportOptions.Name(Code, option)).ToArray();

        public ITransportConfiguration CreateConfiguration(
            IReadOnlyDictionary<string, string> parameters)
        {
            var config = new SerialTransportConfiguration();
            if (parameters == null) return config;

            config.BaudRate = TransportOptions.GetInt(parameters, Code, "baud-rate", config.BaudRate, 1);
            config.DataBits = TransportOptions.GetInt(parameters, Code, "data-bits", config.DataBits, 5, 8);
            config.ReadTimeout = Timeout(TransportOptions.GetInt(parameters, Code, "read-timeout-ms", config.ReadTimeout, 0));
            config.WriteTimeout = Timeout(TransportOptions.GetInt(parameters, Code, "write-timeout-ms", config.WriteTimeout, 0));
            config.StopBits = Choice(parameters, "stop-bits", config.StopBits, "1 or 2",
                ("1", StopBits.One), ("2", StopBits.Two));
            config.Parity = Choice(parameters, "parity", config.Parity, "must be one of none, odd, even, mark, space",
                ("none", Parity.None), ("odd", Parity.Odd), ("even", Parity.Even), ("mark", Parity.Mark),
                ("space", Parity.Space));
            config.Handshake = Choice(parameters, "flow-control", config.Handshake,
                "must be one of none, rts-cts, xon-xoff",
                ("none", Handshake.None), ("rts-cts", Handshake.RequestToSend), ("xon-xoff", Handshake.XOnXOff));
            return config;
        }

        // plc4go waits without a limit for 0; SerialPort writes that as InfiniteTimeout and rejects a write
        // timeout of 0.
        private static int Timeout(int milliseconds) => milliseconds == 0 ? SerialPort.InfiniteTimeout : milliseconds;

        // A value of a list, in any case and with '_' for '-', as plc4go's normalizeEnum reads it.
        private static T Choice<T>(IReadOnlyDictionary<string, string> parameters, string option, T fallback,
            string requirement, params (string Name, T Value)[] values)
        {
            var raw = TransportOptions.GetPresent(parameters, Code, option);
            if (raw == null) return fallback;
            var normalized = raw.ToLowerInvariant().Replace('_', '-');
            foreach (var (name, value) in values)
            {
                if (name == normalized) return value;
            }
            throw TransportOptions.Invalid(TransportOptions.Name(Code, option), raw,
                requirement.StartsWith("must", StringComparison.Ordinal) ? requirement : "must be " + requirement);
        }

        public ITransportInstance CreateTransportInstance(
            string transportConfig,
            ITransportConfiguration configuration)
        {
            if (!(configuration is SerialTransportConfiguration serialConfig))
            {
                throw new ArgumentException(
                    $"Serial transport requires a {nameof(SerialTransportConfiguration)} " +
                    $"but got {configuration?.GetType().Name ?? "null"}.");
            }

            // The transport config is the port name (COM1, /dev/ttyUSB0, …).
            return new SerialTransportInstance(transportConfig, serialConfig);
        }
    }
}
