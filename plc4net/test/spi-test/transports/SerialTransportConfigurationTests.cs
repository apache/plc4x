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

using System.IO.Ports;
using System.Linq;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.transports.serial;
using Xunit;

namespace org.apache.plc4net.spi.test.transports
{
    public class SerialTransportConfigurationTests
    {
        private static SerialTransportConfiguration Configure(string connectionString)
        {
            var parsed = ConnectionString.Parse(connectionString);
            return Assert.IsType<SerialTransportConfiguration>(
                new SerialTransport().CreateConfiguration(parsed.Parameters));
        }

        [Fact]
        public void Defaults_are_those_of_plc4go_and_plc4j()
        {
            var config = Configure("modbus-rtu:serial://COM1");

            Assert.Equal(9600, config.BaudRate);
            Assert.Equal(8, config.DataBits);
            Assert.Equal(Parity.None, config.Parity);
            Assert.Equal(StopBits.One, config.StopBits);
            Assert.Equal(Handshake.None, config.Handshake);
            Assert.Equal(1000, config.ReadTimeout);
            Assert.Equal(1000, config.WriteTimeout);
        }

        [Fact]
        public void The_options_have_the_names_and_values_of_plc4go()
        {
            var config = Configure(
                "modbus-rtu:serial://COM1?serial.baud-rate=19200&serial.data-bits=7" +
                "&serial.parity=Even&serial.stop-bits=2&serial.flow-control=RTS_CTS" +
                "&serial.read-timeout-ms=250&serial.write-timeout-ms=500");

            Assert.Equal(19200, config.BaudRate);
            Assert.Equal(7, config.DataBits);
            Assert.Equal(Parity.Even, config.Parity);
            Assert.Equal(StopBits.Two, config.StopBits);
            Assert.Equal(Handshake.RequestToSend, config.Handshake);
            Assert.Equal(250, config.ReadTimeout);
            Assert.Equal(500, config.WriteTimeout);
        }

        [Fact]
        public void The_transport_declares_the_options_it_reads()
        {
            Assert.Equal(new[]
            {
                "serial.baud-rate", "serial.data-bits", "serial.flow-control", "serial.parity",
                "serial.read-timeout-ms", "serial.stop-bits", "serial.write-timeout-ms"
            }, new SerialTransport().OptionNames.OrderBy(name => name));
        }

        [Theory]
        // Unprefixed, and the names this transport had before; plc4go and plc4j read none of them.
        [InlineData("baud-rate=19200")]
        [InlineData("serial.read-timeout=5")]
        [InlineData("serial.handshake=XOnXOff")]
        [InlineData("serial.receive-buffer-size=10")]
        public void Other_names_are_not_read(string parameter)
        {
            var config = Configure("modbus-rtu:serial://COM1?" + parameter);

            Assert.Equal(9600, config.BaudRate);
            Assert.Equal(1000, config.ReadTimeout);
            Assert.Equal(Handshake.None, config.Handshake);
            Assert.Equal(81920, config.ReceiveBufferSize);
        }

        [Theory]
        [InlineData("serial.baud-rate=")]
        [InlineData("serial.parity")]
        [InlineData("serial.baud-rate=0")]
        [InlineData("serial.data-bits=4")]
        [InlineData("serial.data-bits=9")]
        [InlineData("serial.write-timeout-ms=-1")]
        [InlineData("serial.read-timeout-ms=soon")]
        [InlineData("serial.parity=99")]
        [InlineData("serial.stop-bits=One")]
        [InlineData("serial.stop-bits=1.5")]
        [InlineData("serial.flow-control=dtr")]
        public void A_value_that_is_not_valid_is_an_error_that_names_the_option(string parameter)
        {
            var error = Assert.Throws<TransportException>(
                () => Configure("modbus-rtu:serial://COM1?" + parameter));

            Assert.Contains(parameter.Split('=')[0], error.Message);
        }

        [Fact]
        public void A_timeout_of_zero_waits_without_a_limit()
        {
            // plc4go: 0 means blocking reads and no write timeout. SerialPort writes that as -1.
            var config = Configure("modbus-rtu:serial://COM1?serial.read-timeout-ms=0&serial.write-timeout-ms=0");

            Assert.Equal(SerialPort.InfiniteTimeout, config.ReadTimeout);
            Assert.Equal(SerialPort.InfiniteTimeout, config.WriteTimeout);
            using var port = new SerialPort { ReadTimeout = config.ReadTimeout, WriteTimeout = config.WriteTimeout };
        }
    }
}
