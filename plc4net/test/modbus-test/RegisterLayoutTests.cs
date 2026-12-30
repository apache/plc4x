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
using System.Threading.Tasks;
using org.apache.plc4net.drivers.modbus.readwrite.model;
using org.apache.plc4net.types;
using Xunit;
using static org.apache.plc4net.drivers.modbus.test.ConnectionTestSupport;

namespace org.apache.plc4net.drivers.modbus.test
{
    /// <summary>
    /// Values narrower than a register, laid out as plc4go (RegisterCodec.go) and plc4j (ModbusRegisterCodec) lay
    /// them out: a lone BOOL or 8-bit value is padded to a whole register, the padding first in big endian and
    /// around it in little endian; several are packed, bit by bit or byte by byte, most significant first. The
    /// byte-swap orders swap the two bytes of every register first.
    /// </summary>
    public class RegisterLayoutTests
    {
        private static byte[] Pdu(string hex) => Convert.FromHexString(hex);

        [Theory]
        [InlineData("BIG_ENDIAN", "0001", "FFFE")]
        [InlineData("LITTLE_ENDIAN", "0100", "FEFF")]
        [InlineData("BIG_ENDIAN_BYTE_SWAP", "0100", "FEFF")]
        [InlineData("LITTLE_ENDIAN_BYTE_SWAP", "0001", "FFFE")]
        public async Task A_holding_register_is_read_as_BOOL(string byteOrder, string trueWire, string falseWire)
        {
            foreach (var (wire, expected) in new[] { (trueWire, true), (falseWire, false) })
            {
                var transport = NewTransport();
                transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("0302" + wire)));
                using var connection = NewTcp(transport);

                var response = await ReadAsync(connection, $"holding-register:1:BOOL{{byte-order:'{byteOrder}'}}");

                Assert.Equal(expected, ValueOf(response).GetBool());
                Assert.Equal(ModbusFrames.Tcp(1, 1, Pdu("0300000001")), transport.GetAllWrittenData());
            }
        }

        [Theory]
        [InlineData("4x00001:BOOL")]
        [InlineData("holding-register:1:BOOL")]
        [InlineData("input-register:1:BOOL")]
        public void A_register_tag_can_be_BOOL_in_both_address_syntaxes(string address)
        {
            var tag = ModbusTag.Parse(address);

            Assert.Equal(ModbusDataType.BOOL, tag.DataType);
            Assert.Equal(1, tag.RegisterCount);
        }

        [Fact]
        public async Task The_ping_address_of_plc4go_and_plc4j_reads_holding_register_1()
        {
            var transport = NewTransport();
            transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("03020000")));
            using var connection = NewTcp(transport, "?ping-address=4x00001:BOOL");

            await connection.PingAsync();

            Assert.Equal(ModbusFrames.Tcp(1, 1, Pdu("0300000001")), transport.GetAllWrittenData());
        }

        [Theory]
        [InlineData("BIG_ENDIAN", "A000")]
        [InlineData("LITTLE_ENDIAN", "A000")]
        [InlineData("BIG_ENDIAN_BYTE_SWAP", "00A0")]
        [InlineData("LITTLE_ENDIAN_BYTE_SWAP", "00A0")]
        public async Task Several_BOOLs_are_packed_into_one_register(string byteOrder, string wire)
        {
            var transport = NewTransport();
            transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("0302" + wire)));
            using var connection = NewTcp(transport);

            var response = await ReadAsync(connection, $"holding-register:1[0..2]:BOOL{{byte-order:'{byteOrder}'}}");

            Assert.Equal(new[] { true, false, true }, ValueOf(response).GetList().Select(value => value.GetBool()));
            Assert.Equal(ModbusFrames.Tcp(1, 1, Pdu("0300000001")), transport.GetAllWrittenData());
        }

        [Fact]
        public void Seventeen_BOOLs_take_two_registers()
        {
            Assert.Equal(2, ModbusTag.Parse("holding-register:1[0..16]:BOOL").RegisterCount);
            Assert.Equal(1, ModbusTag.Parse("holding-register:1[0..15]:BOOL").RegisterCount);
        }

        [Theory]
        [InlineData("BIG_ENDIAN", true, "0001")]
        [InlineData("LITTLE_ENDIAN", true, "0100")]
        [InlineData("BIG_ENDIAN_BYTE_SWAP", true, "0100")]
        [InlineData("LITTLE_ENDIAN_BYTE_SWAP", true, "0001")]
        [InlineData("BIG_ENDIAN", false, "0000")]
        public async Task A_BOOL_is_written_to_a_holding_register(string byteOrder, bool value, string wire)
        {
            var transport = NewTransport();
            transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("060000" + wire)));
            using var connection = NewTcp(transport);

            var response = await WriteAsync(connection, $"holding-register:1:BOOL{{byte-order:'{byteOrder}'}}", value);

            Assert.Equal(PlcResponseCode.Ok, response.GetResponseCode("v"));
            Assert.Equal(ModbusFrames.Tcp(1, 1, Pdu("060000" + wire)), transport.GetAllWrittenData());
        }

        [Theory]
        // A lone byte: plc4go and plc4j put it in the low byte in big endian and in the first byte in little
        // endian; the byte-swap orders swap that.
        [InlineData("BIG_ENDIAN", "0042")]
        [InlineData("LITTLE_ENDIAN", "4200")]
        [InlineData("BIG_ENDIAN_BYTE_SWAP", "4200")]
        [InlineData("LITTLE_ENDIAN_BYTE_SWAP", "0042")]
        public async Task A_lone_byte_sits_where_plc4go_and_plc4j_put_it(string byteOrder, string wire)
        {
            var transport = NewTransport();
            transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("0302" + wire)));
            using var connection = NewTcp(transport);

            var response = await ReadAsync(connection, $"holding-register:1:USINT{{byte-order:'{byteOrder}'}}");

            Assert.Equal((byte)0x42, ValueOf(response).GetByte());
        }

        [Theory]
        [InlineData("BIG_ENDIAN", "1122")]
        [InlineData("LITTLE_ENDIAN", "1122")]
        [InlineData("BIG_ENDIAN_BYTE_SWAP", "2211")]
        [InlineData("LITTLE_ENDIAN_BYTE_SWAP", "2211")]
        public async Task Packed_bytes_are_swapped_by_the_byte_swap_orders(string byteOrder, string wire)
        {
            var transport = NewTransport();
            transport.InjectTestData(ModbusFrames.Tcp(1, 1, Pdu("0302" + wire)));
            using var connection = NewTcp(transport);

            var response = await ReadAsync(connection, $"holding-register:1[0..1]:USINT{{byte-order:'{byteOrder}'}}");

            Assert.Equal(new byte[] { 0x11, 0x22 }, ValueOf(response).GetList().Select(value => value.GetByte()));
        }
    }
}
