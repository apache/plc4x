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
using System.Globalization;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using org.apache.plc4net.api.value;
using org.apache.plc4net.drivers.s7.readwrite.model;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.messages;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.drivers.subscriptions;
using org.apache.plc4net.spi.model.values;
using org.apache.plc4net.types;
using Xunit;
using static org.apache.plc4net.drivers.s7.test.ConnectionTestSupport;

namespace org.apache.plc4net.drivers.s7.test
{
    /// <summary>
    /// The S7 connection against a transport that plays the CPU: what goes on the wire for each kind
    /// of tag, and how each kind of answer becomes a value or a response code. The first request
    /// after the connection carries TPDU reference 2, since Setup Communication took 1.
    /// </summary>
    public class S7ConnectionTests
    {
        private const byte DirectPeripheralAccess = 0x80;
        private const byte Inputs = 0x81;
        private const byte Outputs = 0x82;
        private const byte Flags = 0x83;
        private const byte DataBlocks = 0x84;

        private static byte[] Hex(string hex)
            => Enumerable.Range(0, hex.Length / 2)
                .Select(i => byte.Parse(hex.Substring(i * 2, 2), NumberStyles.HexNumber, CultureInfo.InvariantCulture))
                .ToArray();

        // ── Connect ────────────────────────────────────────────

        [Fact]
        public void Connect_sends_the_plc4j_TSAPs_in_the_connection_request()
        {
            // remote = PG_OR_PC (0x01), rack 0, slot 1 -> 0x0101; local = OTHERS (0x03), rack 1, slot 1 ->
            // 0x0311. A wrong shift, a byte swap or a renamed parameter would turn this red.
            var transport = Ready();

            Connect(transport);

            var cr = Frames(transport.GetAllWrittenData())[0];
            Assert.Equal(0xC1, cr[14]); // calling TSAP
            Assert.Equal(0x03, cr[16]);
            Assert.Equal(0x11, cr[17]);
            Assert.Equal(0xC2, cr[18]); // called TSAP
            Assert.Equal(0x01, cr[20]);
            Assert.Equal(0x01, cr[21]);
        }

        [Theory]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=2&cotp.remote-slot=3", 0x01, 0x23)]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=0&cotp.remote-slot=1&cotp.remote-device-group=OTHERS", 0x03, 0x01)]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=0&cotp.remote-slot=1&cotp.remote-device-group=OS", 0x02, 0x01)]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=3&cotp.remote-slot=4&cotp.remote-tsap=768", 0x03, 0x00)] // wins over rack and slot
        [InlineData("s7://192.168.0.1?cotp.remote-tsap=0300", 0x01, 0x2C)] // decimal 300, as plc4j reads it
        // A rack or slot beyond four bits is encoded as plc4j's S7TsapIdEncoder and plc4go's encodeS7TsapId encode
        // it, not refused: rack 16 reaches the device group's byte, a negative rack fills it, slot 20 keeps 4.
        [InlineData("s7://192.168.0.1?cotp.remote-rack=16&cotp.remote-slot=1", 0x01, 0x01)]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=-1&cotp.remote-slot=0", 0xFF, 0xF0)]
        [InlineData("s7://192.168.0.1?cotp.remote-rack=3&cotp.remote-slot=20", 0x01, 0x34)]
        public void The_remote_TSAP_comes_from_the_rack_slot_and_device_group_or_from_the_parameter(
            string uri, int high, int low)
        {
            var transport = Ready();

            Connect(transport, uri);

            var cr = Frames(transport.GetAllWrittenData())[0];
            Assert.Equal(0xC2, cr[18]);
            Assert.Equal(high, cr[20]);
            Assert.Equal(low, cr[21]);
        }

        [Fact]
        public void The_local_TSAP_can_be_given_too()
        {
            var transport = Ready();

            Connect(transport, "s7://192.168.0.1?cotp.local-tsap=19799"); // 0x4D57

            var cr = Frames(transport.GetAllWrittenData())[0];
            Assert.Equal(0xC1, cr[14]);
            Assert.Equal(0x4D, cr[16]);
            Assert.Equal(0x57, cr[17]);
        }

        [Fact]
        public void Connect_runs_Setup_Communication_and_records_the_PDU_length_the_CPU_grants()
        {
            var transport = Ready(240);

            var connection = Connect(transport);

            var frames = Frames(transport.GetAllWrittenData());
            Assert.Equal(2, frames.Count); // the Connection Request, then Setup Communication
            Assert.Equal(S7Frames.SetupRequest(1, 1008), frames[1]);
            Assert.Equal(240, connection.NegotiatedPduLength);
        }

        [Fact]
        public void The_PDU_length_that_is_asked_for_comes_from_the_connection_string()
        {
            var transport = Ready(480);

            var connection = Connect(transport, S7Uri + "&pdu-size=480");

            // As plc4go and plc4j: the TPDU of 512 bytes holds 480, and 16 bytes of it are not the PDU's.
            Assert.Equal(S7Frames.SetupRequest(1, 496), Frames(transport.GetAllWrittenData())[1]);
            Assert.Equal(480, connection.NegotiatedPduLength);
        }

        [Fact]
        public void A_PDU_size_and_job_counts_of_0_are_accepted_and_the_CPU_s_PDU_length_is_taken()
        {
            // plc4go and plc4j accept 0 for the three (s7.options: range 0..65535). A pdu-size of 0 is held by the
            // smallest TPDU, 128 bytes, so 112 is asked for; the CPU's larger length is taken, as in plc4j.
            var transport = Ready(240);

            var connection = Connect(transport, S7Uri + "&pdu-size=0&max-amq-caller=0&max-amq-callee=0");

            Assert.Equal(S7Frames.SetupRequest(1, 112, 0, 0), Frames(transport.GetAllWrittenData())[1]);
            Assert.Equal(240, connection.NegotiatedPduLength);
        }

        [Theory]
        // plc4j's DriverContextTest / plc4go's getNearestMatchingTpduSize: the TPDU size that holds pdu-size less 16.
        [InlineData(0, 112)]
        [InlineData(128, 112)]
        [InlineData(129, 240)]
        [InlineData(240, 240)]
        [InlineData(480, 496)]
        [InlineData(960, 1008)]
        [InlineData(1024, 1008)]
        [InlineData(1920, 2032)]
        [InlineData(8192, 8176)]
        [InlineData(65535, 8176)]
        public void The_PDU_length_asked_for_is_that_of_the_TPDU_that_holds_pdu_size(int pduSize, int asked)
        {
            Assert.Equal(asked, S7Connection.RequestedPduLength(pduSize, ControllerType.Any));
        }

        [Theory]
        // plc4j (S7DriverContext) and plc4go (NewDriverContext) take 480 for a LOGO when pdu-size is 1024, and ask
        // for the TPDU of 512 bytes less 16.
        [InlineData("&controller-type=LOGO", 496)]
        [InlineData("&controller-type=LOGO&pdu-size=1024", 496)]
        [InlineData("&controller-type=LOGO&pdu-size=960", 1008)]
        [InlineData("&controller-type=S7_200", 1008)]
        [InlineData("&controller-type=S7_1500", 1008)]
        public void A_LOGO_is_asked_for_a_small_PDU(string options, int pduLength)
        {
            var transport = Ready(240);

            Connect(transport, S7Uri + options);

            Assert.Equal(S7Frames.SetupRequest(1, (ushort)pduLength), Frames(transport.GetAllWrittenData())[1]);
        }

        [Fact]
        public void The_job_counts_that_are_asked_for_come_from_the_connection_string()
        {
            var transport = Ready(240);

            Connect(transport, S7Uri + "&max-amq-caller=65535&max-amq-callee=3");

            Assert.Equal(S7Frames.SetupRequest(1, 1008, 65535, 3), Frames(transport.GetAllWrittenData())[1]);
        }

        [Fact]
        public void A_PDU_length_larger_than_asked_for_is_taken_as_plc4j_and_plc4go_take_it()
        {
            var transport = Ready(1025);

            var connection = Connect(transport);

            Assert.Equal(1025, connection.NegotiatedPduLength);
        }

        [Theory]
        [InlineData("", 239)]
        [InlineData("", 0)]
        [InlineData("&pdu-size=0", 111)]
        public void Connect_rejects_a_PDU_length_below_what_every_S7_device_supports(string options, int granted)
        {
            var transport = Ready((ushort)granted);

            var exception = Assert.Throws<PlcConnectionException>(() => Connect(transport, S7Uri + options));

            Assert.Contains($"invalid PDU length {granted}", exception.Message);
        }

        [Fact]
        public void Connect_fails_cleanly_when_the_CPU_does_not_answer_Setup_Communication()
        {
            var transport = NewTransport();
            transport.InjectTestData(S7Frames.ConnectionConfirm());

            var exception = Assert.Throws<PlcConnectionException>(() => Connect(transport, S7Uri + "&read-timeout-ms=100"));

            Assert.Contains("Setup Communication", exception.Message);
        }

        [Fact]
        public void Connect_reports_a_refusal_of_Setup_Communication_with_the_hint_for_PUT_GET()
        {
            var transport = NewTransport();
            transport.InjectTestData(S7Frames.ConnectionConfirm());
            transport.InjectTestData(S7Frames.Dt(S7Frames.Refusal(1, 0x81, 0x04)));

            var exception = Assert.Throws<PlcConnectionException>(() => Connect(transport));

            Assert.Contains("0x8104", exception.Message);
            Assert.Contains("PUT/GET", exception.Message);
        }

        [Fact]
        public void Connect_over_a_transport_that_is_not_cotp_is_rejected()
        {
            var connection = new S7Connection(ConnectionString.Parse(S7Uri), NewTransport());

            var exception = Assert.Throws<PlcConnectionException>(() => connection.Connect());

            Assert.Contains("cotp", exception.Message);
        }

        [Theory]
        [InlineData("cotp.local-rack=x")]
        [InlineData("cotp.remote-rack=2147483648")]
        [InlineData("cotp.local-slot=1a")]
        [InlineData("cotp.remote-tsap=zz")]
        [InlineData("cotp.remote-tsap=65536")]
        // plc4j reads a TSAP as a decimal int (Integer.parseInt): 0x0300 is no number there, 0300 is 300.
        [InlineData("cotp.remote-tsap=0x0300")]
        [InlineData("cotp.local-tsap=4D57")]
        [InlineData("cotp.local-tsap=-5")]
        [InlineData("cotp.remote-device-group=BANANA")]
        [InlineData("cotp.local-device-group=256")]
        // The device groups are written as plc4j and plc4go write them: no other case, no short form, no number.
        [InlineData("cotp.remote-device-group=os")]
        [InlineData("cotp.remote-device-group=PG")]
        [InlineData("cotp.local-device-group=OTHER")]
        [InlineData("cotp.local-device-group=0x03")]
        [InlineData("cotp.remote-device-group=1")]
        [InlineData("cotp.remote-device-group=%20OS")]
        [InlineData("pdu-size=70000")]
        [InlineData("max-amq-callee=many")]
        [InlineData("max-amq-callee=65536")]
        // The controller types of plc4j and plc4go, written as they write them.
        [InlineData("controller-type=logo")]
        [InlineData("controller-type=S7-1200")]
        [InlineData("controller-type=S7_1600")]
        [InlineData("read-timeout-ms=0")]
        [InlineData("read-timeout-ms=soon")]
        // strconv.ParseInt / ParseUint, as plc4go parses them: no blanks, no sign on an unsigned number
        [InlineData("cotp.remote-slot=%201")]
        [InlineData("pdu-size=+480")]
        [InlineData("max-amq-caller=8%20")]
        public void A_bad_parameter_is_rejected_instead_of_replaced_by_a_default(string parameter)
        {
            Assert.Throws<PlcConnectionException>(
                () => new S7Connection(ConnectionString.Parse("s7://192.168.0.1?" + parameter), NewTransport()));
        }

        [Theory]
        [InlineData("cotp.remote-rack=15&cotp.remote-slot=15")]
        [InlineData("cotp.remote-device-group=PG_OR_PC&cotp.local-device-group=OTHERS")]
        [InlineData("cotp.remote-tsap=256&cotp.local-tsap=512")]
        [InlineData("pdu-size=480&max-amq-caller=4&max-amq-callee=4&read-timeout-ms=2000")]
        [InlineData("controller-type=ANY")]
        [InlineData("controller-type=S7_200")]
        [InlineData("controller-type=S7_300")]
        [InlineData("controller-type=S7_400")]
        [InlineData("controller-type=S7_1200")]
        [InlineData("controller-type=S7_1500")]
        [InlineData("controller-type=LOGO")]
        public void The_parameters_that_plc4j_knows_are_accepted(string parameters)
        {
            Assert.NotNull(new S7Connection(ConnectionString.Parse("s7://192.168.0.1?" + parameters), NewTransport()));
        }

        [Theory]
        // plc4j (S7CotpTransportConfiguration under the COTP transport's prefix) and plc4go read the rack and
        // slot as cotp.remote-rack and cotp.remote-slot; the unprefixed names are not read, so they leave the
        // default (rack 0, slot 0) and are reported as unknown.
        [InlineData("s7://192.168.0.1?remote-rack=2&remote-slot=3", 0x00)]
        // The first of a repeated option counts, as in plc4j and plc4go.
        [InlineData("s7://192.168.0.1?cotp.remote-slot=1&cotp.remote-slot=3", 0x01)]
        [InlineData("s7://192.168.0.1?cotp.remote-slot=3&cotp.remote-slot=1", 0x03)]
        public void The_rack_and_slot_are_read_as_plc4j_and_plc4go_read_them(string uri, int low)
        {
            var transport = Ready();

            Connect(transport, uri);

            var cr = Frames(transport.GetAllWrittenData())[0];
            Assert.Equal(0x01, cr[20]);
            Assert.Equal(low, cr[21]);
        }

        [Fact]
        public void A_bare_or_empty_option_means_the_default()
        {
            // Read as "true" and refused as no number before; plc4go reads it as empty, so the default.
            Assert.NotNull(new S7Connection(ConnectionString.Parse("s7://192.168.0.1?pdu-size&cotp.remote-rack="),
                NewTransport()));
        }

        // ── Reading ────────────────────────────────────────────

        [Theory]
        [InlineData("%DB1.DBX0.0:BOOL", 0x01, 1, DataBlocks, 0, 0, 1, 0x03)]
        [InlineData("%M0.0:BOOL", 0x01, 0, Flags, 0, 0, 1, 0x03)]
        [InlineData("%I0.3:BOOL", 0x01, 0, Inputs, 0, 3, 1, 0x03)]
        [InlineData("%Q7.7:BOOL", 0x01, 0, Outputs, 7, 7, 1, 0x03)]
        [InlineData("%DB1.DBB1:BYTE", 0x02, 1, DataBlocks, 1, 0, 1, 0x04)]
        [InlineData("%DB1.DBB1:SINT", 0x02, 1, DataBlocks, 1, 0, 1, 0x04)]
        [InlineData("%DB1.DBB1:USINT", 0x02, 1, DataBlocks, 1, 0, 1, 0x04)]
        [InlineData("%DB1.DBW2:WORD", 0x04, 1, DataBlocks, 2, 0, 2, 0x04)]
        [InlineData("%DB1.DBW10:INT", 0x05, 1, DataBlocks, 10, 0, 2, 0x05)]
        [InlineData("%DB1.DBW2:UINT", 0x05, 1, DataBlocks, 2, 0, 2, 0x05)]
        [InlineData("%DB1.DBD4:DWORD", 0x06, 1, DataBlocks, 4, 0, 4, 0x04)]
        [InlineData("%DB1.DBD4:DINT", 0x07, 1, DataBlocks, 4, 0, 4, 0x04)]
        [InlineData("%DB1.DBD4:UDINT", 0x07, 1, DataBlocks, 4, 0, 4, 0x04)]
        [InlineData("%DB5.DBD8:REAL", 0x08, 5, DataBlocks, 8, 0, 4, 0x07)]
        [InlineData("%MW30:WORD", 0x04, 0, Flags, 30, 0, 2, 0x04)]
        [InlineData("%QD4:DWORD", 0x06, 0, Outputs, 4, 0, 4, 0x04)]
        [InlineData("%IB2:BYTE", 0x02, 0, Inputs, 2, 0, 1, 0x04)]
        [InlineData("%DW10:WORD", 0x04, 0, DirectPeripheralAccess, 10, 0, 2, 0x04)]
        public async Task A_read_asks_for_the_address_with_the_transport_size_of_the_type(
            string address, byte transportSize, ushort block, byte area, int byteOffset, int bitOffset,
            int dataBytes, byte answerSize)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, answerSize, new byte[dataBytes])));

            var response = await ReadAsync(connection, address);

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            Assert.Equal(
                S7Frames.ReadRequest(2, S7Frames.AddressItem(transportSize, block, area, byteOffset, bitOffset)),
                Written(transport));
        }

        [Theory]
        [InlineData("%DB1.DBX0.0:BOOL", 0x03, "01", "PlcBOOL", "True")]
        [InlineData("%DB1.DBX0.1:BOOL", 0x03, "00", "PlcBOOL", "False")]
        [InlineData("%DB1.DBB1:BYTE", 0x04, "A5", "PlcBYTE", "165")]
        [InlineData("%DB1.DBB1:SINT", 0x04, "FE", "PlcSINT", "-2")]
        [InlineData("%DB1.DBB1:USINT", 0x04, "FE", "PlcUSINT", "254")]
        [InlineData("%DB1.DBW2:WORD", 0x04, "BEEF", "PlcWORD", "48879")]
        [InlineData("%DB1.DBW2:INT", 0x05, "FFFE", "PlcINT", "-2")]
        [InlineData("%DB1.DBW2:INT", 0x04, "FFFE", "PlcINT", "-2")] // the CPU may answer an INT as a word
        [InlineData("%DB1.DBW2:UINT", 0x05, "FFFE", "PlcUINT", "65534")]
        [InlineData("%DB1.DBD4:DWORD", 0x04, "DEADBEEF", "PlcDWORD", "3735928559")]
        [InlineData("%DB1.DBD4:DINT", 0x04, "FFFFFF38", "PlcDINT", "-200")]
        [InlineData("%DB1.DBD4:UDINT", 0x04, "FFFFFF38", "PlcUDINT", "4294967096")]
        public async Task A_value_is_decoded_as_the_type_of_the_tag(
            string address, byte answerSize, string answerHex, string valueType, string expected)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, answerSize, Hex(answerHex))));

            var value = ValueOf(await ReadAsync(connection, address));

            Assert.Equal(valueType, value.GetType().Name);
            Assert.Equal(expected, value is org.apache.plc4net.spi.model.values.PlcBOOL
                ? value.GetBool().ToString()
                : value.GetLong().ToString(CultureInfo.InvariantCulture));
        }

        [Fact]
        public async Task A_REAL_is_decoded_as_a_single_precision_float()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x07, Hex("40490FD0"))));

            var value = ValueOf(await ReadAsync(connection, "%DB5.DBD8:REAL"));

            Assert.Equal("PlcREAL", value.GetType().Name);
            Assert.Equal(3.14159, value.GetFloat(), 5);
        }

        [Fact]
        public async Task A_fixed_string_read_requests_its_header_and_full_capacity()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x09, Hex("040248690000"))));
            var address = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            address[5] = 6;

            Assert.Equal("Hi", ValueOf(await ReadAsync(connection, "%DB1:10:STRING(4)")).GetString());
            Assert.Equal(S7Frames.ReadRequest(2, address), Written(transport));
        }

        [Fact]
        public async Task A_fixed_wstring_read_requests_its_full_utf16_capacity()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x09, Hex("000400034E2DD83DDE420000"))));
            var address = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            address[5] = 12;

            var value = ValueOf(await ReadAsync(connection, "%DB1:10:WSTRING(4)"));

            Assert.IsType<PlcWSTRING>(value);
            Assert.Equal("中🙂", value.GetString());
            Assert.Equal(S7Frames.ReadRequest(2, address), Written(transport));
        }

        [Fact]
        public async Task A_multi_item_read_is_decoded_item_by_item_in_the_order_of_the_request()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(
                2,
                (0xFF, 0x03, Hex("01")), // an odd item that is not the last: the CPU pads it
                (0xFF, 0x05, Hex("002A")),
                (0xFF, 0x07, Hex("40490FD0"))));

            var response = await ReadAsync(
                connection, ("flag", "%M0.0:BOOL"), ("count", "%DB1.DBW10:INT"), ("setpoint", "%DB1.DBD12:REAL"));

            Assert.True(ValueOf(response, "flag").GetBool());
            Assert.Equal((short)42, ValueOf(response, "count").GetShort());
            Assert.Equal(3.14159, ValueOf(response, "setpoint").GetFloat(), 5);
            Assert.Equal(
                S7Frames.ReadRequest(
                    2,
                    S7Frames.AddressItem(0x01, 0, Flags, 0, 0),
                    S7Frames.AddressItem(0x05, 1, DataBlocks, 10, 0),
                    S7Frames.AddressItem(0x08, 1, DataBlocks, 12, 0)),
                Written(transport));
        }

        [Theory]
        [InlineData(0x0A, PlcResponseCode.NotFound)]
        [InlineData(0x05, PlcResponseCode.InvalidAddress)]
        [InlineData(0x03, PlcResponseCode.AccessDenied)]
        [InlineData(0x06, PlcResponseCode.InvalidDatatype)]
        [InlineData(0x01, PlcResponseCode.InternalError)]
        [InlineData(0x07, PlcResponseCode.InternalError)]
        public async Task An_item_error_of_the_CPU_becomes_a_response_code_for_that_tag_only(
            byte returnCode, PlcResponseCode expected)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (returnCode, 0x00, Array.Empty<byte>()), (0xFF, 0x05, Hex("0007"))));

            var response = await ReadAsync(connection, ("bad", "%DB99.DBW0:INT"), ("good", "%DB1.DBW0:INT"));

            Assert.Equal(expected, response.GetResponseCode("bad"));
            Assert.Equal((short)7, ValueOf(response, "good").GetShort());
        }

        [Fact]
        public async Task A_refusal_of_the_whole_job_is_access_denied_for_every_tag()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.Dt(S7Frames.Refusal(2, 0x81, 0x04)));

            var response = await ReadAsync(connection, ("a", "%DB1.DBW0:INT"), ("b", "%DB1.DBW2:INT"));

            Assert.Equal(PlcResponseCode.AccessDenied, response.GetResponseCode("a"));
            Assert.Equal(PlcResponseCode.AccessDenied, response.GetResponseCode("b"));
        }

        [Fact]
        public async Task A_bare_acknowledgement_does_not_shift_the_answer_to_the_next_request()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.Dt(S7Frames.Refusal(2, 0x85, 0x00)));

            var refused = await ReadAsync(connection, "%DB1.DBW0:INT");
            transport.InjectTestData(S7Frames.ReadAck(3, (0xFF, 0x05, Hex("BEEF"))));
            var read = await ReadAsync(connection, "%DB1.DBW0:INT");

            Assert.Equal(PlcResponseCode.AccessDenied, refused.GetResponseCode("v"));
            Assert.Equal(unchecked((short)0xBEEF), ValueOf(read).GetShort());
        }

        [Fact]
        public async Task An_answer_with_another_TPDU_reference_is_not_the_answer()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            // What a request that timed out earlier got as an answer is there first; the answer to
            // this one comes later still, so the stale one is seen on its own and must not be taken.
            transport.InjectTestData(S7Frames.ReadAck(99, (0xFF, 0x05, Hex("1111"))));
            var cpu = new FakeCpu(transport, 100, S7Frames.ReadAck(2, (0xFF, 0x05, Hex("2222"))));

            var value = ValueOf(await ReadAsync(connection, "%DB1.DBW0:INT"));
            await cpu.Running;

            Assert.Equal((short)0x2222, value.GetShort());
        }

        [Fact]
        public async Task No_answer_within_the_timeout_is_a_request_timeout_and_the_late_answer_is_not_taken_for_the_next()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport, S7Uri + "&read-timeout-ms=300");

            var first = await ReadAsync(connection, "%DB1.DBW0:INT"); // reference 2, never answered
            Assert.Equal(PlcResponseCode.RequestTimeout, first.GetResponseCode("v"));
            transport.GetAllWrittenData();

            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x05, Hex("1111")))); // the late answer
            var cpu = new FakeCpu(transport, 100, S7Frames.ReadAck(3, (0xFF, 0x05, Hex("2222"))));
            var second = await ReadAsync(connection, "%DB1.DBW0:INT");
            await cpu.Running;

            Assert.Equal((short)0x2222, ValueOf(second).GetShort());
        }

        [Fact]
        public async Task An_answer_that_arrives_in_pieces_is_assembled()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var answer = S7Frames.ReadAck(2, (0xFF, 0x05, Hex("0042")));

            var read = ReadAsync(connection, "%DB1.DBW0:INT");
            transport.InjectTestData(answer[..9]);
            await Task.Delay(30);
            transport.InjectTestData(answer[9..20]);
            await Task.Delay(30);
            transport.InjectTestData(answer[20..]);

            Assert.Equal((short)0x42, ValueOf(await read).GetShort());
        }

        [Fact]
        public async Task An_answer_with_fewer_items_than_asked_for_leaves_the_missing_ones_as_an_internal_error()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x05, Hex("0001"))));

            var response = await ReadAsync(connection, ("a", "%DB1.DBW0:INT"), ("b", "%DB1.DBW2:INT"));

            Assert.Equal((short)1, ValueOf(response, "a").GetShort());
            Assert.Equal(PlcResponseCode.InternalError, response.GetResponseCode("b"));
        }

        [Fact]
        public async Task Data_that_is_shorter_than_the_type_is_an_internal_error_not_a_guess()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x04, Hex("01"))));

            var response = await ReadAsync(connection, "%DB1.DBW0:INT");

            Assert.Equal(PlcResponseCode.InternalError, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_CPU_that_answers_with_more_data_than_asked_for_still_yields_the_first_element()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x04, Hex("0007FFFF"))));

            var value = ValueOf(await ReadAsync(connection, "%DB1.DBW0:INT"));

            Assert.Equal((short)7, value.GetShort());
        }

        [Fact]
        public async Task An_answer_to_a_write_is_not_the_answer_to_a_read()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));

            var response = await ReadAsync(connection, "%DB1.DBW0:INT");

            Assert.Equal(PlcResponseCode.InternalError, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_closed_transport_fails_the_read_instead_of_hanging()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.Close();

            var response = await ReadAsync(connection, "%DB1.DBW0:INT");

            Assert.Equal(PlcResponseCode.InternalError, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_cancelled_read_throws_and_sends_nothing()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var builder = connection.ReadRequestBuilder!;
            builder.AddTagAddress("v", "%DB1.DBW0:INT");
            var request = (org.apache.plc4net.spi.drivers.messages.DefaultPlcReadRequest)builder.Build();
            using var cancelled = new CancellationTokenSource();
            cancelled.Cancel();

            await Assert.ThrowsAnyAsync<OperationCanceledException>(
                () => connection.Read(request, cancelled.Token));

            Assert.Equal(0, transport.GetNumBytesWritten());
        }

        [Fact]
        public async Task A_read_of_many_tags_is_cut_into_jobs_that_fit_the_PDU()
        {
            var transport = Ready(240);
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(
                transport,
                S7Frames.ReadAck(
                    2, Enumerable.Range(0, 19).Select(i => ((byte)0xFF, (byte)0x04, new[] { (byte)i })).ToArray()),
                S7Frames.ReadAck(
                    3, Enumerable.Range(19, 6).Select(i => ((byte)0xFF, (byte)0x04, new[] { (byte)i })).ToArray()));

            var response = await ReadAsync(
                connection, Enumerable.Range(0, 25).Select(i => ($"t{i}", $"%MB{i}:BYTE")).ToArray());
            await cpu.Running;

            for (var i = 0; i < 25; i++)
            {
                Assert.Equal((byte)i, ValueOf(response, $"t{i}").GetByte());
            }
            Assert.Equal(2, cpu.Requests.Count);
            Assert.Equal((byte)(2 + 12 * 19), cpu.Requests[0][7 + 7]); // the parameter length of the first job
            Assert.Equal((byte)(2 + 12 * 6), cpu.Requests[1][7 + 7]);
        }

        [Fact]
        public async Task A_job_that_fails_fails_its_own_tags_and_the_rest_go_on()
        {
            var transport = Ready(240);
            var connection = ConnectQuietly(transport, S7Uri + "&read-timeout-ms=100");
            // The first job (19 tags) gets no answer; the second (2 tags) does. A timeout throws away what
            // is buffered, so that answer must not be there before the second job has been sent.
            var cpu = new FakeCpu(
                transport, null, S7Frames.ReadAck(3, (0xFF, 0x04, Hex("07")), (0xFF, 0x04, Hex("08"))));

            var response = await ReadAsync(
                connection, Enumerable.Range(0, 21).Select(i => ($"t{i}", $"%MB{i}:BYTE")).ToArray());
            await cpu.Running;

            Assert.Equal(PlcResponseCode.RequestTimeout, response.GetResponseCode("t0"));
            Assert.Equal(PlcResponseCode.RequestTimeout, response.GetResponseCode("t18"));
            Assert.Equal((byte)7, ValueOf(response, "t19").GetByte());
            Assert.Equal((byte)8, ValueOf(response, "t20").GetByte());
        }

        // ── Planning the jobs ──────────────────────────────────

        private static List<S7Tag> Tags(int count, string type = "BYTE", string area = "M")
            => Enumerable.Range(0, count)
                .Select(i => S7Tag.Parse($"%{area}{(type == "REAL" ? "D" : type == "BYTE" ? "B" : "W")}{i * 4}:{type}"))
                .ToList();

        [Fact]
        public void A_fixed_string_uses_char_transport_and_checks_the_negotiated_pdu()
        {
            var tag = S7Tag.Parse("%DB1:10:STRING(4)");
            var address = S7Connection.ToAddress(tag);

            Assert.Equal(TransportSize.CHAR, address.TransportSize);
            Assert.Equal((ushort)6, address.NumberOfElements);
            Assert.Equal("040248690000", BitConverter.ToString(S7Connection.EncodeValue(tag, "Hi")).Replace("-", ""));
            Assert.Throws<S7DriverException>(() => S7Connection.PlanJobs(
                new[] { S7Tag.Parse("%DB1:0:STRING(254)") }, false, 240));
            Assert.Throws<S7DriverException>(() => S7Connection.PlanJobs(
                new[] { S7Tag.Parse("%DB1:0:STRING(254)") }, true, 240));
        }

        [Fact]
        public void A_fixed_wstring_uses_its_doubled_byte_length_for_pdu_planning()
        {
            var tag = S7Tag.Parse("%DB1:0:WSTRING(110)");
            var address = S7Connection.ToAddress(tag);

            Assert.Equal(TransportSize.CHAR, address.TransportSize);
            Assert.Equal((ushort)224, address.NumberOfElements);
            Assert.Throws<S7DriverException>(() => S7Connection.PlanJobs(new[] { tag }, false, 240));
            Assert.Throws<S7DriverException>(() => S7Connection.PlanJobs(new[] { tag }, true, 240));
        }

        [Theory]
        [InlineData(25, 240, "19,6")] // 12 + 12 * 19 = 240
        [InlineData(19, 240, "19")]
        [InlineData(20, 240, "19,1")]
        [InlineData(100, 1024, "84,16")] // 12 + 12 * 84 = 1020
        [InlineData(25, 1024, "25")]
        [InlineData(1, 240, "1")]
        public void Reads_are_planned_by_the_size_of_the_request(int tags, int pdu, string expected)
        {
            var jobs = S7Connection.PlanJobs(Tags(tags), false, pdu);

            Assert.Equal(expected, string.Join(",", jobs.Select(j => j.Count)));
            Assert.Equal(Enumerable.Range(0, tags), jobs.SelectMany(j => j));
        }

        [Fact]
        public void A_read_of_wider_tags_is_planned_by_the_size_of_the_request()
        {
            // 12 + 12 per tag: four of them fill 60 bytes. The answer needs less, 14 + 8 per REAL.
            var jobs = S7Connection.PlanJobs(Tags(12, "REAL"), false, 60);

            Assert.Equal("4,4,4", string.Join(",", jobs.Select(j => j.Count)));
        }

        [Fact]
        public void A_write_is_planned_by_the_size_of_the_request_with_its_data()
        {
            // 12 + 20 per REAL (twelve address bytes, four header bytes, four data bytes).
            var jobs = S7Connection.PlanJobs(Tags(5, "REAL"), true, 60);

            Assert.Equal("2,2,1", string.Join(",", jobs.Select(j => j.Count)));
        }

        [Fact]
        public void A_final_odd_sized_write_item_is_not_padded_when_planning_a_job()
        {
            // Twelve BYTE writes need 12 + 12 * (12 + 4 + 1) + 11 padding bytes = 227 bytes.
            // The thirteenth adds its address and data but leaves itself unpadded, exactly filling
            // 245 bytes. Treating it as padded would split the job at 246 bytes.
            var jobs = S7Connection.PlanJobs(Tags(13), true, 245);

            Assert.Equal("13", string.Join(",", jobs.Select(j => j.Count)));
        }

        [Fact]
        public void A_new_write_job_does_not_inherit_padding_from_the_previous_job()
        {
            // Two BYTE writes exactly fill 47 bytes. When starting the second job, its first
            // item must not inherit padding from the final item of the first job.
            var jobs = S7Connection.PlanJobs(Tags(4), true, 47);

            Assert.Equal("2,2", string.Join(",", jobs.Select(j => j.Count)));
        }

        [Fact]
        public void Nothing_to_do_is_no_job()
        {
            Assert.Empty(S7Connection.PlanJobs(new List<S7Tag>(), false, 240));
        }

        [Fact]
        public void A_tag_that_cannot_fit_a_job_is_rejected_before_sending()
        {
            Assert.Throws<S7DriverException>(() => S7Connection.PlanJobs(Tags(3, "REAL"), true, 10));
        }

        // ── Writing ────────────────────────────────────────────

        [Theory]
        // address, value, the transport size of the address item, the one of the data item, the data
        [InlineData("%DB1.DBW10:INT", 258, 0x05, 0x05, "0102")]
        [InlineData("%DB1.DBW10:INT", -2, 0x05, 0x05, "FFFE")]
        [InlineData("%DB1.DBW10:UINT", 65534, 0x05, 0x05, "FFFE")]
        [InlineData("%M0.0:BOOL", true, 0x01, 0x03, "01")]
        [InlineData("%M0.0:BOOL", false, 0x01, 0x03, "00")]
        [InlineData("%DB1.DBB1:BYTE", 165, 0x02, 0x04, "A5")]
        [InlineData("%DB1.DBB1:SINT", -2, 0x02, 0x04, "FE")]
        [InlineData("%DB1.DBB1:USINT", 254, 0x02, 0x04, "FE")]
        [InlineData("%QW4:WORD", 48879, 0x04, 0x04, "BEEF")]
        [InlineData("%DW10:WORD", 48879, 0x04, 0x04, "BEEF")]
        [InlineData("%DB1.DBD4:DWORD", 3735928559L, 0x06, 0x04, "DEADBEEF")]
        [InlineData("%DB1.DBD4:DINT", -200, 0x07, 0x05, "FFFFFF38")]
        [InlineData("%DB1.DBD4:UDINT", 4294967096L, 0x07, 0x05, "FFFFFF38")]
        [InlineData("%DB1.DBD8:REAL", 3.14159f, 0x08, 0x07, "40490FD0")]
        public async Task A_value_is_written_as_the_type_of_the_tag(
            string address, object value, byte addressSize, byte dataSize, string dataHex)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));
            var tag = S7Tag.Parse(address);
            var area = tag.Area == MemoryArea.DIRECT_PERIPHERAL_ACCESS ? DirectPeripheralAccess
                : tag.Area == MemoryArea.DATA_BLOCKS ? DataBlocks
                : tag.Area == MemoryArea.OUTPUTS ? Outputs
                : tag.Area == MemoryArea.INPUTS ? Inputs : Flags;

            var response = await WriteAsync(connection, address, value);

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            Assert.Equal(
                S7Frames.WriteRequest(
                    2,
                    new[] { S7Frames.AddressItem(addressSize, (ushort)tag.DbNumber, area, tag.ByteOffset, tag.BitOffset) },
                    (dataSize, Hex(dataHex))),
                Written(transport));
        }

        [Fact]
        public async Task A_fixed_string_write_sends_the_header_and_full_capacity()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));
            var address = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            address[5] = 6;

            var response = await WriteAsync(connection, "%DB1:10:STRING(4)", "Hi");

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            Assert.Equal(S7Frames.WriteRequest(2, new[] { address }, (0x09, Hex("040248690000"))),
                Written(transport));
        }

        [Fact]
        public async Task A_fixed_wstring_write_sends_the_header_and_full_utf16_capacity()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));
            var address = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            address[5] = 12;

            var response = await WriteAsync(connection, "%DB1:10:WSTRING(4)", "中🙂");

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            Assert.Equal(S7Frames.WriteRequest(2, new[] { address }, (0x09, Hex("000400034E2DD83DDE420000"))),
                Written(transport));
        }

        [Theory]
        [InlineData("%DB1:10:STRING", "0402", "040248690000", "Hi")]
        [InlineData("%DB1:10:WSTRING", "00040002", "000400020048006900000000", "Hi")]
        public async Task A_variable_string_reads_its_header_before_its_value(
            string address, string headerHex, string valueHex, string expected)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex(headerHex))),
                S7Frames.ReadAck(3, (0xFF, 0x09, Hex(valueHex))));

            var response = await ReadAsync(connection, address);
            await cpu.Running;

            Assert.Equal(expected, ValueOf(response).GetString());
            var header = S7Frames.AddressItem(0x02, 1, DataBlocks, 10, 0);
            header[5] = (byte)(headerHex.Length / 2);
            Assert.Equal(S7Frames.ReadRequest(2, header), cpu.Requests[0]);
            var value = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            value[5] = (byte)(valueHex.Length / 2);
            Assert.Equal(S7Frames.ReadRequest(3, value), cpu.Requests[1]);
        }

        [Fact]
        public async Task A_variable_string_write_uses_the_declared_capacity()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex("0402"))),
                S7Frames.WriteAck(3, 0xFF));

            var response = await WriteAsync(connection, "%DB1:10:STRING", "Hi");
            await cpu.Running;

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            var item = S7Frames.AddressItem(0x03, 1, DataBlocks, 10, 0);
            item[5] = 6;
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item }, (0x09, Hex("040248690000"))),
                cpu.Requests[1]);
        }

        [Fact]
        public async Task A_variable_string_rejects_an_invalid_length_header()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.ReadAck(2, (0xFF, 0x04, Hex("0405"))));

            var response = await ReadAsync(connection, "%DB1:10:STRING");

            Assert.Equal(PlcResponseCode.InternalError, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_large_string_is_read_and_written_across_pdus()
        {
            var transport = Ready(240);
            var connection = ConnectQuietly(transport);
            var bytes = new byte[232];
            bytes[0] = 230;
            bytes[1] = 2;
            bytes[2] = (byte)'H';
            bytes[3] = (byte)'i';
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, bytes[..222])),
                S7Frames.ReadAck(3, (0xFF, 0x04, bytes[222..])),
                S7Frames.WriteAck(4, 0xFF),
                S7Frames.WriteAck(5, 0xFF));

            var read = await ReadAsync(connection, "%DB1:10:STRING(230)");
            var write = await WriteAsync(connection, "%DB1:10:STRING(230)", "Hi");
            await cpu.Running;

            Assert.Equal("Hi", ValueOf(read).GetString());
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            var firstRead = S7Frames.AddressItem(0x02, 1, DataBlocks, 10, 0);
            firstRead[5] = 222;
            var secondRead = S7Frames.AddressItem(0x02, 1, DataBlocks, 232, 0);
            secondRead[5] = 10;
            Assert.Equal(S7Frames.ReadRequest(2, firstRead), cpu.Requests[0]);
            Assert.Equal(S7Frames.ReadRequest(3, secondRead), cpu.Requests[1]);
            var firstWrite = S7Frames.AddressItem(0x02, 1, DataBlocks, 10, 0);
            firstWrite[5] = 212;
            var secondWrite = S7Frames.AddressItem(0x02, 1, DataBlocks, 222, 0);
            secondWrite[5] = 20;
            Assert.Equal(S7Frames.WriteRequest(4, new[] { firstWrite }, (0x04, bytes[..212])), cpu.Requests[2]);
            Assert.Equal(S7Frames.WriteRequest(5, new[] { secondWrite }, (0x04, bytes[212..])), cpu.Requests[3]);
        }

        [Fact]
        public async Task A_counter_uses_its_numbered_address_and_octet_value()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x09, Hex("1234"))),
                S7Frames.WriteAck(3, 0xFF));

            var read = await ReadAsync(connection, "%C9:COUNTER");
            var write = await WriteAsync(connection, "%C9:COUNTER", 0x5678);
            await cpu.Running;

            Assert.Equal((ushort)0x1234, ValueOf(read).GetUshort());
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            var address = S7Frames.AddressItem(0x1C, 0, 0x1C, 1, 1);
            Assert.Equal(S7Frames.ReadRequest(2, address), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { address }, (0x09, Hex("5678"))), cpu.Requests[1]);
        }

        [Fact]
        public async Task Block_browse_uses_the_userdata_service_and_parses_block_numbers()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var parameter = Hex("000112081283020000000000");
            var payload = Hex("FF0900080001000000070000");
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2, parameter, payload)));

            var numbers = await connection.ListDataBlocksAsync();
            await cpu.Running;

            Assert.Equal(new[] { 1, 7 }, numbers);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(2,
                Hex("0001120411430200"), Hex("FF0900023041"))), cpu.Requests[0]);
        }

        [Theory]
        [InlineData("S7_200")]
        [InlineData("LOGO")]
        public async Task A_controller_without_UserData_services_is_not_asked_for_them(string controllerType)
        {
            // As plc4go and plc4j: a controller type set to S7_200 or LOGO has no block list, alarms or cyclic
            // subscriptions, so nothing is sent.
            var transport = Ready();
            var connection = ConnectQuietly(transport, S7Uri + "&controller-type=" + controllerType);

            await Assert.ThrowsAsync<S7DriverException>(() => connection.ListDataBlocksAsync());
            await Assert.ThrowsAsync<S7DriverException>(() => connection.QueryBufferedAlarmsAsync(QueryType.ALARM_S));
            await Assert.ThrowsAsync<S7DriverException>(() => connection.SubscribeAlarmsAsync());
            await Assert.ThrowsAsync<S7DriverException>(
                () => connection.SubscribeCyclicAsync("%DB1.DBW0:INT", TimeSpan.FromSeconds(1)));

            Assert.Empty(transport.GetAllWrittenData());
        }

        [Theory]
        [InlineData(ControllerType.Any, true)]
        [InlineData(ControllerType.S7200, false)]
        [InlineData(ControllerType.S7300, true)]
        [InlineData(ControllerType.S7400, true)]
        [InlineData(ControllerType.S71200, true)]
        [InlineData(ControllerType.S71500, true)]
        [InlineData(ControllerType.Logo, false)]
        public void Which_controller_types_have_the_UserData_services(ControllerType controllerType, bool expected)
        {
            Assert.Equal(expected, S7Connection.HasUserDataServices(controllerType));
        }

        [Theory]
        [InlineData("000112081283020000000000", "FF0900050001000000")]
        [InlineData("000112081283020000000001", "FF09000400010000")]
        public async Task Block_browse_rejects_a_malformed_response(string parameterHex, string payloadHex)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2, Hex(parameterHex), Hex(payloadHex))));

            await Assert.ThrowsAsync<S7DriverException>(() => connection.ListDataBlocksAsync());
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_query_returns_the_buffered_wire_data()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284130000000000"), Hex("FF09000412345678"))));

            var alarms = await connection.QueryBufferedAlarmsAsync(QueryType.ALARM_S);
            await cpu.Running;

            Assert.Equal(Hex("12345678"), alarms);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(2,
                Hex("0001120411441300"), Hex("FF09000C000112081A00043404"))), cpu.Requests[0]);
        }

        [Fact]
        public async Task Alarm_query_rejects_a_refused_item()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284130000000000"), Hex("05090000"))));

            await Assert.ThrowsAsync<S7DriverException>(() =>
                connection.QueryBufferedAlarmsAsync(QueryType.ALARM_8));
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_subscription_receives_an_indication_and_aborts()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081284020000000000"), Hex("FF0900050000080000"))));
            var subscription = await connection.SubscribeAlarmsAsync();
            var push = S7Frames.UserData(0,
                Hex("0001120412041207"), Hex("FF09000A24120210203000010100"));
            Assert.IsType<S7MessageUserData>(S7Message.StaticParse(
                new org.apache.plc4net.spi.generation.ReadBuffer(push)));
            transport.InjectTestData(S7Frames.Dt(push));
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            S7PayloadUserDataItem? received = null;
            await foreach (var item in subscription.ReadAllAsync(timeout.Token))
            {
                received = item;
                break;
            }
            await subscription.DisposeAsync();
            await cpu.Running;

            Assert.Equal((byte)1, Assert.IsType<S7PayloadAlarmS>(received).AlarmMessage.FunctionId);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(2,
                Hex("0001120411440200"), Hex("FF09000C8000486D6952746D20200900"))), cpu.Requests[0]);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(3,
                Hex("0001120411440200"), Hex("FF09000C8000486D6952746D20200800"))), cpu.Requests[1]);
        }

        [Fact]
        public async Task Alarm_subscription_rejects_a_PLC_refusal()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050300090000"))));

            await Assert.ThrowsAsync<S7DriverException>(() => connection.SubscribeAlarmsAsync());
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_subscription_can_be_retried_after_a_PLC_refusal()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var refusingCpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050300090000"))));

            await Assert.ThrowsAsync<S7DriverException>(() => connection.SubscribeAlarmsAsync());
            await refusingCpu.Running;

            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))),
                S7Frames.Dt(S7Frames.UserData(4,
                    Hex("000112081284020000000000"), Hex("FF0900050000080000"))));
            var subscription = await connection.SubscribeAlarmsAsync();
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_subscription_cancellation_after_send_returns_a_disposable_subscription()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            using var cancellation = new CancellationTokenSource();
            var cpu = new FakeCpu(transport, 50,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081284020000000000"), Hex("FF0900050000080000"))));

            var subscribing = connection.SubscribeAlarmsAsync(cancellationToken: cancellation.Token);
            cancellation.Cancel();
            var subscription = await subscribing;
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_indication_in_the_same_batch_as_subscribe_ack_is_delivered()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var acknowledgement = S7Frames.Dt(S7Frames.UserData(2,
                Hex("000112081284020000000000"), Hex("FF0900050000090000")));
            var indication = S7Frames.Dt(S7Frames.UserData(0,
                Hex("0001120412041207"), Hex("FF09000A24120210203000010100")));
            var cpu = new FakeCpu(transport, acknowledgement.Concat(indication).ToArray());

            var subscription = await connection.SubscribeAlarmsAsync();
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            await using var reader = subscription.ReadAllAsync(timeout.Token).GetAsyncEnumerator();
            Assert.True(await reader.MoveNextAsync());
            Assert.IsType<S7PayloadAlarmS>(reader.Current);
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_resubscribe_waits_for_the_previous_abort_ack()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var firstCpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))),
                null);
            var first = await connection.SubscribeAlarmsAsync();
            var abort = first.DisposeAsync().AsTask();
            await firstCpu.Running;

            var next = connection.SubscribeAlarmsAsync();
            var secondCpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(4,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))));
            transport.InjectTestData(S7Frames.Dt(S7Frames.UserData(3,
                Hex("000112081284020000000000"), Hex("FF0900050000080000"))));

            await abort;
            var second = await next;
            await secondCpu.Running;
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(3,
                Hex("0001120411440200"), Hex("FF09000C8000486D6952746D20200800"))), firstCpu.Requests[1]);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(4,
                Hex("0001120411440200"), Hex("FF09000C8000486D6952746D20200900"))), secondCpu.Requests[0]);
            Assert.NotSame(first, second);
        }

        [Fact]
        public async Task Native_cyclic_subscription_receives_a_push_and_unsubscribes()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081282010700000000"), Hex("FF090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081282040000000000"), Hex("FF090000"))));
            var subscription = await connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1));
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            var push = S7Frames.UserData(0,
                Hex("000112081202010700000000"), Hex("FF0900080001FF0500101234"));
            var parsedPush = S7Message.StaticParse(new org.apache.plc4net.spi.generation.ReadBuffer(push));
            Assert.IsType<S7MessageUserData>(parsedPush);
            transport.InjectTestData(S7Frames.Dt(push));

            IPlcValue? received = null;
            await foreach (var value in subscription.ReadAllAsync(timeout.Token))
            {
                received = value;
                break;
            }
            await subscription.DisposeAsync();
            await cpu.Running;

            Assert.Equal(0x1234, received!.GetInt());
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(2,
                Hex("0001120411420100"),
                Hex("FF09001000010101120A10050001000184000050"))), cpu.Requests[0]);
            Assert.Equal(S7Frames.Dt(S7Frames.UserData(3,
                Hex("0001120411420400"), Hex("FF0900020507"))), cpu.Requests[1]);
        }

        [Fact]
        public async Task Native_cyclic_subscription_exposes_the_initial_value()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081282010700000000"), Hex("FF0900080001FF0500101234"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081282040000000000"), Hex("FF090000"))));
            var subscription = await connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1));
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            await foreach (var value in subscription.ReadAllAsync(timeout.Token))
            {
                Assert.Equal(0x1234, value.GetInt());
                break;
            }
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Native_cyclic_subscription_cancellation_after_send_returns_a_disposable_subscription()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            using var cancellation = new CancellationTokenSource();
            var cpu = new FakeCpu(transport, 50,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081282010700000000"), Hex("FF090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081282040000000000"), Hex("FF090000"))));

            var subscribing = connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1), cancellation.Token);
            cancellation.Cancel();
            var subscription = await subscribing;
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Native_cyclic_unsubscribe_can_be_retried_after_a_PLC_refusal()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081282010700000000"), Hex("FF090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081282040000000000"), Hex("05090000"))),
                S7Frames.Dt(S7Frames.UserData(4,
                    Hex("000112081282040000000000"), Hex("FF090000"))));
            var subscription = await connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1));

            await Assert.ThrowsAsync<S7DriverException>(() => subscription.DisposeAsync().AsTask());
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Alarm_unsubscribe_can_be_retried_after_a_PLC_refusal()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.Dt(S7Frames.UserData(2,
                    Hex("000112081284020000000000"), Hex("FF0900050000090000"))),
                S7Frames.Dt(S7Frames.UserData(3,
                    Hex("000112081284020000000000"), Hex("FF0900050300080000"))),
                S7Frames.Dt(S7Frames.UserData(4,
                    Hex("000112081284020000000000"), Hex("FF0900050000080000"))));
            var subscription = await connection.SubscribeAlarmsAsync();

            await Assert.ThrowsAsync<S7DriverException>(() => subscription.DisposeAsync().AsTask());
            await subscription.DisposeAsync();
            await cpu.Running;
        }

        [Fact]
        public async Task Cyclic_push_in_the_same_batch_as_subscribe_ack_is_delivered()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var acknowledgement = S7Frames.Dt(S7Frames.UserData(2,
                Hex("000112081282010700000000"), Hex("FF090000")));
            var push = S7Frames.Dt(S7Frames.UserData(0,
                Hex("000112081202010700000000"), Hex("FF0900080001FF0500101234")));
            var cpu = new FakeCpu(transport, acknowledgement.Concat(push).ToArray());

            var subscription = await connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1));
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            await using var reader = subscription.ReadAllAsync(timeout.Token).GetAsyncEnumerator();
            Assert.True(await reader.MoveNextAsync());
            Assert.Equal(0x1234, reader.Current.GetInt());
            await cpu.Running;
        }

        [Fact]
        public async Task A_write_to_a_flag_word_puts_the_value_big_endian_on_the_wire()
        {
            // Spelled out in bytes, not rebuilt from the tag: job header, parameter, one data item.
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));

            await WriteAsync(connection, "%MW6:WORD", 0x1234);

            Assert.Equal(
                S7Frames.Dt(Hex("32010000000200 0E 0006 0501 120A10040001000083000030 FF040010 1234".Replace(" ", ""))),
                Written(transport));
        }

        [Theory]
        [InlineData(0xFF, PlcResponseCode.Ok)]
        [InlineData(0x03, PlcResponseCode.AccessDenied)]
        [InlineData(0x05, PlcResponseCode.InvalidAddress)]
        [InlineData(0x0A, PlcResponseCode.NotFound)]
        [InlineData(0x06, PlcResponseCode.InvalidDatatype)]
        [InlineData(0x01, PlcResponseCode.InternalError)]
        public async Task The_status_of_each_item_becomes_the_response_code_of_its_tag(
            byte status, PlcResponseCode expected)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, status, 0xFF));

            var response = await WriteAsync(connection, ("a", "%DB1.DBW0:INT", 1), ("b", "%DB1.DBW2:INT", 2));

            Assert.Equal(expected, response.GetResponseCode("a"));
            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("b"));
        }

        [Fact]
        public async Task A_refusal_of_the_whole_write_is_access_denied_for_every_tag()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.Dt(S7Frames.Refusal(2, 0x81, 0x04)));

            var response = await WriteAsync(connection, ("a", "%DB1.DBW0:INT", 1), ("b", "%DB1.DBW2:INT", 2));

            Assert.Equal(PlcResponseCode.AccessDenied, response.GetResponseCode("a"));
            Assert.Equal(PlcResponseCode.AccessDenied, response.GetResponseCode("b"));
        }

        [Theory]
        [InlineData("%DB1.DBW0:INT", 40000)]
        [InlineData("%DB1.DBW0:INT", -32769)]
        [InlineData("%DB1.DBW0:INT", 1.5)]
        [InlineData("%DB1.DBW0:INT", "many")]
        [InlineData("%DB1.DBW0:INT", true)]
        [InlineData("%DB1.DBW0:UINT", -1)]
        [InlineData("%DB1.DBB0:BYTE", 256)]
        [InlineData("%DB1.DBB0:BYTE", -1)]
        [InlineData("%DB1.DBB0:SINT", 128)]
        [InlineData("%DB1.DBB0:USINT", 256)]
        [InlineData("%DB1.DBD0:DINT", 2147483648L)]
        [InlineData("%DB1.DBD0:UDINT", -1L)]
        [InlineData("%DB1.DBD0:DWORD", 4294967296L)]
        [InlineData("%DB1.DBD0:REAL", "not a number")]
        [InlineData("%DB1.DBD0:REAL", 1e300)]
        [InlineData("%DB1.DBD0:REAL", true)]
        [InlineData("%M0.0:BOOL", "maybe")]
        public async Task A_value_that_does_not_fit_the_type_is_an_invalid_datatype_and_nothing_goes_on_the_wire(
            string address, object value)
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);

            var response = await WriteAsync(connection, address, value);

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("v"));
            Assert.Equal(0, transport.GetNumBytesWritten());
        }

        [Fact]
        public async Task A_value_that_does_not_fit_fails_its_own_tag_and_the_others_are_written()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0xFF));

            var response = await WriteAsync(connection, ("bad", "%DB1.DBW0:INT", 70000), ("good", "%DB1.DBW2:INT", 5));

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("bad"));
            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("good"));
        }

        [Fact]
        public async Task A_write_without_an_answer_is_a_request_timeout()
        {
            var transport = Ready();
            var connection = ConnectQuietly(transport, S7Uri + "&read-timeout-ms=100");

            var response = await WriteAsync(connection, "%DB1.DBW0:INT", 1);

            Assert.Equal(PlcResponseCode.RequestTimeout, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_write_of_many_tags_is_cut_into_jobs_that_fit_the_PDU()
        {
            // 12 + 18 per tag (twelve address bytes, four header bytes, two data bytes with the pad):
            // twelve tags fit 240 bytes.
            var transport = Ready(240);
            var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(
                transport,
                S7Frames.WriteAck(2, Enumerable.Repeat((byte)0xFF, 12).ToArray()),
                S7Frames.WriteAck(3, Enumerable.Repeat((byte)0xFF, 11).ToArray()));

            var response = await WriteAsync(
                connection, Enumerable.Range(0, 23).Select(i => ($"t{i}", $"%MB{i}:BYTE", (object)i)).ToArray());
            await cpu.Running;

            for (var i = 0; i < 23; i++)
            {
                Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode($"t{i}"));
            }
            Assert.Equal(2, cpu.Requests.Count);
        }

        // ── The tag the connection hands out ───────────────────

        [Fact]
        public void The_connection_parses_tags_with_the_s7_syntax_and_says_what_it_can_do()
        {
            var connection = new S7Connection(ConnectionString.Parse(S7Uri), NewTransport());

            Assert.IsType<S7Tag>(connection.Parse("%DB1.DBW10:INT"));
            Assert.Throws<PlcInvalidFieldException>(() => connection.Parse("holding-register:1"));
            Assert.True(connection.PlcConnectionMetadata.CanRead);
            Assert.True(connection.PlcConnectionMetadata.CanWrite);
            Assert.True(connection.PlcConnectionMetadata.CanSubscribe);
        }

        [Fact]
        public async Task A_cyclic_subscription_reads_through_the_S7_connection()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport, S7Frames.ReadAck(2, (0xFF, 0x05, Hex("1234"))));
            var subscribed = (IPlcSubscriptionResponse)await connection.SubscriptionRequestBuilder!
                .AddCyclicField("value", "%DB1.DBW0:INT", TimeSpan.FromMilliseconds(50))
                .Build().ExecuteAsync();
            var received = new TaskCompletionSource<SubscriptionValueEventArgs>(
                TaskCreationOptions.RunContinuationsAsynchronously);
            var handle = subscribed.GetSubscriptionHandle("value");
            handle.PlcSubscriptionEvent += (_, e) => received.TrySetResult((SubscriptionValueEventArgs)e);

            var result = await received.Task.WaitAsync(TimeSpan.FromSeconds(5));
            Assert.Equal(PlcResponseCode.Ok, result.ResponseCode);
            Assert.Equal(0x1234, result.Value!.GetInt());
            await cpu.Running;
            await connection.UnsubscriptionRequestBuilder!.AddHandles(handle).Build().ExecuteAsync();
            connection.Close();
            await Assert.ThrowsAsync<ObjectDisposedException>(() => connection.SubscriptionRequestBuilder!
                .AddCyclicField("closed", "%DB1.DBW0:INT", TimeSpan.FromSeconds(1))
                .Build().ExecuteAsync());
        }

        [Fact]
        public void Closing_and_disposing_twice_is_safe()
        {
            var connection = ConnectQuietly(Ready());

            connection.Close();
            connection.Close();
            connection.Dispose();
            connection.Dispose();
            connection.Close();
        }

        [Fact]
        public async Task Native_subscription_completes_when_the_transport_disconnects()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport, S7Frames.Dt(S7Frames.UserData(2,
                Hex("000112081282010700000000"), Hex("FF090000"))));
            var subscription = await connection.SubscribeCyclicAsync(
                "%DB1.DBW10:INT", TimeSpan.FromSeconds(1));
            await cpu.Running;

            transport.Close();
            using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(3));
            await using var reader = subscription.ReadAllAsync(timeout.Token).GetAsyncEnumerator();
            Assert.False(await reader.MoveNextAsync());
        }

        [Fact]
        public async Task A_numeric_array_range_reads_and_writes_every_element()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x05, Hex("0001FFFE0003"))),
                S7Frames.WriteAck(3, 0xFF));
            var address = "%DB1.DBW10[2..4]:INT";

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(new[] { 1, -2, 3 }, read.GetList().Select(v => v.GetInt()).ToArray());
            var written = await WriteAsync(connection, address, new short[] { 4, 5, 6 });
            Assert.Equal(PlcResponseCode.Ok, written.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x05, 1, DataBlocks, 14, 0);
            item[5] = 3;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item },
                (0x05, Hex("000400050006"))), cpu.Requests[1]);
        }

        [Fact]
        public async Task A_bool_array_reads_packed_bits_and_writes_only_selected_bits()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex("4005"))),
                S7Frames.WriteAck(3, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF));
            const string address = "%DB1.DBX16.6[0..4]:BOOL";

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(new[] { true, false, true, false, true },
                read.GetList().Select(value => value.GetBool()).ToArray());
            var write = await WriteAsync(connection, address,
                new[] { true, false, true, false, true });
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var readItem = S7Frames.AddressItem(0x02, 1, DataBlocks, 16, 0);
            readItem[5] = 2;
            Assert.Equal(S7Frames.ReadRequest(2, readItem), cpu.Requests[0]);
            var bits = new[] { (16, 6), (16, 7), (17, 0), (17, 1), (17, 2) }
                .Select(bit => S7Frames.AddressItem(0x01, 1, DataBlocks, bit.Item1, bit.Item2)).ToArray();
            Assert.Equal(S7Frames.WriteRequest(3, bits,
                (0x03, Hex("01")), (0x03, Hex("00")), (0x03, Hex("01")),
                (0x03, Hex("00")), (0x03, Hex("01"))), cpu.Requests[1]);
        }

        [Fact]
        public async Task A_failed_bool_array_item_is_not_hidden_by_later_successes()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            transport.InjectTestData(S7Frames.WriteAck(2, 0x03, 0xFF, 0xFF));

            var response = await WriteAsync(connection, "%M0.5[0..2]:BOOL",
                new[] { true, false, true });

            Assert.Equal(PlcResponseCode.AccessDenied, response.GetResponseCode("v"));
        }

        [Fact]
        public async Task A_large_array_is_split_for_read_and_write_at_the_PDU_boundary()
        {
            var transport = Ready(240);
            using var connection = ConnectQuietly(transport);
            var bytes = Enumerable.Range(0, 230).Select(i => (byte)i).ToArray();
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, bytes[..222])),
                S7Frames.ReadAck(3, (0xFF, 0x04, bytes[222..])),
                S7Frames.WriteAck(4, 0xFF),
                S7Frames.WriteAck(5, 0xFF));
            const string address = "%DB1.DBB0[0..229]:BYTE";

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(bytes, read.GetList().Select(value => value.GetByte()).ToArray());
            var write = await WriteAsync(connection, address, bytes);
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var firstRead = S7Frames.AddressItem(0x02, 1, DataBlocks, 0, 0);
            firstRead[5] = 222;
            var secondRead = S7Frames.AddressItem(0x02, 1, DataBlocks, 222, 0);
            secondRead[5] = 8;
            Assert.Equal(S7Frames.ReadRequest(2, firstRead), cpu.Requests[0]);
            Assert.Equal(S7Frames.ReadRequest(3, secondRead), cpu.Requests[1]);
            var firstWrite = S7Frames.AddressItem(0x02, 1, DataBlocks, 0, 0);
            firstWrite[5] = 212;
            var secondWrite = S7Frames.AddressItem(0x02, 1, DataBlocks, 212, 0);
            secondWrite[5] = 18;
            Assert.Equal(S7Frames.WriteRequest(4, new[] { firstWrite }, (0x04, bytes[..212])), cpu.Requests[2]);
            Assert.Equal(S7Frames.WriteRequest(5, new[] { secondWrite }, (0x04, bytes[212..])), cpu.Requests[3]);
        }

        [Fact]
        public async Task A_fixed_string_array_reads_and_writes_each_header_and_value()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var data = Hex("0402486900000402596F0000");
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x09, data)),
                S7Frames.WriteAck(3, 0xFF));
            const string address = "%DB1:10[1..2]:STRING(4)";

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(new[] { "Hi", "Yo" },
                read.GetList().Select(value => value.GetString()).ToArray());
            var write = await WriteAsync(connection, address, new[] { "Hi", "Yo" });
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x03, 1, DataBlocks, 16, 0);
            item[5] = 12;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item }, (0x09, data)), cpu.Requests[1]);
        }

        [Fact]
        public async Task Large_wstring_array_elements_split_across_multiple_PDUs()
        {
            // A CPU granting less than 240 bytes is accepted only when less was asked for (pdu-size=128 asks for 112).
            var transport = Ready(128);
            using var connection = ConnectQuietly(transport, S7Uri + "&pdu-size=128");
            var first = new byte[204];
            var second = new byte[204];
            first[1] = second[1] = 100;
            first[3] = second[3] = 1;
            first[5] = (byte)'A';
            second[5] = (byte)'B';
            var data = first.Concat(second).ToArray();
            var replies = new List<byte[]?>();
            for (var i = 0; i < 4; i++)
            {
                var offset = i < 2 ? 0 : 204;
                offset += i % 2 == 0 ? 0 : 110;
                var length = i % 2 == 0 ? 110 : 94;
                replies.Add(S7Frames.ReadAck((ushort)(i + 2),
                    (0xFF, 0x04, data[offset..(offset + length)])));
            }
            for (var i = 0; i < 5; i++)
                replies.Add(S7Frames.WriteAck((ushort)(i + 6), 0xFF));
            var cpu = new FakeCpu(transport, replies.ToArray());
            const string address = "%DB1:0[0..1]:WSTRING(100)";

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(new[] { "A", "B" },
                read.GetList().Select(value => value.GetString()).ToArray());
            var write = await WriteAsync(connection, address, new[] { "A", "B" });
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            Assert.Equal(9, cpu.Requests.Count);
            for (var i = 0; i < 5; i++)
            {
                var offset = i * 100;
                var count = Math.Min(100, data.Length - offset);
                var item = S7Frames.AddressItem(0x02, 1, DataBlocks, offset, 0);
                item[5] = (byte)count;
                Assert.Equal(S7Frames.WriteRequest((ushort)(i + 6), new[] { item },
                    (0x04, data[offset..(offset + count)])), cpu.Requests[i + 4]);
            }
        }

        [Theory]
        [InlineData("LINT", "FFFFFFFFFFFFFFFE", -2L)]
        [InlineData("ULINT", "FFFFFFFFFFFFFFFF", ulong.MaxValue)]
        [InlineData("LWORD", "0123456789ABCDEF", 0x0123456789ABCDEFUL)]
        [InlineData("LREAL", "3FF0000000000000", 1.0)]
        public async Task Eight_byte_types_use_byte_addresses_and_round_trip_values(
            string type, string wireHex, object value)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex(wireHex))),
                S7Frames.WriteAck(3, 0xFF));
            var address = "%DB1:0:" + type;

            var read = ValueOf(await ReadAsync(connection, address));
            switch (type)
            {
                case "LINT": Assert.Equal(-2L, Assert.IsType<PlcLINT>(read).GetLong()); break;
                case "ULINT": Assert.Equal(ulong.MaxValue, Assert.IsType<PlcULINT>(read).GetUlong()); break;
                case "LWORD": Assert.Equal(0x0123456789ABCDEFUL, Assert.IsType<PlcLWORD>(read).GetUlong()); break;
                default: Assert.Equal(1.0, Assert.IsType<PlcLREAL>(read).GetDouble()); break;
            }
            var write = await WriteAsync(connection, address, value);
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x02, 1, DataBlocks, 0, 0);
            item[5] = 8;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item }, (0x04, Hex(wireHex))), cpu.Requests[1]);
        }

        [Fact]
        public void Decimal_LINT_values_keep_every_integer_bit()
        {
            var tag = S7Tag.Parse("%DB1:0:LINT");

            Assert.Equal(Hex("0020000000000001"),
                S7Connection.EncodeValue(tag, 9007199254740993m));
            Assert.Throws<FormatException>(() => S7Connection.EncodeValue(tag, 1.5m));
        }

        [Theory]
        [InlineData("TIME", "000003E8")]
        [InlineData("DATE", "0001")]
        [InlineData("TIME_OF_DAY", "000003E8")]
        [InlineData("S5TIME", "0100")]
        [InlineData("DATE_AND_TIME", "2408191435071232")]
        [InlineData("DTL", "07E801020303040500000000")]
        public async Task Temporal_types_round_trip_their_documented_wire_layout(string type, string wireHex)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex(wireHex))),
                S7Frames.WriteAck(3, 0xFF));
            object value = type switch
            {
                "TIME" or "S5TIME" => TimeSpan.FromSeconds(1),
                "DATE" => new DateOnly(1990, 1, 2),
                "TIME_OF_DAY" => new TimeOnly(0, 0, 1),
                "DATE_AND_TIME" => new DateTime(2024, 8, 19, 14, 35, 7, 123),
                _ => new DateTime(2024, 1, 2, 3, 4, 5)
            };
            var address = "%DB1:0:" + type;

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(value switch
            {
                TimeSpan duration => duration,
                DateOnly date => date,
                TimeOnly time => time,
                DateTime dateTime => dateTime,
                _ => throw new InvalidOperationException()
            }, read switch
            {
                PlcTIME duration => (object)duration.GetDuration(),
                PlcDATE date => date.GetDate(),
                PlcTIME_OF_DAY time => time.GetTime(),
                PlcDATE_AND_TIME dateTime => dateTime.GetDateTime(),
                PlcDATE_AND_LTIME longDateTime => longDateTime.GetDateTime(),
                _ => throw new InvalidOperationException()
            });
            var write = await WriteAsync(connection, address, value);
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x02, 1, DataBlocks, 0, 0);
            item[5] = (byte)Hex(wireHex).Length;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item }, (0x04, Hex(wireHex))), cpu.Requests[1]);
        }

        [Theory]
        [InlineData("LTIME")]
        [InlineData("LTIME_OF_DAY")]
        [InlineData("DATE_AND_LTIME")]
        public async Task Nanosecond_types_preserve_their_64_bit_wire_value(string type)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x04, Hex("000000003B9ACA00"))),
                S7Frames.WriteAck(3, 0xFF));
            var address = "%DB1:0:" + type;
            object value = type == "DATE_AND_LTIME"
                ? DateTime.UnixEpoch.AddSeconds(1) : 1_000_000_000UL;

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal(1_000_000_000UL, type switch
            {
                "LTIME" => Assert.IsType<PlcLTIME>(read).GetNanoseconds(),
                "LTIME_OF_DAY" => Assert.IsType<PlcLTIME_OF_DAY>(read).GetNanosecondsSinceMidnight(),
                _ => Assert.IsType<PlcDATE_AND_LTIME>(read).GetNanosecondsSinceEpoch()
            });
            var write = await WriteAsync(connection, address, value);
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x02, 1, DataBlocks, 0, 0);
            item[5] = 8;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item },
                (0x04, Hex("000000003B9ACA00"))), cpu.Requests[1]);
        }

        [Theory]
        [InlineData("TIME")]
        [InlineData("S5TIME")]
        [InlineData("DATE")]
        [InlineData("DATE_AND_TIME")]
        public async Task Unrepresentable_temporal_values_are_rejected_before_send(string type)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            object value = type switch
            {
                "TIME" => TimeSpan.FromMilliseconds(-1),
                "S5TIME" => TimeSpan.FromMilliseconds(11),
                "DATE" => new DateOnly(1989, 12, 31),
                _ => new DateTime(2090, 1, 1)
            };

            var response = await WriteAsync(connection, "%DB1:0:" + type, value);

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("v"));
            Assert.Empty(transport.GetAllWrittenData());
        }

        [Theory]
        [InlineData("LDT")]
        [InlineData("DATE_AND_LTIME")]
        public async Task Pre_epoch_fractional_long_dates_are_rejected_before_send(string type)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);

            var response = await WriteAsync(connection, "%DB1:0:" + type,
                new DateTime(1969, 12, 31, 23, 59, 59, 500));

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("v"));
            Assert.Empty(transport.GetAllWrittenData());
        }

        [Theory]
        [InlineData("CHAR", 0x03, "41")]
        [InlineData("WCHAR", 0x13, "0041")]
        public async Task Character_tags_read_and_write_one_character(
            string type, byte addressSize, string wireValue)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x09, Hex(wireValue))),
                S7Frames.WriteAck(3, 0xFF));
            var address = "%DB1.DB0:" + type;

            var read = ValueOf(await ReadAsync(connection, address));
            Assert.Equal("A", read.GetString());
            if (type == "WCHAR")
                Assert.IsType<PlcWCHAR>(read);
            else
                Assert.IsType<PlcCHAR>(read);
            var write = await WriteAsync(connection, address, "A");
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(addressSize, 1, DataBlocks, 0, 0);
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item },
                (0x09, Hex(wireValue))), cpu.Requests[1]);
        }

        [Fact]
        public async Task Wchar_array_returns_wide_character_values()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x09, Hex("00410042"))),
                S7Frames.WriteAck(3, 0xFF));
            const string address = "%DB1.DB0[0..1]:WCHAR";

            var values = ValueOf(await ReadAsync(connection, address)).GetList().ToArray();
            Assert.Equal(new[] { "A", "B" }, values.Select(value => value.GetString()).ToArray());
            Assert.All(values, value => Assert.IsType<PlcWCHAR>(value));
            var write = await WriteAsync(connection, address, new[] { "C", "D" });
            Assert.Equal(PlcResponseCode.Ok, write.GetResponseCode("v"));
            await cpu.Running;

            var item = S7Frames.AddressItem(0x13, 1, DataBlocks, 0, 0);
            item[5] = 2;
            Assert.Equal(S7Frames.ReadRequest(2, item), cpu.Requests[0]);
            Assert.Equal(S7Frames.WriteRequest(3, new[] { item },
                (0x09, Hex("00430044"))), cpu.Requests[1]);
        }

        [Theory]
        [InlineData("%DB1.DB0:CHAR", "é")]
        [InlineData("%DB1.DB0:WCHAR", "AB")]
        public async Task Character_values_that_do_not_fit_are_rejected_before_send(
            string address, string value)
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);

            var response = await WriteAsync(connection, address, value);

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("v"));
            Assert.Empty(transport.GetAllWrittenData());
        }

        [Fact]
        public async Task Ping_reads_the_configured_tag()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport,
                S7Uri + "&ping-address=%25DB1.DBW4:INT");
            var cpu = new FakeCpu(transport,
                S7Frames.ReadAck(2, (0xFF, 0x05, Hex("1234"))));

            await connection.PingAsync();
            await cpu.Running;

            Assert.Equal(S7Frames.ReadRequest(2,
                S7Frames.AddressItem(0x05, 1, DataBlocks, 4, 0)), cpu.Requests[0]);
        }

        [Fact]
        public async Task An_array_with_the_wrong_value_count_sends_no_write()
        {
            var transport = Ready();
            using var connection = ConnectQuietly(transport);

            var response = await WriteAsync(connection, "%DB1.DBW10[0..2]:INT",
                new short[] { 1, 2 });

            Assert.Equal(PlcResponseCode.InvalidDatatype, response.GetResponseCode("v"));
            Assert.Empty(transport.GetAllWrittenData());
        }

        [Theory]
        [InlineData("0")]
        [InlineData("-1")]
        [InlineData("bad")]
        public void Invalid_subscription_polling_interval_is_rejected(string interval)
        {
            Assert.Throws<PlcConnectionException>(() => new S7Connection(
                ConnectionString.Parse(S7Uri + "&subscription-polling-interval-ms=" + interval),
                NewTransport()));
        }
    }
}
