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
using System.Text;
using org.apache.plc4net.spi.generation;
using Xunit;

namespace org.apache.plc4net.spi.test.generation
{
    /// <summary>
    /// Round-trip coverage for the bit-level codec every generated driver depends on.
    /// </summary>
    public class BufferTests
    {
        private static ReadBuffer Reader(Action<WriteBuffer> write)
        {
            var wb = new WriteBuffer();
            write(wb);
            return new ReadBuffer(wb.GetBytes());
        }

        [Fact]
        public void An_array_element_that_read_nothing_fails_the_array()
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02 });
            rb.ReadByte("", 8);

            var e = Assert.Throws<ParseException>(() => rb.EnsureAdvanced(8, "items", 3));
            Assert.Equal("reading item 3 of items did not advance the read position", e.Message);
        }

        [Fact]
        public void A_byte_array_of_a_given_length_reads_that_many_bytes()
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            Assert.Equal(new byte[] { 0x02, 0x03 }, rb.ReadByteArrayOfLength("items", 2));
            Assert.Equal(24, rb.GetPos());
        }

        [Theory]
        [InlineData(-1L)]
        [InlineData(3L)]
        // (int) n * 8 wraps to 8 for this size: it used to read a single byte.
        [InlineData(0x20000001L)]
        [InlineData(long.MaxValue)]
        public void A_byte_array_length_outside_the_buffer_fails_before_reading(long byteLength)
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            var e = Assert.Throws<ParseException>(() => rb.ReadByteArrayOfLength("items", byteLength));
            Assert.Contains("items", e.Message);
            Assert.Equal(8, rb.GetPos());
        }

        [Fact]
        public void The_end_of_an_array_of_a_given_length_is_a_bit_position()
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            Assert.Equal(24, rb.GetEndPosOfLength("items", 2));
            Assert.Equal(8, rb.GetPos());
        }

        [Theory]
        [InlineData(-1L)]
        [InlineData(3L)]
        [InlineData(0x20000001L)]
        public void An_array_length_outside_the_buffer_fails_before_the_first_element(long byteLength)
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            var e = Assert.Throws<ParseException>(() => rb.GetEndPosOfLength("items", byteLength));
            Assert.Contains("items", e.Message);
        }

        [Theory]
        [InlineData(0L, 8, 0)]
        [InlineData(2L, 8, 2)]
        [InlineData(16L, 1, 16)]
        // A complex element counts as at least one bit.
        [InlineData(16L, 0, 16)]
        public void A_count_the_bits_left_can_hold_is_returned(long count, int minElementBits, int expected)
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            Assert.Equal(expected, rb.GetCount("items", count, minElementBits));
            Assert.Equal(8, rb.GetPos());
        }

        [Theory]
        [InlineData(-1L, 8)]
        [InlineData(3L, 8)]
        [InlineData(2L, 16)]
        [InlineData(17L, 1)]
        [InlineData(17L, 0)]
        // (int) n wraps to 1 for this count.
        [InlineData(0x100000001L, 8)]
        [InlineData(long.MaxValue, 1)]
        public void A_count_outside_the_buffer_fails_before_the_first_element(long count, int minElementBits)
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02, 0x03 });
            rb.ReadByte("", 8);

            var e = Assert.Throws<ParseException>(() => rb.GetCount("items", count, minElementBits));
            Assert.Contains("items", e.Message);
            Assert.Equal(8, rb.GetPos());
        }

        [Fact]
        public void A_string_of_a_given_length_reads_that_many_bits()
        {
            var rb = new ReadBuffer(new byte[] { 0x01, (byte) 'a', (byte) 'b' });
            rb.ReadByte("", 8);

            Assert.Equal("ab", rb.ReadStringOfLength("text", 16, Encoding.UTF8));
            Assert.Equal(24, rb.GetPos());
        }

        [Theory]
        [InlineData(-8L)]
        [InlineData(12L)]
        [InlineData(24L)]
        // (int) n wraps to 8 for this length.
        [InlineData(0x100000008L)]
        public void A_string_length_outside_the_buffer_fails_before_reading(long bitLength)
        {
            var rb = new ReadBuffer(new byte[] { 0x01, (byte) 'a', (byte) 'b' });
            rb.ReadByte("", 8);

            var e = Assert.Throws<ParseException>(() => rb.ReadStringOfLength("text", bitLength, Encoding.UTF8));
            Assert.Contains("text", e.Message);
            Assert.Equal(8, rb.GetPos());
        }

        [Fact]
        public void An_array_element_that_moved_the_position_back_fails_the_array()
        {
            var rb = new ReadBuffer(new byte[] { 0x01, 0x02 });
            rb.ReadByte("", 8);

            Assert.Throws<ParseException>(() => rb.EnsureAdvanced(16, "items", 0));
        }

        [Fact]
        public void An_array_element_that_read_a_bit_passes()
        {
            var rb = new ReadBuffer(new byte[] { 0x01 });
            rb.ReadBit("");

            rb.EnsureAdvanced(0, "items", 0);
        }

        [Fact]
        public void Bits_are_written_and_read_most_significant_first()
        {
            var wb = new WriteBuffer();
            wb.WriteBit("", true);
            wb.WriteBit("", false);
            wb.WriteBit("", true);
            wb.WriteBit("", false);
            wb.WriteBit("", false);
            wb.WriteBit("", false);
            wb.WriteBit("", false);
            wb.WriteBit("", true);

            Assert.Equal(new byte[] { 0xA1 }, wb.GetBytes());
        }

        [Theory]
        [InlineData(0UL)]
        [InlineData(1UL)]
        [InlineData(0x00000000FFFFFFFFUL)]
        [InlineData(0xFFFFFFFF00000000UL)]
        [InlineData(0x0123456789ABCDEFUL)]
        [InlineData(ulong.MaxValue)]
        public void Ulong_round_trips_at_64_bits(ulong value)
        {
            // The reader used to consume (bitLength - 32) + bitLength bits, i.e. 96
            // bits for a 64 bit field, so this never round-tripped.
            var rb = Reader(wb => wb.WriteUlong("", 64, value));

            Assert.Equal(value, rb.ReadUlong("", 64));
        }

        [Theory]
        [InlineData(0L)]
        [InlineData(-1L)]
        [InlineData(long.MinValue)]
        [InlineData(long.MaxValue)]
        public void Long_round_trips_at_64_bits(long value)
        {
            var rb = Reader(wb => wb.WriteLong("", 64, value));

            Assert.Equal(value, rb.ReadLong("", 64));
        }

        [Fact]
        public void Writer_emits_exactly_the_declared_width()
        {
            var wb = new WriteBuffer();
            wb.WriteUlong("", 64, ulong.MaxValue);

            Assert.Equal(64, wb.GetPos());
            Assert.Equal(8, wb.GetBytes().Length);
        }

        [Theory]
        [InlineData(-8, 4)]   // sign bit set in a narrow field
        [InlineData(7, 4)]
        [InlineData(-1, 12)]
        [InlineData(-32768, 16)]
        public void Signed_fields_are_sign_extended(int value, int bitLength)
        {
            var rb = Reader(wb => wb.WriteInt("", bitLength, value));

            Assert.Equal(value, rb.ReadInt("", bitLength));
        }

        [Fact]
        public void Unaligned_fields_pack_back_to_back()
        {
            var rb = Reader(wb =>
            {
                wb.WriteBit("", true);
                wb.WriteUshort("", 12, 0x0ABC);
                wb.WriteByte("", 3, 0x05);
            });

            Assert.True(rb.ReadBit(""));
            Assert.Equal((ushort)0x0ABC, rb.ReadUshort("", 12));
            Assert.Equal((byte)0x05, rb.ReadByte("", 3));
        }

        [Fact]
        public void Float32_round_trips()
        {
            var rb = Reader(wb => wb.WriteFloat("", 32, 22.0f));

            Assert.Equal(22.0f, rb.ReadFloat("", 32));
        }

        [Fact]
        public void Float32_is_read_big_endian_off_the_wire()
        {
            // 0x41B00000 is 22.0f in IEEE-754, most significant byte first.
            var rb = new ReadBuffer(new byte[] { 0x41, 0xB0, 0x00, 0x00 });

            Assert.Equal(22.0f, rb.ReadFloat("", 32));
        }

        [Fact]
        public void Double64_round_trips()
        {
            var rb = Reader(wb => wb.WriteDouble("", 64, -1234.5678d));

            Assert.Equal(-1234.5678d, rb.ReadDouble("", 64), 9);
        }

        [Fact]
        public void Double_at_32_bits_reads_as_a_float()
        {
            // Previously handed a 4 byte array to BitConverter.ToDouble and threw.
            var rb = Reader(wb => wb.WriteFloat("", 32, 1.5f));

            Assert.Equal(1.5d, rb.ReadDouble("", 32), 6);
        }

        [Theory]
        [InlineData(0.0f)]
        [InlineData(22.0f)]
        [InlineData(-5.12f)]
        [InlineData(20.48f)]
        [InlineData(-20.48f)]
        public void Knx_16bit_float_round_trips(float value)
        {
            // These all land exactly on the 0.01 * mantissa * 2^exp grid; see
            // Knx_16bit_float_is_coarse_at_the_top_of_its_range for values that
            // do not.
            // The 16 bit KNX branch of WriteFloat used to be an empty block that
            // emitted nothing at all.
            var rb = Reader(wb => wb.WriteFloat("", 16, value));

            Assert.Equal(value, rb.ReadFloat("", 16), 2);
        }

        [Fact]
        public void Knx_16bit_float_is_coarse_at_the_top_of_its_range()
        {
            // DPT 9.x stores 0.01 * mantissa * 2^exp with an 11 bit mantissa, so at
            // exp 15 the smallest step is 0.01 * 2^15 = 327.68. Values near the
            // 670760 maximum therefore snap to the nearest multiple of that step;
            // this is the format's resolution, not a rounding defect.
            var rb = Reader(wb => wb.WriteFloat("", 16, 670760.0f));

            Assert.Equal(670760.0f, rb.ReadFloat("", 16), 327.68f);
        }

        [Fact]
        public void String_round_trips_and_is_padded_to_the_field_width()
        {
            var rb = Reader(wb => wb.WriteString("", 64, "UTF8", "plc4x"));

            Assert.Equal("plc4x", rb.ReadString("", 64, Encoding.UTF8));
        }

        [Fact]
        public void Byte_array_round_trips()
        {
            var payload = new byte[] { 0xDE, 0xAD, 0xBE, 0xEF };
            var rb = Reader(wb => wb.WriteByteArray("", payload));

            Assert.Equal(payload, rb.ReadByteArray("", 32));
        }

        [Fact]
        public void HasMore_allows_a_read_that_exactly_fills_the_buffer()
        {
            var rb = new ReadBuffer(new byte[] { 0x00, 0x00 });

            Assert.True(rb.HasMore(16));  // was false: the check used < instead of <=
            Assert.False(rb.HasMore(17));
        }

        [Fact]
        public void HasMore_rejects_a_negative_bit_length()
        {
            // A negative bit length is nonsensical and should not silently return true
            // just because the comparison would hold for any non-negative remaining.
            var rb = new ReadBuffer(new byte[] { 0x00, 0x00 });

            Assert.False(rb.HasMore(-1));
            Assert.False(rb.HasMore(int.MinValue));
        }

        [Fact]
        public void Reading_past_the_end_reports_a_parse_error()
        {
            var rb = new ReadBuffer(new byte[] { 0x01 });

            var ex = Assert.Throws<ParseException>(() => rb.ReadUint("", 32));
            Assert.Contains("Not enough data", ex.Message);
        }

        // ── little-endian byte order ────────────────────────────

        private static ReadBuffer LittleEndianReader(Action<WriteBuffer> write)
        {
            var wb = new WriteBuffer();
            wb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            write(wb);
            wb.PopByteOrder();
            var rb = new ReadBuffer(wb.GetBytes());
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            return rb;
        }

        [Fact]
        public void Default_byte_order_is_still_big_endian()
        {
            // No push at all - every existing S7 / Modbus call site. Locks in
            // that adding the byte-order stack changed nothing by default.
            var rb = new ReadBuffer(new byte[] { 0x12, 0x34 });

            Assert.Equal((ushort)0x1234, rb.ReadUshort("", 16));
        }

        [Fact]
        public void Little_endian_16_bit_unsigned_is_read_off_the_wire_byte_reversed()
        {
            // 0x34, 0x12 little-endian is 0x1234, not 0x3412 - a wrong
            // direction swap or a no-op would both produce a different value.
            var rb = new ReadBuffer(new byte[] { 0x34, 0x12 });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Equal((ushort)0x1234, rb.ReadUshort("", 16));
        }

        [Fact]
        public void Little_endian_24_bit_unsigned_reverses_exactly_three_bytes()
        {
            // SLMP's device number: 3 bytes, little-endian. The unused high
            // byte of the uint must not end up in the swap.
            var rb = new ReadBuffer(new byte[] { 0x03, 0x02, 0x01 });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Equal(0x010203u, rb.ReadUint("", 24));
        }

        [Fact]
        public void Little_endian_32_bit_and_64_bit_unsigned_reverse_their_whole_width()
        {
            var rb32 = new ReadBuffer(new byte[] { 0x04, 0x03, 0x02, 0x01 });
            rb32.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            Assert.Equal(0x01020304u, rb32.ReadUint("", 32));

            var rb64 = new ReadBuffer(new byte[] { 0x08, 0x07, 0x06, 0x05, 0x04, 0x03, 0x02, 0x01 });
            rb64.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            Assert.Equal(0x0102030405060708u, rb64.ReadUlong("", 64));
        }

        [Fact]
        public void Little_endian_8_bit_fields_are_unaffected()
        {
            // A single byte has no order to reverse.
            var rb = new ReadBuffer(new byte[] { 0xAB });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Equal((byte)0xAB, rb.ReadByte("", 8));
        }

        [Theory]
        [InlineData((ushort)0x1234)]
        [InlineData((ushort)0)]
        [InlineData(ushort.MaxValue)]
        public void Little_endian_16_bit_unsigned_round_trips(ushort value)
        {
            var rb = LittleEndianReader(wb => wb.WriteUshort("", 16, value));

            Assert.Equal(value, rb.ReadUshort("", 16));
        }

        [Theory]
        [InlineData(0x010203u)]
        [InlineData(0u)]
        [InlineData(0xFFFFFFu)]
        public void Little_endian_24_bit_unsigned_round_trips(uint value)
        {
            var rb = LittleEndianReader(wb => wb.WriteUint("", 24, value));

            Assert.Equal(value, rb.ReadUint("", 24));
        }

        [Fact]
        public void Little_endian_write_then_default_read_produces_the_reversed_wire_bytes()
        {
            // Proves the WriteBuffer side swaps too, independently of ReadBuffer:
            // write 0x1234 little-endian, then read the raw wire bytes back
            // big-endian (no push) and see them reversed.
            var wb = new WriteBuffer();
            wb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            wb.WriteUshort("", 16, 0x1234);
            wb.PopByteOrder();

            Assert.Equal(new byte[] { 0x34, 0x12 }, wb.GetBytes());
        }

        [Theory]
        [InlineData(-1, 16)]
        [InlineData(-2, 16)]
        [InlineData(short.MinValue, 16)]
        [InlineData(1, 24)]
        [InlineData(-1, 24)]
        public void Little_endian_signed_fields_round_trip_sign_extended(int value, int bitLength)
        {
            var rb = LittleEndianReader(wb => wb.WriteInt("", bitLength, value));

            Assert.Equal(value, rb.ReadInt("", bitLength));
        }

        [Fact]
        public void Little_endian_negative_16_bit_signed_is_read_off_the_wire_byte_reversed()
        {
            // -2 as a 16 bit two's-complement value is 0xFFFE; little-endian on
            // the wire that is [0xFE, 0xFF] - the low byte first.
            var rb = new ReadBuffer(new byte[] { 0xFE, 0xFF });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Equal(-2, rb.ReadInt("", 16));
        }

        [Fact]
        public void Pop_restores_the_byte_order_the_matching_push_replaced()
        {
            var rb = new ReadBuffer(new byte[] { 0x34, 0x12, 0x12, 0x34 });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            Assert.Equal((ushort)0x1234, rb.ReadUshort("", 16)); // little-endian
            rb.PopByteOrder();

            Assert.Equal((ushort)0x1234, rb.ReadUshort("", 16)); // back to default big-endian
        }

        [Theory]
        [InlineData(0x00000000u, "00000000", "00000000")]
        [InlineData(0x80000000u, "00000080", "80000000")]
        [InlineData(0x3FC00000u, "0000C03F", "3FC00000")]
        [InlineData(0xC1B00000u, "0000B0C1", "C1B00000")]
        [InlineData(0x00000001u, "01000000", "00000001")]
        [InlineData(0x00800000u, "00008000", "00800000")]
        [InlineData(0x7F7FFFFFu, "FFFF7F7F", "7F7FFFFF")]
        [InlineData(0x7F800000u, "0000807F", "7F800000")]
        [InlineData(0xFF800000u, "000080FF", "FF800000")]
        [InlineData(0x7FC12345u, "4523C17F", "7FC12345")]
        public void Float32_matches_fixed_wire_vectors_in_both_byte_orders(
            uint bits, string littleEndianHex, string bigEndianHex)
        {
            foreach (var order in new[] { ByteOrder.LITTLE_ENDIAN, ByteOrder.BIG_ENDIAN })
            {
                var wire = Convert.FromHexString(order == ByteOrder.LITTLE_ENDIAN ? littleEndianHex : bigEndianHex);
                var rb = new ReadBuffer(wire);
                rb.PushByteOrder(order);
                Assert.Equal(bits, unchecked((uint)BitConverter.SingleToInt32Bits(rb.ReadFloat("", 32))));
                Assert.Equal(32, rb.GetPos());

                var wb = new WriteBuffer();
                wb.PushByteOrder(order);
                wb.WriteFloat("", 32, BitConverter.Int32BitsToSingle(unchecked((int)bits)));
                Assert.Equal(wire, wb.GetBytes());
                Assert.Equal(32, wb.GetPos());
            }
        }

        [Theory]
        [InlineData(0x0000000000000000UL, "0000000000000000", "0000000000000000")]
        [InlineData(0x8000000000000000UL, "0000000000000080", "8000000000000000")]
        [InlineData(0x3FF8000000000000UL, "000000000000F83F", "3FF8000000000000")]
        [InlineData(0xC036000000000000UL, "00000000000036C0", "C036000000000000")]
        [InlineData(0x0000000000000001UL, "0100000000000000", "0000000000000001")]
        [InlineData(0x0010000000000000UL, "0000000000001000", "0010000000000000")]
        [InlineData(0x7FEFFFFFFFFFFFFFUL, "FFFFFFFFFFFFEF7F", "7FEFFFFFFFFFFFFF")]
        [InlineData(0x7FF0000000000000UL, "000000000000F07F", "7FF0000000000000")]
        [InlineData(0xFFF0000000000000UL, "000000000000F0FF", "FFF0000000000000")]
        [InlineData(0x7FF8123456789ABCUL, "BC9A78563412F87F", "7FF8123456789ABC")]
        public void Double64_matches_fixed_wire_vectors_in_both_byte_orders(
            ulong bits, string littleEndianHex, string bigEndianHex)
        {
            foreach (var order in new[] { ByteOrder.LITTLE_ENDIAN, ByteOrder.BIG_ENDIAN })
            {
                var wire = Convert.FromHexString(order == ByteOrder.LITTLE_ENDIAN ? littleEndianHex : bigEndianHex);
                var rb = new ReadBuffer(wire);
                rb.PushByteOrder(order);
                Assert.Equal(bits, unchecked((ulong)BitConverter.DoubleToInt64Bits(rb.ReadDouble("", 64))));
                Assert.Equal(64, rb.GetPos());

                var wb = new WriteBuffer();
                wb.PushByteOrder(order);
                wb.WriteDouble("", 64, BitConverter.Int64BitsToDouble(unchecked((long)bits)));
                Assert.Equal(wire, wb.GetBytes());
                Assert.Equal(64, wb.GetPos());
            }
        }

        [Theory]
        [InlineData(ByteOrder.LITTLE_ENDIAN, "0000C03F")]
        [InlineData(ByteOrder.BIG_ENDIAN, "3FC00000")]
        public void Double_at_32_bits_uses_float_wire_encoding(ByteOrder order, string hex)
        {
            var wire = Convert.FromHexString(hex);
            var rb = new ReadBuffer(wire);
            rb.PushByteOrder(order);
            Assert.Equal(1.5d, rb.ReadDouble("", 32));
            Assert.Equal(32, rb.GetPos());

            var wb = new WriteBuffer();
            wb.PushByteOrder(order);
            wb.WriteDouble("", 32, 1.5d);
            Assert.Equal(wire, wb.GetBytes());
            Assert.Equal(32, wb.GetPos());
        }

        [Theory]
        [InlineData(0.0d, 0x00000000u)]
        [InlineData(-0.0d, 0x80000000u)]
        [InlineData(double.PositiveInfinity, 0x7F800000u)]
        [InlineData(double.NegativeInfinity, 0xFF800000u)]
        [InlineData(double.MaxValue, 0x7F800000u)]
        [InlineData(double.MinValue, 0xFF800000u)]
        [InlineData(double.Epsilon, 0x00000000u)]
        [InlineData(-double.Epsilon, 0x80000000u)]
        [InlineData(0.3333333333333333d, 0x3EAAAAABu)]
        [InlineData(-0.3333333333333333d, 0xBEAAAAABu)]
        [InlineData(1e-40d, 0x000116C2u)]
        [InlineData(-1e-40d, 0x800116C2u)]
        public void Double_at_32_bits_preserves_float_conversion_semantics(double value, uint expectedBits)
        {
            foreach (var order in new[] { ByteOrder.LITTLE_ENDIAN, ByteOrder.BIG_ENDIAN })
            {
                // Expected bits are fixed independently of the double-to-float cast under test.
                var wire = new byte[4];
                for (var i = 0; i < wire.Length; i++)
                {
                    var shift = order == ByteOrder.LITTLE_ENDIAN ? i * 8 : (3 - i) * 8;
                    wire[i] = (byte)(expectedBits >> shift);
                }
                var wb = new WriteBuffer();
                wb.PushByteOrder(order);
                wb.WriteDouble("", 32, value);
                Assert.Equal(wire, wb.GetBytes());
                Assert.Equal(32, wb.GetPos());

                var rb = new ReadBuffer(wire);
                rb.PushByteOrder(order);
                var expected = (double)BitConverter.Int32BitsToSingle(unchecked((int)expectedBits));
                Assert.Equal(BitConverter.DoubleToInt64Bits(expected),
                    BitConverter.DoubleToInt64Bits(rb.ReadDouble("", 32)));
                Assert.Equal(32, rb.GetPos());
            }
        }

        [Theory]
        [InlineData(ByteOrder.LITTLE_ENDIAN, "4523C17F")]
        [InlineData(ByteOrder.BIG_ENDIAN, "7FC12345")]
        public void Double_at_32_bits_converts_nan_without_requiring_payload_preservation(ByteOrder order, string hex)
        {
            var rb = new ReadBuffer(Convert.FromHexString(hex));
            rb.PushByteOrder(order);
            Assert.True(double.IsNaN(rb.ReadDouble("", 32)));
            Assert.Equal(32, rb.GetPos());

            var wb = new WriteBuffer();
            wb.PushByteOrder(order);
            wb.WriteDouble("", 32, double.NaN);
            Assert.Equal(32, wb.GetPos());
            var wire = wb.GetBytes();
            if (order == ByteOrder.LITTLE_ENDIAN)
            {
                Array.Reverse(wire);
            }
            var bits = ((uint)wire[0] << 24) | ((uint)wire[1] << 16) | ((uint)wire[2] << 8) | wire[3];
            Assert.Equal(0x7F800000u, bits & 0x7F800000u);
            Assert.NotEqual(0u, bits & 0x007FFFFFu);
        }

        [Fact]
        public void Floating_point_byte_order_scopes_restore_the_default()
        {
            var wb = new WriteBuffer();
            wb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            wb.WriteFloat("", 32, 1.5f);
            wb.PushByteOrder(ByteOrder.BIG_ENDIAN);
            wb.WriteDouble("", 64, 1.5d);
            wb.PopByteOrder();
            wb.WriteDouble("", 64, 1.5d);
            wb.PopByteOrder();
            wb.WriteFloat("", 32, 1.5f);
            var wire = Convert.FromHexString("0000C03F3FF8000000000000000000000000F83F3FC00000");
            Assert.Equal(wire, wb.GetBytes());

            var rb = new ReadBuffer(wire);
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);
            Assert.Equal(1.5f, rb.ReadFloat("", 32));
            rb.PushByteOrder(ByteOrder.BIG_ENDIAN);
            Assert.Equal(1.5d, rb.ReadDouble("", 64));
            rb.PopByteOrder();
            Assert.Equal(1.5d, rb.ReadDouble("", 64));
            rb.PopByteOrder();
            Assert.Equal(1.5f, rb.ReadFloat("", 32));
            Assert.Equal(192, rb.GetPos());
        }

        [Theory]
        [InlineData(ByteOrder.LITTLE_ENDIAN)]
        [InlineData(ByteOrder.BIG_ENDIAN)]
        public void Truncated_floating_point_reads_fail_without_consuming_data(ByteOrder order)
        {
            var rb32 = new ReadBuffer(new byte[3]);
            rb32.PushByteOrder(order);
            Assert.Throws<ParseException>(() => rb32.ReadFloat("", 32));
            Assert.Throws<ParseException>(() => rb32.ReadDouble("", 32));
            Assert.Equal(0, rb32.GetPos());
            var rb64 = new ReadBuffer(new byte[7]);
            rb64.PushByteOrder(order);
            Assert.Throws<ParseException>(() => rb64.ReadDouble("", 64));
            Assert.Equal(0, rb64.GetPos());
        }

        [Fact]
        public void Little_endian_knx_float_remains_unsupported_without_consuming_data()
        {
            var rb = new ReadBuffer(new byte[] { 0x41, 0xB0, 0x00, 0x00 });
            rb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Throws<NotImplementedException>(() => rb.ReadFloat("", 16));
            Assert.Equal(0, rb.GetPos());
        }

        [Fact]
        public void Little_endian_knx_float_write_remains_unsupported_without_emitting_data()
        {
            var wb = new WriteBuffer();
            wb.PushByteOrder(ByteOrder.LITTLE_ENDIAN);

            Assert.Throws<NotImplementedException>(() => wb.WriteFloat("", 16, 1.0f));
            Assert.Equal(0, wb.GetPos());
        }

        [Fact]
        public void A_window_reads_the_selected_bytes_without_crossing_its_end()
        {
            var rb = new ReadBuffer(new byte[] { 0xAA, 0x12, 0x34, 0xBB }, 1, 2);

            Assert.Equal(2, rb.GetTotalBytes());
            Assert.Equal(0, rb.GetPos());
            Assert.Equal((byte)0x12, rb.PeekByte(0));
            Assert.Equal((ushort)0x1234, rb.ReadUshort("", 16));
            Assert.Equal(16, rb.GetPos());
            Assert.False(rb.HasMore(1));
            Assert.Throws<ParseException>(() => rb.ReadByte("", 8));

            rb.Reset();
            Assert.Equal((byte)0x12, rb.ReadByte("", 8));
        }
    }
}
