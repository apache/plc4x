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
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.transports.tcp;
using Xunit;

namespace org.apache.plc4net.spi.test.transports
{
    /// <summary>
    /// Covers how the TCP transport reads its options out of a connection string.
    /// </summary>
    /// <remarks>
    /// The names and the prefix are those of plc4j and plc4go: the option is written with the code of the
    /// transport in use as its prefix (tcp.connect-timeout-ms; cotp.connect-timeout-ms when COTP runs over TCP),
    /// with plc4j's TcpTransportConfiguration names. Neither reads the unprefixed name, so it is not read here.
    /// </remarks>
    public class TcpTransportConfigurationTests
    {
        private static TcpTransportConfiguration Configure(string connectionString)
            => Configure(new TcpTransport(), connectionString);

        private static TcpTransportConfiguration Configure(ITransport transport, string connectionString)
        {
            var parsed = ConnectionString.Parse(connectionString);
            return Assert.IsType<TcpTransportConfiguration>(transport.CreateConfiguration(parsed.Parameters));
        }

        [Fact]
        public void Defaults_apply_when_no_parameters_are_given()
        {
            var config = Configure("modbus-tcp://10.0.0.9:502");

            Assert.True(config.TcpNoDelay);
            Assert.True(config.KeepAlive);
            // plc4go's default; plc4j's is 5000.
            Assert.Equal(1000, config.ConnectTimeout);
            Assert.Equal(81920, config.ReceiveBufferSize);
            Assert.Equal(-1, config.DefaultPort);
        }

        [Fact]
        public void The_options_have_the_names_of_plc4j_and_plc4go()
        {
            var config = Configure(
                "s7:tcp://10.0.0.5:102?tcp.connect-timeout-ms=250&tcp.no-delay=false&tcp.keep-alive=false" +
                "&tcp.send-buffer-size=4096&tcp.receive-buffer-size=1024&tcp.local-address=127.0.0.1&tcp.local-port=9000");

            Assert.Equal(250, config.ConnectTimeout);
            Assert.False(config.TcpNoDelay);
            Assert.False(config.KeepAlive);
            Assert.Equal(4096, config.SendBufferSize);
            Assert.Equal(1024, config.ReceiveBufferSize);
            Assert.Equal("127.0.0.1", config.LocalAddress);
            Assert.Equal(9000, config.LocalPort);
        }

        [Theory]
        // Unprefixed, and the names this transport had before; plc4j and plc4go read none of them.
        [InlineData("?connect-timeout-ms=250&no-delay=false")]
        [InlineData("?tcp.connect-timeout=250&tcp.tcp-no-delay=false")]
        [InlineData("?connect-timeout=250&tcp-no-delay=false")]
        [InlineData("?tcp.default-port=503&default-port=503")]
        public void Other_names_are_not_read(string parameters)
        {
            var config = Configure("modbus-tcp://10.0.0.9:502" + parameters);

            Assert.Equal(1000, config.ConnectTimeout);
            Assert.True(config.TcpNoDelay);
            Assert.Equal(-1, config.DefaultPort);
        }

        [Fact]
        public void The_prefix_is_the_code_of_the_transport_in_use()
        {
            var tls = Configure(new TlsTransport(), "modbus-tcp:tls://h?tcp.connect-timeout-ms=250&tls.no-delay=false");
            Assert.Equal(1000, tls.ConnectTimeout);
            Assert.False(tls.TcpNoDelay);

            var cotp = Configure(new org.apache.plc4net.transports.cotp.CotpTransport(102),
                "s7://h?tcp.connect-timeout-ms=250&cotp.keep-alive=false");
            Assert.Equal(1000, cotp.ConnectTimeout);
            Assert.False(cotp.KeepAlive);
        }

        [Fact]
        public void The_transports_declare_the_options_they_read()
        {
            Assert.Equal(new[]
            {
                "tcp.connect-timeout-ms", "tcp.keep-alive", "tcp.local-address", "tcp.local-port", "tcp.no-delay",
                "tcp.receive-buffer-size", "tcp.send-buffer-size"
            }, new TcpTransport().OptionNames.OrderBy(name => name));
            Assert.Contains("tls.trust-store", new TlsTransport().OptionNames);
            Assert.Contains("tls.connect-timeout-ms", new TlsTransport().OptionNames);
            Assert.DoesNotContain(new TcpTransport().OptionNames, name => name.Contains("trust-store"));
            Assert.Equal(new TcpTransport().OptionNames.Select(name => name.Replace("tcp.", "cotp.")).OrderBy(name => name),
                new org.apache.plc4net.transports.cotp.CotpTransport().OptionNames.OrderBy(name => name));
        }

        [Theory]
        [InlineData("tcp.connect-timeout-ms=soon")]
        [InlineData("tcp.connect-timeout-ms=-1")]
        [InlineData("tcp.receive-buffer-size=0")]
        [InlineData("tcp.receive-buffer-size=-100")]
        [InlineData("tcp.local-port=65536")]
        [InlineData("tcp.no-delay=yes")]
        public void A_value_that_is_not_valid_is_an_error_that_names_the_option(string parameter)
        {
            // plc4go refuses a tcp.connect-timeout-ms that is no number instead of taking the default.
            var error = Assert.Throws<TransportException>(() => Configure("modbus-tcp://10.0.0.9:502?" + parameter));

            Assert.Contains(parameter.Substring(0, parameter.IndexOf('=')), error.Message);
        }

        [Theory]
        // plc4go's transports take a present option's first value as it is, so an empty or bare one is refused
        // (strconv.ParseUint("") fails); only a driver option falls back to its default when it is empty.
        [InlineData("tcp.connect-timeout-ms=", "tcp.connect-timeout-ms")]
        [InlineData("tcp.no-delay", "tcp.no-delay")]
        [InlineData("tcp.local-port=", "tcp.local-port")]
        public void An_empty_value_is_an_error_as_in_plc4go(string parameter, string option)
        {
            var error = Assert.Throws<TransportException>(() => Configure("modbus-tcp://10.0.0.9:502?" + parameter));

            Assert.Contains($"\"{option}\": invalid value \"\"", error.Message);
        }

        [Fact]
        public void Parameters_of_other_transports_are_ignored()
        {
            var config = Configure("modbus-tcp://10.0.0.9:502?serial.baud-rate=9600");

            Assert.Equal(1000, config.ConnectTimeout);
            Assert.True(config.TcpNoDelay);
        }
    }
}
