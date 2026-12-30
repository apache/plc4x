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

using System.Linq;
using org.apache.plc4net.api.authentication;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.transports.serial;

namespace org.apache.plc4net.drivers.modbus
{
    /// <summary>
    /// The Modbus RTU driver for RS-232/RS-485 serial links, registered under the
    /// <c>modbus-rtu</c> protocol code with <c>serial</c> as its transport.
    /// </summary>
    /// <remarks>
    /// Connection string format:
    /// <c>modbus-rtu:serial://COM1?default-unit-identifier=1&amp;serial.baud-rate=19200&amp;serial.parity=even</c>
    /// </remarks>
    public class ModbusRtuDriver : DriverBase
    {
        public ModbusRtuDriver(ITransportManager transportManager)
            : base(transportManager)
        {
            RegisterTransport(new SerialTransport());
            RegisterTransport(new org.apache.plc4net.transports.udp.UdpTransport(ModbusRtuOptions.DefaultPorts["udp"]));
            RegisterTransport(new org.apache.plc4net.transports.tcp.TlsTransport(ModbusRtuOptions.DefaultPorts["tls"]));
            RegisterTransport(new org.apache.plc4net.transports.tcp.TcpTransport(ModbusRtuOptions.DefaultPorts["tcp"]));
        }

        private static readonly string[] SupportedTransports =
            ModbusRtuOptions.Transports.Where(transport => transport.NotHere == null).Select(transport => transport.Code).ToArray();

        public override string ProtocolCode => "modbus-rtu";

        public override string ProtocolName => "Modbus RTU (Serial)";

        public override string DefaultTransportCode => ModbusRtuOptions.DefaultTransport;

        // The transports modbus.options declares and plc4net has.
        protected override string[] SupportedTransportCodes => SupportedTransports;

        protected override ConnectionBase CreateConnection(
            ConnectionString connectionString,
            ITransportInstance transportInstance,
            IPlcAuthentication? authentication)
        {
            var connection = new ModbusRtuConnection(connectionString, transportInstance, Logger);
            connection.Authentication = authentication;
            return connection;
        }
    }
}
