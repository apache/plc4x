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
using System.Text;

namespace org.apache.plc4net.spi.generation
{

    public class ReadBuffer
    {
        private readonly byte[] _data;
        private readonly BitReader _reader;
        private readonly int _startBit;
        private readonly int _endBit;
        private readonly Stack<ByteOrder> _byteOrder = new Stack<ByteOrder>(new[] { ByteOrder.BIG_ENDIAN });

        public ReadBuffer(byte[] data) : this(data, 0, data?.Length ?? throw new ArgumentNullException(nameof(data)))
        {
        }

        /// <summary>
        /// Reads a byte-aligned window of <paramref name="data"/> without copying it.
        /// Positions reported by this buffer are relative to the window, and no read can
        /// cross its end. This lets stream codecs validate a frame inside a larger receive
        /// buffer without allocating a temporary array for that frame.
        /// </summary>
        public ReadBuffer(byte[] data, int offset, int length)
        {
            if (data == null)
            {
                throw new ArgumentNullException(nameof(data));
            }
            if (offset < 0 || length < 0 || offset > data.Length - length)
            {
                throw new ArgumentOutOfRangeException(
                    nameof(length), "The buffer window must be wholly contained in the data array.");
            }

            _data = data;
            _reader = new BitReader(data);
            _startBit = checked(offset * 8);
            _endBit = checked((offset + length) * 8);
            _reader.Position = _startBit;
        }

        public void Reset()
        {
            _reader.Position = _startBit;
        }

        /// <summary>
        /// Scopes <see cref="ByteOrder.LITTLE_ENDIAN"/> (or back to
        /// <see cref="ByteOrder.BIG_ENDIAN"/>) to the type whose generated
        /// <c>StaticParse</c> declares it. Must be paired with
        /// <see cref="PopByteOrder"/>, normally via <c>try</c> / <c>finally</c>
        /// so an early return (a type-switch case) still pops it.
        /// </summary>
        public void PushByteOrder(ByteOrder order) => _byteOrder.Push(order);

        public void PopByteOrder() => _byteOrder.Pop();

        public int GetPos()
        {
            return _reader.Position - _startBit;
        }

        /// <summary>
        /// Fails the read of an array element by element when the element just read did not
        /// move the position (in bits, see <see cref="GetPos"/>) past <paramref name="positionBefore"/>.
        /// An array whose end is a position is read until the position gets there, and an element
        /// made only of optional fields can be read without reading a byte: it would be read again
        /// and again while the list grows.
        /// </summary>
        public void EnsureAdvanced(int positionBefore, string arrayName, int item)
        {
            if (GetPos() <= positionBefore)
            {
                throw new ParseException(
                    $"reading item {item} of {arrayName} did not advance the read position");
            }
        }

        public byte[] GetBytes()
        {
            return _data;
        }

        public int GetTotalBytes()
        {
            return (_endBit - _startBit) / 8;
        }

        public bool HasMore(int bitLength)
        {
            // A negative bit length is nonsensical and should not silently return true
            // just because the comparison below would hold for any non-negative remaining.
            if (bitLength < 0)
            {
                return false;
            }
            // Inclusive: a buffer with exactly bitLength bits left can still serve
            // a read of that size.
            return bitLength <= _endBit - _reader.Position;
        }

        public byte PeekByte(int offset)
        {
            EnsureReadable((offset + 1) * 8);
            return _data[(_reader.Position / 8) + offset];
        }

        public bool ReadBit(String logicalName)
        {
            EnsureReadable(1);
            return _reader.ReadBool();
        }

        public byte ReadByte(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 8))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (byte)_reader.ReadBits(bitLength);
        }

        public ushort ReadUshort(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 16))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (ushort)ByteOrderSupport.Swap(_reader.ReadBits(bitLength), bitLength, _byteOrder.Peek());
        }

        public uint ReadUint(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 32))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (uint)ByteOrderSupport.Swap(_reader.ReadBits(bitLength), bitLength, _byteOrder.Peek());
        }

        public ulong ReadUlong(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 64))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            // The previous implementation read (bitLength - 32) bits and then a
            // further bitLength bits, consuming 2*bitLength-32 bits instead of
            // bitLength, so it never round-tripped against WriteBuffer.WriteUlong.
            EnsureReadable(bitLength);
            return ByteOrderSupport.Swap(_reader.ReadBits(bitLength), bitLength, _byteOrder.Peek());
        }

        public sbyte ReadSbyte(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 8))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (sbyte)_reader.ReadSignedBits(bitLength);
        }

        public short ReadShort(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 16))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (short)ReadSignedRaw(bitLength);
        }

        public int ReadInt(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 32))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            EnsureReadable(bitLength);
            return (int)ReadSignedRaw(bitLength);
        }

        public long ReadLong(String logicalName, int bitLength)
        {
            if ((bitLength < 0) || (bitLength > 64))
            {
                throw new ArgumentOutOfRangeException(nameof(bitLength));
            }
            // Same over-read as ReadUlong had.
            EnsureReadable(bitLength);
            return ReadSignedRaw(bitLength);
        }

        /// <summary>
        /// The big-endian path is exactly the previous implementation
        /// (<c>BitReader.ReadSignedBits</c>), untouched. The little-endian path
        /// cannot use it directly - it sign-extends before the byte order is
        /// known to be wrong - so it reads the raw bit pattern, byte-swaps it,
        /// and sign-extends the swapped pattern itself.
        /// </summary>
        private long ReadSignedRaw(int bitLength)
        {
            var order = _byteOrder.Peek();
            if (order == ByteOrder.LITTLE_ENDIAN && bitLength > 8 && bitLength % 8 == 0)
            {
                var swapped = ByteOrderSupport.Swap(_reader.ReadBits(bitLength), bitLength, order);
                return ByteOrderSupport.SignExtend(swapped, bitLength);
            }
            return _reader.ReadSignedBits(bitLength);
        }

        public float ReadFloat(String logicalName, int bitLength)
        {
            if (bitLength == 32)
            {
                // Apply wire byte order before reinterpreting the IEEE-754 bits.
                return BitConverter.Int32BitsToSingle(unchecked((int)ReadUint(logicalName, 32)));
            }
            // KNX DPT 9.x: a 16 bit fixed-point form, not IEEE-754 half precision.
            if (bitLength == 16)
            {
                if (_byteOrder.Peek() == ByteOrder.LITTLE_ENDIAN)
                {
                    throw new NotImplementedException("Little-endian KNX floating point is not supported");
                }
                EnsureReadable(16);
                var sign = _reader.ReadBool();
                var exp = (int)_reader.ReadBits(4);
                var mantissa = (int)_reader.ReadBits(11);
                if (sign)
                {
                    // Negative values are stored as a two's complement mantissa.
                    mantissa -= 2048;
                }
                return (float)(0.01 * mantissa * Math.Pow(2, exp));
            }
            throw new NotImplementedException("This encoding is currently not supported");
        }

        public double ReadDouble(String logicalName, int bitLength)
        {
            if (bitLength == 32)
            {
                // Was BitConverter.ToDouble over a 4 byte array, which always threw.
                return ReadFloat(logicalName, 32);
            }
            if (bitLength == 64)
            {
                return BitConverter.Int64BitsToDouble(unchecked((long)ReadUlong(logicalName, 64)));
            }
            throw new NotImplementedException("This encoding is currently not supported");
        }

        public string ReadString(String logicalName, int bitLength, Encoding encoding)
        {
            if (encoding == null)
            {
                throw new ArgumentNullException(nameof(encoding));
            }
            if (bitLength < 0 || bitLength % 8 != 0)
            {
                throw new ArgumentOutOfRangeException(
                    nameof(bitLength), bitLength, "String lengths must be a whole number of bytes.");
            }

            EnsureReadable(bitLength);
            var raw = _reader.ReadBytes(bitLength / 8);
            // PLC strings are commonly padded to a fixed field width with NULs.
            return encoding.GetString(raw).TrimEnd('\0');
        }

        public byte[] ReadByteArray(String logicalName, int bitLength)
        {
            if (bitLength < 0 || bitLength % 8 != 0)
            {
                throw new ArgumentOutOfRangeException(
                    nameof(bitLength), bitLength, "Byte arrays must be a whole number of bytes.");
            }
            EnsureReadable(bitLength);
            return _reader.ReadBytes(bitLength / 8);
        }

        /// <summary>
        /// Reads a byte array whose size, in bytes, the message gives (an mspec <c>byte</c> array with a
        /// <c>count</c> or <c>length</c>). A size that is negative or larger than what is left of the
        /// buffer fails with a <see cref="ParseException"/> naming the array, before anything is read or
        /// allocated.
        /// </summary>
        public byte[] ReadByteArrayOfLength(string logicalName, long byteLength)
        {
            CheckByteLength(logicalName, byteLength);
            return _reader.ReadBytes((int) byteLength);
        }

        /// <summary>
        /// Returns the position (in bits, see <see cref="GetPos"/>) at which an array whose size, in
        /// bytes, the message gives (an mspec array with a <c>length</c>) ends. A size that is negative
        /// or larger than what is left of the buffer fails with a <see cref="ParseException"/> naming
        /// the array, before its first element is read.
        /// </summary>
        public int GetEndPosOfLength(string arrayName, long byteLength)
        {
            CheckByteLength(arrayName, byteLength);
            return GetPos() + (int) byteLength * 8;
        }

        /// <summary>
        /// Returns the number of elements of an array whose count the message gives (an mspec array
        /// with a <c>count</c>). Every element takes at least <paramref name="minElementBits"/> bits, and
        /// at least one: a count that is negative, or names more elements than the bits left in the
        /// buffer can hold, fails with a <see cref="ParseException"/> naming the array, before its first
        /// element is read.
        /// </summary>
        public int GetCount(string arrayName, long count, int minElementBits)
        {
            if (count < 0)
            {
                throw new ParseException($"the count of {arrayName} is negative: {count}");
            }
            var bitsPerElement = Math.Max(1, minElementBits);
            var bitsLeft = (long) _endBit - _reader.Position;
            if (count > bitsLeft / bitsPerElement)
            {
                throw new ParseException(
                    $"the count of {arrayName} is {count}, but only {bitsLeft} bits are left for elements of at least {bitsPerElement} bits");
            }
            return (int) count;
        }

        /// <summary>
        /// Reads a string whose length, in bits, the message gives (an mspec <c>vstring</c>). A length
        /// that is negative, not a whole number of bytes, or larger than what is left of the buffer fails
        /// with a <see cref="ParseException"/> naming the field, before anything is read.
        /// </summary>
        public string ReadStringOfLength(string logicalName, long bitLength, Encoding encoding)
        {
            if (bitLength < 0)
            {
                throw new ParseException($"the length of {logicalName} is negative: {bitLength} bits");
            }
            if (bitLength % 8 != 0)
            {
                throw new ParseException($"the length of {logicalName} is {bitLength} bits, not a whole number of bytes");
            }
            var bitsLeft = (long) _endBit - _reader.Position;
            if (bitLength > bitsLeft)
            {
                throw new ParseException(
                    $"the length of {logicalName} is {bitLength} bits, but only {bitsLeft} bits are left");
            }
            return ReadString(logicalName, (int) bitLength, encoding);
        }

        private void CheckByteLength(string name, long byteLength)
        {
            var bytesLeft = (_endBit - _reader.Position) / 8;
            if (byteLength < 0)
            {
                throw new ParseException($"the length of {name} is negative: {byteLength} bytes");
            }
            if (byteLength > bytesLeft)
            {
                throw new ParseException(
                    $"the length of {name} is {byteLength} bytes, but only {bytesLeft} bytes are left");
            }
        }

        private void EnsureReadable(int bitLength)
        {
            if (bitLength < 0 || bitLength > _endBit - _reader.Position)
            {
                throw new ParseException("Not enough data in the read buffer.");
            }
        }

    }
}
