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
using System.Text.RegularExpressions;
using org.apache.plc4net.drivers.s7.readwrite.model;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.model;

namespace org.apache.plc4net.drivers.s7
{
    /// <summary>
    /// An S7 tag: an address in a Siemens S7 PLC.
    /// </summary>
    /// <remarks>
    /// <para>
    /// The syntax is the one plc4j uses, so the same address names the same variable from either
    /// language. The data type is part of the address:
    /// </para>
    /// <list type="bullet">
    /// <item><c>%DB{block}.DB{X|B|W|D}{byte}[.{bit}]:{TYPE}</c> - a data block, for example
    /// <c>%DB1.DBW10:INT</c> or <c>%DB1.DBX0.0:BOOL</c>.</item>
    /// <item><c>%DB{block}:{byte}[.{bit}]:{TYPE}</c> - the short form of the same.</item>
    /// <item><c>%DB{block}:{byte}:STRING({length})</c> - a fixed-length string in a data block.</item>
    /// <item><c>%{I|Q|M}[X|B|W|D]{byte}[.{bit}]:{TYPE}</c> - inputs, outputs and flags, for example
    /// <c>%M0.0:BOOL</c> or <c>%QW4:WORD</c>.</item>
    /// <item><c>%DB1.DBW10[2..4]:INT</c> - a one-dimensional numeric range; its
    /// offset resolves to byte 14 and its three values form a list.</item>
    /// </list>
    /// <para>
    /// A <c>BOOL</c> carries its bit; no other type does. The size letter is optional, and when
    /// it is there it has to be the one the type goes by: <c>W</c> for an <c>INT</c>, <c>D</c> for
    /// a <c>REAL</c>.
    /// </para>
    /// <para>
    /// Timers and local data are not supported here yet; they are rejected rather
    /// than read as something else. STRING and WSTRING are supported only in data blocks.
    /// </para>
    /// </remarks>
    public sealed class S7Tag : IPlcTag
    {
        /// <summary>The data types accepted by the public S7 tag parser.</summary>
        public static readonly IReadOnlyList<TransportSize> SupportedTypes = new[]
        {
            TransportSize.BOOL,
            TransportSize.BYTE,
            TransportSize.SINT,
            TransportSize.USINT,
            TransportSize.WORD,
            TransportSize.INT,
            TransportSize.UINT,
            TransportSize.DWORD,
            TransportSize.DINT,
            TransportSize.UDINT,
            TransportSize.LWORD,
            TransportSize.LINT,
            TransportSize.ULINT,
            TransportSize.REAL,
            TransportSize.LREAL,
            TransportSize.CHAR,
            TransportSize.WCHAR,
            TransportSize.S5TIME,
            TransportSize.TIME,
            TransportSize.LTIME,
            TransportSize.DATE,
            TransportSize.TIME_OF_DAY,
            TransportSize.TOD,
            TransportSize.LTIME_OF_DAY,
            TransportSize.LTOD,
            TransportSize.DT,
            TransportSize.DATE_AND_LTIME,
            TransportSize.LDT,
            TransportSize.DTL,
        };

        /// <summary>The highest data block number: it travels in 16 bits.</summary>
        public const int MaxDataBlock = ushort.MaxValue;

        /// <summary>The highest byte offset: the byte address of an S7-ANY item is 16 bits wide.</summary>
        public const int MaxByteOffset = ushort.MaxValue;

        // [0-9], not \d: in .NET \d matches every Unicode decimal digit, so a non-ASCII number would
        // pass the pattern and then blow up int.Parse instead of failing here as an invalid tag.
        private const string Tail =
            @"(?<byte>[0-9]{1,7})(\.(?<bit>[0-7]))?(?<array>\[[^\]]*\])?:(?<type>(S5)?[A-Za-z_]+)(\((?<stringLength>[0-9]{1,5})\))?$";

        private static readonly Regex DataBlockPattern = new Regex(
            @"^%DB(?<db>[0-9]{1,5})\.DB(?<size>[XBWD]?)" + Tail,
            RegexOptions.CultureInvariant | RegexOptions.IgnoreCase);

        private static readonly Regex DataBlockShortPattern = new Regex(
            @"^%DB(?<db>[0-9]{1,5}):" + Tail,
            RegexOptions.CultureInvariant | RegexOptions.IgnoreCase);

        private static readonly Regex AreaPattern = new Regex(
            @"^%(?<area>[A-Za-z])(?<size>[XBWD]?)" + Tail,
            RegexOptions.CultureInvariant | RegexOptions.IgnoreCase);

        public S7Tag(MemoryArea area, int dbNumber, int byteOffset, byte bitOffset, TransportSize dataType)
            : this(area, dbNumber, byteOffset, bitOffset, dataType, null)
        {
        }

        public S7Tag(
            MemoryArea area,
            int dbNumber,
            int byteOffset,
            byte bitOffset,
            TransportSize dataType,
            int? stringLength)
            : this(area, dbNumber, byteOffset, bitOffset, dataType, stringLength, 1, false)
        {
        }

        public S7Tag(
            MemoryArea area, int dbNumber, int byteOffset, byte bitOffset,
            TransportSize dataType, int? stringLength, ushort quantity, bool explicitRange)
            : this(area, dbNumber, byteOffset, bitOffset, dataType, stringLength, quantity, explicitRange, false)
        {
        }

        /// <summary>Creates a numbered S7 counter tag in the counter area or a data block.</summary>
        public static S7Tag ForCounter(MemoryArea area, int dbNumber, int counterNumber,
            ushort quantity = 1)
        {
            if (area != MemoryArea.COUNTERS && area != MemoryArea.DATA_BLOCKS)
                throw new PlcInvalidFieldException("An S7 counter belongs to the counter area or a data block.");
            return new S7Tag(area, dbNumber, counterNumber, 0,
                TransportSize.COUNTER, null, quantity, quantity > 1, true);
        }

        private S7Tag(
            MemoryArea area, int dbNumber, int byteOffset, byte bitOffset,
            TransportSize dataType, int? stringLength, ushort quantity, bool explicitRange, bool isCounter)
        {
            if (quantity == 0)
                throw new PlcInvalidFieldException("An S7 array must contain at least one element.");
            if (area != MemoryArea.DATA_BLOCKS && area != MemoryArea.INPUTS
                && area != MemoryArea.OUTPUTS && area != MemoryArea.FLAGS_MARKERS
                && area != MemoryArea.DIRECT_PERIPHERAL_ACCESS
                && !(isCounter && area == MemoryArea.COUNTERS))
            {
                throw new PlcInvalidFieldException(
                    $"The memory area {area} is not supported yet; supported: data blocks, inputs, outputs, flags, direct peripheral access and counters (for COUNTER tags).");
            }
            if (!isCounter && !SupportedTypes.Contains(dataType) && dataType != TransportSize.STRING
                && dataType != TransportSize.WSTRING)
            {
                throw new PlcInvalidFieldException(UnsupportedType(dataType.ToString()));
            }
            if (dataType == TransportSize.STRING || dataType == TransportSize.WSTRING)
            {
                if (area != MemoryArea.DATA_BLOCKS)
                {
                    throw new PlcInvalidFieldException("S7 STRING and WSTRING tags are supported only in data blocks.");
                }
                var maximumLength = dataType == TransportSize.WSTRING ? 16382 : 254;
                if (stringLength.HasValue && (stringLength.Value < 1 || stringLength.Value > maximumLength))
                {
                    throw new PlcInvalidFieldException(
                        $"An S7 {dataType} length must be between 1 and {maximumLength} characters.");
                }
                if (!stringLength.HasValue && (quantity != 1 || explicitRange))
                    throw new PlcInvalidFieldException("A variable-length S7 string cannot have an array selection.");
                if (bitOffset != 0)
                {
                    throw new PlcInvalidFieldException("An S7 STRING or WSTRING cannot have a bit offset.");
                }
                var sizeInBytes = (stringLength.GetValueOrDefault() + 2) *
                    (dataType == TransportSize.WSTRING ? 2 : 1) * quantity;
                if (byteOffset > MaxByteOffset - (sizeInBytes - 1))
                {
                    throw new PlcInvalidFieldException(
                        "The S7 STRING or WSTRING extends past the highest byte offset the address can carry.");
                }
            }
            else if (stringLength.HasValue)
            {
                throw new PlcInvalidFieldException("A string length can be specified only for an S7 STRING or WSTRING tag.");
            }
            if (dbNumber < 0 || dbNumber > MaxDataBlock)
            {
                throw new PlcInvalidFieldException(
                    $"The S7 data block number must be between 0 and {MaxDataBlock}, but was {dbNumber}.");
            }
            if (area != MemoryArea.DATA_BLOCKS && dbNumber != 0)
            {
                throw new PlcInvalidFieldException(
                    $"The S7 memory area {area} must use data block number 0, but was {dbNumber}.");
            }
            var highestOffset = isCounter ? MaxByteOffset * 8L + 7 : MaxByteOffset;
            if (byteOffset < 0 || byteOffset > highestOffset)
            {
                throw new PlcInvalidFieldException(
                    $"The S7 address offset must be between 0 and {highestOffset}, but was {byteOffset}.");
            }
            if (isCounter && (dataType != TransportSize.COUNTER || stringLength.HasValue || bitOffset != 0))
                throw new PlcInvalidFieldException("An S7 COUNTER uses a numbered address without a bit or string length.");
            if (isCounter && (long)byteOffset + quantity - 1 > highestOffset)
                throw new PlcInvalidFieldException("The S7 counter array extends past the addressable range.");
            if (!isCounter && (quantity != 1 || explicitRange) &&
                (long)byteOffset + (dataType == TransportSize.BOOL
                    ? ((long)bitOffset + quantity + 7) / 8
                    : (long)quantity * dataType.GetSizeInBytes()) > MaxByteOffset + 1L)
                throw new PlcInvalidFieldException("The S7 array extends past the addressable byte range.");
            if (!isCounter && quantity == 1 && !explicitRange && !stringLength.HasValue &&
                dataType != TransportSize.STRING && dataType != TransportSize.WSTRING &&
                (long)byteOffset + dataType.GetSizeInBytes() > MaxByteOffset + 1L)
                throw new PlcInvalidFieldException("The S7 value extends past the addressable byte range.");
            if (bitOffset > 7 || (!isCounter && dataType != TransportSize.BOOL && bitOffset != 0))
            {
                throw new PlcInvalidFieldException(
                    "The S7 bit offset must be 0 to 7, and only a BOOL has one that is not 0.");
            }

            Area = area;
            DbNumber = dbNumber;
            ByteOffset = isCounter ? byteOffset / 8 : byteOffset;
            BitOffset = isCounter ? (byte)(byteOffset % 8) : bitOffset;
            DataType = dataType;
            IsCounter = isCounter;
            StringLength = stringLength;
            Quantity = quantity;
            ExplicitRange = explicitRange || quantity > 1;
        }

        public MemoryArea Area { get; }

        /// <summary>The data block number; 0 for inputs, outputs and flags.</summary>
        public int DbNumber { get; }

        public int ByteOffset { get; }

        /// <summary>The bit within the byte; 0 unless the tag is a <c>BOOL</c>.</summary>
        public byte BitOffset { get; }

        public TransportSize DataType { get; }

        public bool IsCounter { get; }

        internal S7Tag CounterSlice(int offset, int count)
        {
            if (!IsCounter)
                throw new InvalidOperationException("Only a counter tag can be sliced as counters.");
            return new S7Tag(Area, DbNumber, (ByteOffset << 3) + BitOffset + offset,
                0, TransportSize.COUNTER, null, checked((ushort)count), true, true);
        }

        /// <summary>The declared maximum character count for a fixed-length STRING; null otherwise.</summary>
        public int? StringLength { get; }

        public bool IsVariableString =>
            !StringLength.HasValue && (DataType == TransportSize.STRING || DataType == TransportSize.WSTRING);

        public ushort Quantity { get; }

        public bool ExplicitRange { get; }

        /// <summary>The bytes the value takes on the wire, including a string's length header.</summary>
        public int SizeInBytes => StringLength.HasValue
            ? (StringLength.Value + 2) * (DataType == TransportSize.WSTRING ? 2 : 1) * Quantity
            : IsCounter ? 2 * Quantity
            : IsVariableString ? (DataType == TransportSize.WSTRING ? 4 : 2)
            : DataType == TransportSize.BOOL && ExplicitRange
                ? (BitOffset + Quantity + 7) / 8
                : DataType.GetSizeInBytes() * Quantity;

        /// <summary>
        /// Parses a tag address such as <c>%DB1.DBW10:INT</c> or <c>%M0.0:BOOL</c>.
        /// </summary>
        /// <exception cref="PlcInvalidFieldException">The address is not a supported S7 tag address.</exception>
        public static S7Tag Parse(string tagAddress)
        {
            if (string.IsNullOrWhiteSpace(tagAddress))
            {
                throw new PlcInvalidFieldException("The S7 tag address must not be empty.");
            }

            var address = tagAddress.Trim();

            var match = DataBlockPattern.Match(address);
            if (match.Success)
            {
                return FromMatch(match, MemoryArea.DATA_BLOCKS, int.Parse(
                    match.Groups["db"].Value, CultureInfo.InvariantCulture));
            }

            match = DataBlockShortPattern.Match(address);
            if (match.Success)
            {
                return FromMatch(match, MemoryArea.DATA_BLOCKS, int.Parse(
                    match.Groups["db"].Value, CultureInfo.InvariantCulture));
            }

            match = AreaPattern.Match(address);
            if (match.Success)
            {
                return FromMatch(match, AreaOf(match.Groups["area"].Value), 0);
            }

            throw new PlcInvalidFieldException(
                $"'{tagAddress}' is not a supported S7 tag address. Expected " +
                "%DB{block}.DB{X|B|W|D}{byte}[.{bit}]:{TYPE}, %DB{block}:{byte}[.{bit}]:{TYPE} or " +
                "%{I|Q|M|D}[X|B|W|D]{byte}[.{bit}]:{TYPE}, for example %DB1.DBW10:INT or %M0.0:BOOL; " +
                "a data-block string uses %DB{block}:{byte}:STRING[(length)] or :WSTRING[(length)]. The other memory areas " +
                "are not supported yet.");
        }

        private static S7Tag FromMatch(Match match, MemoryArea area, int dbNumber)
        {
            var dataType = TypeOf(match.Groups["type"].Value);
            var byteOffset = int.Parse(match.Groups["byte"].Value, CultureInfo.InvariantCulture);
            int? stringLength = null;
            if (match.Groups["stringLength"].Success)
            {
                if (dataType != TransportSize.STRING && dataType != TransportSize.WSTRING)
                    throw new PlcInvalidFieldException($"'{match.Value}': a length is supported only for STRING or WSTRING.");
                stringLength = int.Parse(match.Groups["stringLength"].Value, CultureInfo.InvariantCulture);
            }
            byte bitOffset = 0;
            if (dataType == TransportSize.COUNTER &&
                string.Equals(match.Groups["type"].Value, "COUNTER", StringComparison.OrdinalIgnoreCase) &&
                match.Groups["bit"].Success)
                throw new PlcInvalidFieldException($"'{match.Value}': a counter number cannot have a bit offset.");
            if (match.Groups["bit"].Success)
                bitOffset = byte.Parse(match.Groups["bit"].Value, CultureInfo.InvariantCulture);
            else if (dataType == TransportSize.BOOL)
                throw new PlcInvalidFieldException($"'{match.Value}': a BOOL needs a bit offset, as in %M0.0:BOOL.");
            ushort quantity = 1;
            var explicitRange = false;
            if (match.Groups["array"].Success)
            {
                if ((dataType == TransportSize.STRING || dataType == TransportSize.WSTRING) && !stringLength.HasValue)
                    throw new PlcInvalidFieldException($"'{match.Value}': a variable-length string cannot have an array selection.");
                var selection = Regex.Match(match.Groups["array"].Value,
                    @"^\[(?<start>[0-9]+)(\.\.(?<end>[0-9]+))?\]$", RegexOptions.CultureInvariant);
                if (!selection.Success ||
                    !int.TryParse(selection.Groups["start"].Value, NumberStyles.None,
                        CultureInfo.InvariantCulture, out var start))
                    throw new PlcInvalidFieldException($"'{match.Value}': invalid array selection.");
                explicitRange = selection.Groups["end"].Success;
                var end = start;
                if (explicitRange &&
                    !int.TryParse(selection.Groups["end"].Value, NumberStyles.None,
                        CultureInfo.InvariantCulture, out end))
                    throw new PlcInvalidFieldException($"'{match.Value}': invalid array selection.");
                if (end < start || (long)end - start + 1 > ushort.MaxValue)
                    throw new PlcInvalidFieldException($"'{match.Value}': array selection is not supported for this type or range.");
                quantity = checked((ushort)((long)end - start + 1));
                var firstBit = (long)bitOffset + start;
                var elementSize = stringLength.HasValue
                    ? (stringLength.Value + 2) * (dataType == TransportSize.WSTRING ? 2 : 1)
                    : dataType.GetSizeInBytes();
                var isCounter = dataType == TransportSize.COUNTER &&
                    string.Equals(match.Groups["type"].Value, "COUNTER", StringComparison.OrdinalIgnoreCase);
                var resolved = (long)byteOffset + (isCounter ? start : dataType == TransportSize.BOOL
                    ? firstBit / 8
                    : (long)start * elementSize);
                if (resolved > (isCounter ? MaxByteOffset * 8L + 7 : MaxByteOffset))
                    throw new PlcInvalidFieldException($"'{match.Value}': array selection exceeds the addressable byte range.");
                byteOffset = (int)resolved;
                if (dataType == TransportSize.BOOL)
                    bitOffset = (byte)(firstBit % 8);
            }
            var size = match.Groups["size"];
            if (size.Success && size.Length > 0
                && char.ToUpperInvariant(size.Value[0]) != (char)dataType.GetShortName())
            {
                throw new PlcInvalidFieldException(
                    $"'{match.Value}': the size letter '{size.Value}' does not go with the data type {dataType}, " +
                    $"which is '{(char)dataType.GetShortName()}'.");
            }

            var counter = string.Equals(match.Groups["type"].Value, "COUNTER", StringComparison.OrdinalIgnoreCase);
            return new S7Tag(area, dbNumber, byteOffset, bitOffset, dataType,
                stringLength, quantity, explicitRange, counter);
        }

        private static MemoryArea AreaOf(string letter)
        {
            switch (letter.ToUpperInvariant())
            {
                case "I":
                    return MemoryArea.INPUTS;
                case "Q":
                    return MemoryArea.OUTPUTS;
                case "M":
                    return MemoryArea.FLAGS_MARKERS;
                case "D":
                    return MemoryArea.DIRECT_PERIPHERAL_ACCESS;
                case "C":
                    return MemoryArea.COUNTERS;
                default:
                    throw new PlcInvalidFieldException(
                        $"The memory area '{letter}' is not supported yet; supported: DB, I, Q, M, D and C (counters).");
            }
        }

        private static TransportSize TypeOf(string name)
        {
            // PLC4J accepts this legacy name for a BYTE array; the wire type is BYTE.
            if (string.Equals(name, "RAW_BYTE_ARRAY", StringComparison.OrdinalIgnoreCase))
                return TransportSize.BYTE;
            // The generated C# enum assigns COUNTER and DATE_AND_TIME the same
            // numeric value. DT has the DATE_AND_TIME wire layout without that collision.
            if (string.Equals(name, "DATE_AND_TIME", StringComparison.OrdinalIgnoreCase))
                return TransportSize.DT;
            if (string.Equals(name, "COUNTER", StringComparison.OrdinalIgnoreCase))
                return TransportSize.COUNTER;
            // Enum.TryParse would also accept a number; only the names are data types.
            foreach (var candidate in Enum.GetNames(typeof(TransportSize)))
            {
                if (string.Equals(candidate, name, StringComparison.OrdinalIgnoreCase))
                {
                    var type = (TransportSize)Enum.Parse(typeof(TransportSize), candidate);
                    if (!SupportedTypes.Contains(type) && type != TransportSize.STRING
                        && type != TransportSize.WSTRING)
                    {
                        throw new PlcInvalidFieldException(UnsupportedType(candidate));
                    }
                    return type;
                }
            }
            throw new PlcInvalidFieldException($"Unknown S7 data type '{name}'.");
        }

        private static string UnsupportedType(string name)
            => $"The data type {name} is not supported yet; supported: " +
               string.Join(", ", SupportedTypes) + ".";

        /// <summary>The address in the form plc4j gives it back, which parses to the same tag.</summary>
        public override string ToString()
        {
            var bit = DataType == TransportSize.BOOL ? $".{BitOffset}" : string.Empty;
            var typeName = IsCounter ? "COUNTER" : DataType.ToString();
            var type = StringLength.HasValue ? $"{typeName}({StringLength})" : typeName;
            var selection = ExplicitRange ? $"[0..{Quantity - 1}]" : string.Empty;
            var offset = IsCounter ? (ByteOffset << 3) | BitOffset : ByteOffset;
            switch (Area)
            {
                case MemoryArea.DATA_BLOCKS:
                    return $"%DB{DbNumber}.DB{offset}{bit}{selection}:{type}";
                case MemoryArea.COUNTERS:
                    return $"%C{offset}{selection}:{type}";
                case MemoryArea.INPUTS:
                    return $"%I{ByteOffset}{bit}{selection}:{type}";
                case MemoryArea.OUTPUTS:
                    return $"%Q{ByteOffset}{bit}{selection}:{type}";
                case MemoryArea.DIRECT_PERIPHERAL_ACCESS:
                    return $"%D{ByteOffset}{bit}{selection}:{type}";
                default:
                    return $"%M{ByteOffset}{bit}{selection}:{type}";
            }
        }
    }
}
