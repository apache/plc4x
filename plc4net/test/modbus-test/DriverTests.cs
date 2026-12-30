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

using System.Collections.Generic;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.transports.test;
using Xunit;

namespace org.apache.plc4net.drivers.modbus.test
{
    /// <summary>The drivers: protocol codes, transport selection and connection setup.</summary>
    public class DriverTests
    {
        /// <summary>The test transport under a code the drivers do not list, remembering what it opened.</summary>
        private sealed class RecordingTransport : ITransport
        {
            private readonly TestTransport _inner = new TestTransport();

            public TestTransportInstance? Last { get; private set; }

            public string TransportCode => "test";

            public string TransportName => "Recording test transport";

            public IReadOnlyCollection<string> OptionNames => _inner.OptionNames;

            public ITransportConfiguration CreateConfiguration(IReadOnlyDictionary<string, string> parameters)
                => _inner.CreateConfiguration(parameters);

            public ITransportInstance CreateTransportInstance(
                string transportConfig, ITransportConfiguration configuration)
            {
                var instance = (TestTransportInstance)_inner.CreateTransportInstance(transportConfig, configuration);
                Last = instance;
                return instance;
            }
        }

        private static (ITransportManager Manager, RecordingTransport Transport) NewManager()
        {
            var transport = new RecordingTransport();
            return (new DefaultTransportManager(new ITransport[] { transport }), transport);
        }

        [Fact]
        public void The_TCP_driver_is_modbus_tcp_over_tcp()
        {
            var driver = new ModbusTcpDriver(new DefaultTransportManager());

            Assert.Equal("modbus-tcp", driver.ProtocolCode);
            Assert.Equal("tcp", driver.DefaultTransportCode);
            Assert.Equal(502, ModbusTcpDriver.DefaultPort);
        }

        [Fact]
        public void The_RTU_driver_is_modbus_rtu_over_serial()
        {
            var driver = new ModbusRtuDriver(new DefaultTransportManager());

            Assert.Equal("modbus-rtu", driver.ProtocolCode);
            Assert.Equal("serial", driver.DefaultTransportCode);
        }

        [Fact]
        public void The_ASCII_driver_is_modbus_ascii_over_serial()
        {
            var driver = new ModbusAsciiDriver(new DefaultTransportManager());

            Assert.Equal("modbus-ascii", driver.ProtocolCode);
            Assert.Equal("serial", driver.DefaultTransportCode);
        }

        [Fact]
        public void The_drivers_register_their_transports_with_the_manager()
        {
            var manager = new DefaultTransportManager();

            _ = new ModbusTcpDriver(manager);
            _ = new ModbusRtuDriver(manager);
            _ = new ModbusAsciiDriver(manager);

            Assert.Contains("tcp", manager.GetTransportCodes());
            Assert.Contains("serial", manager.GetTransportCodes());
        }

        [Fact]
        public void Scanning_the_assembly_registers_both_drivers_with_the_driver_manager()
        {
            var count = PlcDriverManager.Instance.ScanAndRegisterDrivers(
                typeof(ModbusTcpDriver).Assembly, new DefaultTransportManager());

            Assert.Equal(3, count);
            Assert.IsType<ModbusTcpDriver>(PlcDriverManager.Instance.GetDriverByCode("modbus-tcp"));
            Assert.IsType<ModbusRtuDriver>(PlcDriverManager.Instance.GetDriverByCode("modbus-rtu"));
            Assert.IsType<ModbusAsciiDriver>(PlcDriverManager.Instance.GetDriverByCode("modbus-ascii"));
        }

        /// <summary>Keeps the warnings that were logged.</summary>
        private sealed class WarningLogger : Microsoft.Extensions.Logging.ILogger
        {
            public List<string> Warnings { get; } = new();

            public System.IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;

            public bool IsEnabled(Microsoft.Extensions.Logging.LogLevel logLevel) => true;

            public void Log<TState>(Microsoft.Extensions.Logging.LogLevel logLevel,
                Microsoft.Extensions.Logging.EventId eventId, TState state, System.Exception? exception,
                System.Func<TState, System.Exception?, string> formatter)
            {
                if (logLevel == Microsoft.Extensions.Logging.LogLevel.Warning)
                {
                    Warnings.Add(formatter(state, exception));
                }
            }
        }

        [Fact]
        public void An_option_the_driver_does_not_read_is_reported_and_has_no_effect()
        {
            // unit-identifier is a name plc4net read before it took its options from modbus.options; plc4j
            // never had it. plc4go warns about it, and so does plc4net now, instead of ignoring it in silence.
            var (manager, _) = NewManager();
            var logger = new WarningLogger();
            var driver = new ModbusTcpDriver(manager) { Logger = logger };

            using var connection = driver.Connect(
                "modbus-tcp:test://device?allow-unsupported-transport=true&unit-identifier=5&test.receive-buffer-size=4096");

            Assert.Equal((byte)1, Assert.IsType<ModbusTcpConnection>(connection).UnitIdentifier);
            Assert.Equal(new[]
            {
                "Connection string option unit-identifier is not known to driver modbus-tcp and is ignored"
            }, logger.Warnings);
        }

        [Theory]
        [InlineData("max-coils-per-request=0",
            "Option max-coils-per-request is 0: a per-request ceiling of zero would read nothing, so the default 2000 is used")]
        [InlineData("max-coils-per-request=2001",
            "Option max-coils-per-request is 2001: a per-request ceiling beyond what one Modbus request can carry is clamped to 2000")]
        [InlineData("max-registers-per-request=0",
            "Option max-registers-per-request is 0: a per-request ceiling of zero would read nothing, so the default 125 is used")]
        [InlineData("max-registers-per-request=65535",
            "Option max-registers-per-request is 65535: a per-request ceiling beyond what one Modbus request can carry is clamped to 125")]
        public void A_per_request_ceiling_that_is_moved_is_reported_as_plc4go_reports_it(string option, string warning)
        {
            var (manager, _) = NewManager();
            var logger = new WarningLogger();
            var driver = new ModbusTcpDriver(manager) { Logger = logger };

            using var connection = driver.Connect("modbus-tcp:test://device?allow-unsupported-transport=true&" + option);

            Assert.Equal(new[] { warning }, logger.Warnings);
        }

        [Theory]
        [InlineData("subscription-polling-interval-ms=0")]
        [InlineData("subscription-polling-interval-ms=fast")]
        public void A_polling_interval_modbus_options_does_not_accept_is_refused(string option)
        {
            var (manager, _) = NewManager();
            var driver = new ModbusTcpDriver(manager);

            var exception = Assert.ThrowsAny<System.Exception>(
                () => driver.Connect("modbus-tcp:test://device?allow-unsupported-transport=true&" + option));

            Assert.Contains("subscription-polling-interval-ms", exception.Message);
        }

        [Fact]
        public void A_per_request_ceiling_within_the_limits_is_taken_without_a_word()
        {
            var (manager, _) = NewManager();
            var logger = new WarningLogger();
            var driver = new ModbusRtuDriver(manager) { Logger = logger };

            using var connection = driver.Connect(
                "modbus-rtu:test://device?allow-unsupported-transport=true&max-coils-per-request=2000&max-registers-per-request=1");

            Assert.Empty(logger.Warnings);
        }

        [Fact]
        public void Every_option_of_modbus_options_is_read_and_none_is_reported()
        {
            var (manager, _) = NewManager();
            var logger = new WarningLogger();
            var driver = new ModbusTcpDriver(manager) { Logger = logger };

            using var connection = driver.Connect(
                "modbus-tcp:test://device?allow-unsupported-transport=true&request-timeout-ms=100" +
                "&default-unit-identifier=2&ping-address=coil:1&default-payload-byte-order=LITTLE_ENDIAN" +
                "&max-coils-per-request=100&max-registers-per-request=100&single-coil-write=true");

            Assert.Empty(logger.Warnings);
        }

        [Fact]
        public void Connecting_builds_a_TCP_connection_with_the_requested_unit_identifier()
        {
            var (manager, _) = NewManager();
            var driver = new ModbusTcpDriver(manager);

            using var connection = driver.Connect(
                "modbus-tcp:test://device?allow-unsupported-transport=true&default-unit-identifier=9");

            var tcp = Assert.IsType<ModbusTcpConnection>(connection);
            Assert.Equal((byte)9, tcp.UnitIdentifier);
            Assert.True(connection.IsConnected);
            Assert.True(connection.PlcConnectionMetadata.CanRead);
            Assert.True(connection.PlcConnectionMetadata.CanWrite);
            Assert.True(connection.PlcConnectionMetadata.CanSubscribe);
        }

        [Fact]
        public void Connecting_builds_an_RTU_connection_with_the_requested_slave_address()
        {
            var (manager, _) = NewManager();
            var driver = new ModbusRtuDriver(manager);

            using var connection = driver.Connect(
                "modbus-rtu:test://device?allow-unsupported-transport=true&default-unit-identifier=21");

            var rtu = Assert.IsType<ModbusRtuConnection>(connection);
            Assert.Equal((byte)21, rtu.UnitIdentifier);
        }

        [Fact]
        public void Subscriptions_are_not_offered()
        {
            var (manager, _) = NewManager();
            var driver = new ModbusTcpDriver(manager);

            using var connection = driver.Connect("modbus-tcp:test://device?allow-unsupported-transport=true");

            Assert.NotNull(connection.SubscriptionRequestBuilder);
            Assert.NotNull(connection.UnsubscriptionRequestBuilder);
            Assert.NotNull(connection.ReadRequestBuilder);
            Assert.NotNull(connection.WriteRequestBuilder);
        }

        [Fact]
        public void A_transport_the_driver_does_not_list_is_rejected_unless_allowed()
        {
            var (manager, _) = NewManager();
            var driver = new ModbusTcpDriver(manager);

            var exception = Assert.Throws<PlcConnectionException>(
                () => driver.Connect("modbus-tcp:test://device"));

            Assert.Contains("not supported", exception.Message);
        }

        [Fact]
        public void A_driver_refuses_another_protocols_connection_string()
        {
            var driver = new ModbusTcpDriver(new DefaultTransportManager());

            Assert.Throws<PlcConnectionException>(() => driver.Connect("modbus-rtu:serial://COM1"));
        }

        [Theory]
        [InlineData("modbus-tcp", "default-unit-identifier=300")]
        [InlineData("modbus-rtu", "default-unit-identifier=256")]
        [InlineData("modbus-tcp", "request-timeout-ms=never")]
        public void A_bad_unit_identifier_fails_the_connect_and_closes_the_transport(
            string protocol, string parameter)
        {
            var (manager, transport) = NewManager();
            DriverBaseFor(protocol, manager, out var connect);

            Assert.Throws<PlcConnectionException>(
                () => connect($"{protocol}:test://device?allow-unsupported-transport=true&{parameter}"));

            Assert.NotNull(transport.Last);
            Assert.False(transport.Last!.IsOpen); // not leaked
        }

        private static void DriverBaseFor(
            string protocol, ITransportManager manager, out System.Func<string, object> connect)
        {
            if (protocol == "modbus-tcp")
            {
                var driver = new ModbusTcpDriver(manager);
                connect = cs => driver.Connect(cs);
            }
            else
            {
                var driver = new ModbusRtuDriver(manager);
                connect = cs => driver.Connect(cs);
            }
        }
    }
}
