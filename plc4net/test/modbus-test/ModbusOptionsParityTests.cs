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
using System.IO;
using System.Linq;
using System.Text.RegularExpressions;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.drivers.options;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.tools.codegen.options;
using org.apache.plc4net.transports.tcp;
using org.apache.plc4net.transports.udp;
using Xunit;

namespace org.apache.plc4net.drivers.modbus.test
{
    /// <summary>
    /// The Modbus drivers of plc4net against modbus.options, the description of the connection options that
    /// plc4j, plc4go and plc4py are checked against too: the generated code is current, the drivers read the
    /// options only through it, and their transports, ports and default transport are the declared ones. A drift
    /// between the specification and plc4net fails here.
    /// </summary>
    public class ModbusOptionsParityTests
    {
        private static string RepositoryFile(params string[] path) =>
            Path.Combine(new[] { RepoPaths.FindRepoRoot() }.Concat(path).ToArray());

        private static string SpecificationFile => RepositoryFile(
            "protocols", "modbus", "src", "main", "resources", "protocols", "modbus", "modbus.options");

        [Fact]
        public void The_generated_code_is_what_the_generator_makes_of_modbus_options()
        {
            var spec = new OptionsParser().Parse(File.ReadAllText(SpecificationFile), "modbus.options");

            Assert.Equal(ModbusOptionsSpecification.Sha256, spec.Sha256);
            var generated = new CSharpOptionsGenerator(spec, "org.apache.plc4net.drivers.modbus").Generate();
            var checkedIn = File.ReadAllText(RepositoryFile("plc4net", "drivers", "modbus", "model", "ModbusOptions.cs"))
                .Replace("\r\n", "\n");
            Assert.Equal(generated, checkedIn);
        }

        [Fact]
        public void Every_driver_of_the_specification_is_here()
        {
            Assert.Empty(ModbusOptionsSpecification.DriversNotHere);
        }

        public static TheoryData<string> DriverFiles => new()
        {
            "ModbusConnectionBase.cs", "ModbusTcpConnection.cs", "ModbusRtuConnection.cs", "ModbusAsciiConnection.cs",
            "ModbusTcpDriver.cs", "ModbusRtuDriver.cs", "ModbusAsciiDriver.cs"
        };

        /// <summary>
        /// A declared option is read by the generated code only: a hand-written lookup of the same name could give
        /// it another default or accept other values.
        /// </summary>
        [Theory]
        [MemberData(nameof(DriverFiles))]
        public void No_declared_option_is_read_by_hand(string file)
        {
            var source = File.ReadAllText(RepositoryFile("plc4net", "drivers", "modbus", file));
            var declared = ModbusTcpOptions.Declarations.Concat(ModbusRtuOptions.Declarations)
                .Concat(ModbusAsciiOptions.Declarations).Select(declaration => declaration.Name).ToHashSet();

            var literals = Regex.Matches(source, "\"([a-z][a-z0-9.-]*)\"").Select(match => match.Groups[1].Value);

            Assert.DoesNotContain(literals, declared.Contains);
        }

        [Fact]
        public void Each_connection_parses_its_own_drivers_options()
        {
            foreach (var (file, options) in new[]
                     {
                         ("ModbusTcpConnection.cs", "ModbusTcpOptions"),
                         ("ModbusRtuConnection.cs", "ModbusRtuOptions"),
                         ("ModbusAsciiConnection.cs", "ModbusAsciiOptions")
                     })
            {
                var source = File.ReadAllText(RepositoryFile("plc4net", "drivers", "modbus", file));
                Assert.Contains($"{options}.Parse(new OptionReader(connectionString))", source);
            }
        }

        [Fact]
        public void The_generated_parser_reads_every_option_plc4net_has_and_nothing_else()
        {
            foreach (var (declarations, parse) in new (IReadOnlyList<OptionDeclaration>, System.Action<OptionReader>)[]
                     {
                         (ModbusTcpOptions.Declarations, reader => ModbusTcpOptions.Parse(reader)),
                         (ModbusRtuOptions.Declarations, reader => ModbusRtuOptions.Parse(reader)),
                         (ModbusAsciiOptions.Declarations, reader => ModbusAsciiOptions.Parse(reader))
                     })
            {
                var reader = new OptionReader(new Dictionary<string, string>());
                parse(reader);
                Assert.Equal(
                    declarations.Where(declaration => declaration.NotHere == null).Select(declaration => declaration.Name)
                        .OrderBy(name => name),
                    reader.Read.OrderBy(name => name));
            }
        }

        [Fact]
        public void The_default_transports_are_the_declared_ones()
        {
            Assert.Equal(ModbusTcpOptions.DefaultTransport, new ModbusTcpDriver(new DefaultTransportManager()).DefaultTransportCode);
            Assert.Equal(ModbusRtuOptions.DefaultTransport, new ModbusRtuDriver(new DefaultTransportManager()).DefaultTransportCode);
            Assert.Equal(ModbusAsciiOptions.DefaultTransport, new ModbusAsciiDriver(new DefaultTransportManager()).DefaultTransportCode);
            Assert.Equal(ModbusTcpDriver.DefaultPort, ModbusTcpOptions.DefaultPorts["tcp"]);
        }

        public static TheoryData<string> Drivers => new() { "modbus-tcp", "modbus-rtu", "modbus-ascii" };

        [Theory]
        [MemberData(nameof(Drivers))]
        public void Each_declared_transport_is_registered_with_its_port(string protocol)
        {
            var manager = new DefaultTransportManager();
            var (_, transports, _) = DriverFor(protocol, manager);

            foreach (var transport in transports.Where(transport => transport.NotHere == null))
            {
                var registered = manager.GetTransport(transport.Code);
                Assert.NotNull(registered);
                var configuration = registered!.CreateConfiguration(new Dictionary<string, string>());
                int? port = configuration switch
                {
                    TcpTransportConfiguration tcp => tcp.DefaultPort,
                    UdpTransportConfiguration udp => udp.DefaultPort,
                    _ => null
                };
                Assert.Equal(transport.Port, port);
            }
        }

        [Theory]
        [MemberData(nameof(Drivers))]
        public void A_transport_plc4net_lacks_is_refused(string protocol)
        {
            var (driver, transports, _) = DriverFor(protocol, new DefaultTransportManager());

            foreach (var transport in transports.Where(transport => transport.NotHere != null))
            {
                var exception = Assert.Throws<PlcConnectionException>(
                    () => driver.Connect($"{protocol}:{transport.Code}://127.0.0.1"));
                Assert.Contains($"Transport '{transport.Code}' is not supported", exception.Message);
            }
        }

        private static (DriverBase Driver, IReadOnlyList<TransportDeclaration> Transports, string DefaultTransport)
            DriverFor(string protocol, ITransportManager manager) => protocol switch
        {
            "modbus-tcp" => (new ModbusTcpDriver(manager), ModbusTcpOptions.Transports, ModbusTcpOptions.DefaultTransport),
            "modbus-rtu" => (new ModbusRtuDriver(manager), ModbusRtuOptions.Transports, ModbusRtuOptions.DefaultTransport),
            _ => (new ModbusAsciiDriver(manager), ModbusAsciiOptions.Transports, ModbusAsciiOptions.DefaultTransport)
        };
    }
}
