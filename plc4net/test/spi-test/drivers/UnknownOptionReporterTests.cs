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
using Microsoft.Extensions.Logging;
using org.apache.plc4net.api.authentication;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.transports;
using Xunit;

namespace org.apache.plc4net.spi.test.drivers
{
    /// <summary>Keeps what was logged, to check what a connect reports.</summary>
    internal sealed class RecordingLogger : ILogger
    {
        public List<(LogLevel Level, string Message)> Entries { get; } = new();

        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;

        public bool IsEnabled(LogLevel logLevel) => true;

        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
            Func<TState, Exception?, string> formatter)
        {
            lock (Entries)
            {
                Entries.Add((logLevel, formatter(state, exception)));
            }
        }

        public IEnumerable<string> Warnings => Entries.Where(entry => entry.Level == LogLevel.Warning)
            .Select(entry => entry.Message);
    }

    /// <summary>A transport that declares the options it reads.</summary>
    internal sealed class DeclaringTransport : ITransport
    {
        public DeclaringTransport(string transportCode, params string[] options)
        {
            TransportCode = transportCode;
            OptionNames = options.Select(option => transportCode + "." + option).ToArray();
        }

        public string TransportCode { get; }
        public string TransportName => "Declaring Transport";
        public IReadOnlyCollection<string> OptionNames { get; }

        public ITransportConfiguration CreateConfiguration(IReadOnlyDictionary<string, string> parameters)
            => new FakeTransportConfiguration();

        public ITransportInstance CreateTransportInstance(string transportConfig, ITransportConfiguration configuration)
            => new FakeTransportInstance(configuration);
    }

    /// <summary>A driver that reads "request-timeout-ms" and "pdu-size", and refuses pdu-size=0.</summary>
    internal sealed class ReadingDriver : DriverBase
    {
        public ReadingDriver(ITransportManager transportManager) : base(transportManager)
        {
        }

        public override string ProtocolCode => "reading";
        public override string ProtocolName => "Reading Driver";
        public override string DefaultTransportCode => "fake";
        protected override string[] SupportedTransportCodes => new[] { "fake" };

        protected override ConnectionBase CreateConnection(ConnectionString connectionString,
            ITransportInstance transportInstance, IPlcAuthentication? authentication)
        {
            connectionString.GetParameter("request-timeout-ms");
            if (connectionString.GetParameter("pdu-size") == "0")
            {
                throw new PlcConnectionException("pdu-size must be positive");
            }
            return new FakeConnection(connectionString, transportInstance);
        }
    }

    public class UnknownOptionReporterTests
    {
        private static (ReadingDriver Driver, RecordingLogger Logger) Driver()
        {
            var transports = new DefaultTransportManager(new ITransport[]
            {
                new DeclaringTransport("fake", "connect-timeout-ms", "no-delay"),
                new DeclaringTransport("serial", "baud-rate")
            });
            var logger = new RecordingLogger();
            return (new ReadingDriver(transports) { Logger = logger }, logger);
        }

        [Fact]
        public void An_option_nothing_reads_is_reported_with_a_warning()
        {
            var (driver, logger) = Driver();

            using var connection = driver.Connect(
                "reading://h?request-timeout-ms=5&fake.no-delay=true&unit-identifier=5&allow-unsupported-transport=false");

            Assert.Equal(new[] { "Connection string option unit-identifier is not known to driver reading and is ignored" },
                logger.Warnings);
        }

        [Fact]
        public void The_warning_suggests_a_read_or_declared_option_close_to_the_unknown_one()
        {
            var (driver, logger) = Driver();

            using var connection = driver.Connect("reading://h?request-timeut-ms=5&fake.connect-timeout=7");

            Assert.Equal(new[]
            {
                "Connection string option fake.connect-timeout is not known to driver reading and is ignored; did you mean fake.connect-timeout-ms?",
                "Connection string option request-timeut-ms is not known to driver reading and is ignored; did you mean request-timeout-ms?"
            }, logger.Warnings);
        }

        [Fact]
        public void An_option_of_another_transport_is_reported_as_belonging_to_it()
        {
            var (driver, logger) = Driver();

            using var connection = driver.Connect("reading://h?serial.baud-rate=9600");

            Assert.Equal(new[]
            {
                "Connection string option serial.baud-rate of driver reading belongs to transport serial, which this connection does not use (fake), and is ignored"
            }, logger.Warnings);
        }

        [Fact]
        public void A_repeated_option_that_is_read_is_reported_as_not_unique()
        {
            var (driver, logger) = Driver();

            using var connection = driver.Connect("reading://h?request-timeout-ms=5&request-timeout-ms=6");

            Assert.Equal(new[] { "Option request-timeout-ms must be unique; the first value is used" }, logger.Warnings);
        }

        [Fact]
        public void Options_are_reported_also_when_the_driver_refuses_a_value()
        {
            var (driver, logger) = Driver();

            Assert.Throws<PlcConnectionException>(() => driver.Connect("reading://h?pdu-size=0&pdu-sise=3"));

            Assert.Equal(new[]
            {
                "Connection string option pdu-sise is not known to driver reading and is ignored; did you mean pdu-size?"
            }, logger.Warnings);
        }

        [Fact]
        public void The_connection_logs_where_the_driver_logs()
        {
            var (driver, logger) = Driver();

            using var connection = (ConnectionBase)driver.Connect("reading://h");

            Assert.Same(logger, connection.Logger);
        }

        [Fact]
        public void Names_that_differ_only_in_case_are_unknown()
        {
            var (driver, logger) = Driver();

            using var connection = driver.Connect("reading://h?Request-Timeout-Ms=5");

            Assert.Single(logger.Warnings);
            Assert.Contains("Request-Timeout-Ms", logger.Warnings.Single());
        }
    }
}
