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
using System.IO;
using System.Linq;
using System.Text.RegularExpressions;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.drivers.options;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.tools.codegen.options;
using org.apache.plc4net.transports.tcp;
using Xunit;
using static org.apache.plc4net.drivers.s7.test.ConnectionTestSupport;

namespace org.apache.plc4net.drivers.s7.test
{
    /// <summary>
    /// The S7 driver of plc4net against s7.options, the description of the connection options that plc4j and
    /// plc4go are checked against too: the generated code is current, the driver reads the options only through
    /// it, and its transport, port and default transport are the declared ones. A drift between the
    /// specification and plc4net fails here.
    /// </summary>
    public class S7OptionsParityTests
    {
        private static string RepositoryFile(params string[] path) =>
            Path.Combine(new[] { RepoPaths.FindRepoRoot() }.Concat(path).ToArray());

        private static string SpecificationFile => RepositoryFile(
            "protocols", "s7", "src", "main", "resources", "protocols", "s7", "s7.options");

        [Fact]
        public void The_generated_code_is_what_the_generator_makes_of_s7_options()
        {
            var spec = new OptionsParser().Parse(File.ReadAllText(SpecificationFile), "s7.options");

            Assert.Equal(S7OptionsSpecification.Sha256, spec.Sha256);
            var generated = new CSharpOptionsGenerator(spec, "org.apache.plc4net.drivers.s7").Generate();
            var checkedIn = File.ReadAllText(RepositoryFile("plc4net", "drivers", "s7", "model", "S7Options.cs"))
                .Replace("\r\n", "\n");
            Assert.Equal(generated, checkedIn);
        }

        [Fact]
        public void Every_driver_of_the_specification_is_here()
        {
            Assert.Empty(S7OptionsSpecification.DriversNotHere);
        }

        public static TheoryData<string> DriverFiles => new()
        {
            "S7Connection.cs", "S7Driver.cs", "S7MessageCodec.cs", "S7Tag.cs", "S7StaticHelper.Manual.cs",
            "S7AlarmSubscription.cs", "S7CyclicSubscription.cs"
        };

        /// <summary>
        /// A declared option is read by the generated code only: a hand-written lookup of the same name could give
        /// it another default or accept other values.
        /// </summary>
        [Theory]
        [MemberData(nameof(DriverFiles))]
        public void No_declared_option_is_read_by_hand(string file)
        {
            var source = File.ReadAllText(RepositoryFile("plc4net", "drivers", "s7", file));
            var declared = S7Options.Declarations.Select(declaration => declaration.Name).ToHashSet();

            var literals = Regex.Matches(source, "\"([a-z][a-z0-9.-]*)\"").Select(match => match.Groups[1].Value);

            Assert.DoesNotContain(literals, declared.Contains);
        }

        [Fact]
        public void The_connection_parses_the_generated_options()
        {
            var source = File.ReadAllText(RepositoryFile("plc4net", "drivers", "s7", "S7Connection.cs"));
            Assert.Contains("S7Options.Parse(new OptionReader(connectionString))", source);
        }

        [Fact]
        public void The_generated_parser_reads_every_option_plc4net_has_and_nothing_else()
        {
            var reader = new OptionReader(new Dictionary<string, string>());
            S7Options.Parse(reader);
            Assert.Equal(
                S7Options.Declarations.Where(declaration => declaration.NotHere == null)
                    .Select(declaration => declaration.Name).OrderBy(name => name),
                reader.Read.OrderBy(name => name));
        }

        /// <summary>
        /// The connection reads every option the specification declares for plc4net, and the two TSAP options of
        /// plc4j's COTP transport, which the specification leaves to the transport; nothing else.
        /// </summary>
        [Fact]
        public void The_connection_reads_the_declared_options_and_the_tsaps()
        {
            var connectionString = ConnectionString.Parse("s7://192.168.0.1");

            _ = new S7Connection(connectionString, NewTransport());

            var declared = S7Options.Declarations.Where(declaration => declaration.NotHere == null)
                .Select(declaration => declaration.Name);
            Assert.Equal(declared.Concat(new[] { "cotp.local-tsap", "cotp.remote-tsap" }).OrderBy(name => name),
                connectionString.ReadParameters.OrderBy(name => name));
        }

        [Fact]
        public void An_option_plc4net_does_not_have_is_not_read()
        {
            var connectionString = ConnectionString.Parse("s7://192.168.0.1?ha-heartbeat-interval-ms=1&ha-failover-timeout-ms=1");

            _ = new S7Connection(connectionString, NewTransport());

            Assert.DoesNotContain("ha-heartbeat-interval-ms", connectionString.ReadParameters);
            Assert.DoesNotContain("ha-failover-timeout-ms", connectionString.ReadParameters);
        }

        /// <summary>
        /// The device groups map to the protocol's DeviceGroup by name, as plc4go maps them; every declared value
        /// has its value there.
        /// </summary>
        [Fact]
        public void Every_declared_device_group_is_a_device_group_of_the_protocol()
        {
            Assert.Equal(DeviceGroupNames.All.OrderBy(name => name),
                Enum.GetNames<readwrite.model.DeviceGroup>().OrderBy(name => name));
            foreach (var deviceGroup in Enum.GetValues<DeviceGroup>())
            {
                Assert.Equal((int)Enum.Parse<readwrite.model.DeviceGroup>(deviceGroup.Name()),
                    S7Connection.DeviceGroupValue(deviceGroup));
            }
        }

        [Fact]
        public void Every_declared_controller_type_is_a_controller_type_of_the_protocol()
        {
            Assert.Equal(ControllerTypeNames.All.OrderBy(name => name),
                Enum.GetNames<readwrite.model.ControllerType>().OrderBy(name => name));
        }

        [Fact]
        public void The_default_transport_and_port_are_the_declared_ones()
        {
            Assert.Equal(S7Options.DefaultTransport, new S7Driver(new DefaultTransportManager()).DefaultTransportCode);
            Assert.Equal(S7Driver.DefaultPort, S7Options.DefaultPorts["cotp"]);
        }

        [Fact]
        public void Each_declared_transport_is_registered_with_its_port()
        {
            var manager = new DefaultTransportManager();
            _ = new S7Driver(manager);

            foreach (var transport in S7Options.Transports.Where(transport => transport.NotHere == null))
            {
                var registered = manager.GetTransport(transport.Code);
                Assert.NotNull(registered);
                var configuration = registered!.CreateConfiguration(new Dictionary<string, string>());
                Assert.Equal(transport.Port, Assert.IsAssignableFrom<TcpTransportConfiguration>(configuration).DefaultPort);
            }
        }

        [Fact]
        public void A_transport_plc4net_lacks_is_refused()
        {
            var driver = new S7Driver(new DefaultTransportManager());

            foreach (var transport in S7Options.Transports.Where(transport => transport.NotHere != null))
            {
                var exception = Assert.Throws<PlcConnectionException>(
                    () => driver.Connect($"s7:{transport.Code}://127.0.0.1"));
                Assert.Contains($"Transport '{transport.Code}' is not supported", exception.Message);
            }
        }
    }
}
