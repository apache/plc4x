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
using org.apache.plc4net.exceptions;

// What the options code generated from a protocol's options specification
// (protocols/<protocol>/src/main/resources/protocols/<protocol>/<protocol>.options) needs at runtime: the reader
// of the connection-string options, the value parsers and the declarations. The parsers accept what plc4go's
// spi/options accepts, with the same messages, so a value means the same in both languages.
namespace org.apache.plc4net.spi.drivers.options
{
    /// <summary>
    /// One connection option as the specification declares it. The generated code carries one per option of a
    /// driver, including the ones plc4net does not read, so tests can compare what a driver reads with what is
    /// declared.
    /// </summary>
    /// <param name="Name">The option as it is written in a connection string.</param>
    /// <param name="Type">The type keyword of the specification: boolean, int, long, double, duration, string, file or enum.</param>
    /// <param name="Default">The default as the specification writes it, null when there is none.</param>
    /// <param name="Required">The connection string must set the option.</param>
    /// <param name="Secret">The value must not be logged.</param>
    /// <param name="NotHere">The reason plc4net does not read the option; null when it does.</param>
    public sealed record OptionDeclaration(
        string Name, string Type, string? Default = null, bool Required = false, bool Secret = false,
        string? NotHere = null);

    /// <summary>One transport of a driver as the specification declares it, including the ones plc4net lacks.</summary>
    /// <param name="Code">The transport code of a connection string.</param>
    /// <param name="Port">The port used when the connection string names none.</param>
    /// <param name="NotHere">The reason plc4net does not have the transport; null when it does.</param>
    public sealed record TransportDeclaration(string Code, int? Port = null, string? NotHere = null);

    /// <summary>
    /// Reads connection-string options and remembers which ones were asked for.
    /// </summary>
    public sealed class OptionReader
    {
        private readonly IReadOnlyDictionary<string, string> _parameters;
        private readonly ConnectionString? _connectionString;
        private readonly HashSet<string> _read = new(StringComparer.Ordinal);

        public OptionReader(IReadOnlyDictionary<string, string> parameters)
        {
            _parameters = parameters ?? throw new ArgumentNullException(nameof(parameters));
        }

        /// <summary>
        /// Reads the options of a connection string and records what was read in it too, so the driver can
        /// report the options nothing read.
        /// </summary>
        public OptionReader(ConnectionString connectionString)
            : this((connectionString ?? throw new ArgumentNullException(nameof(connectionString))).Parameters)
        {
            _connectionString = connectionString;
        }

        /// <summary>
        /// The value of an option, or null when it was not supplied or is empty, as in plc4go. Asking marks the
        /// option as read, whether or not it was supplied.
        /// </summary>
        public string? Get(string name)
        {
            _read.Add(name);
            _connectionString?.MarkRead(name);
            return _parameters.TryGetValue(name, out var value) && value.Length > 0 ? value : null;
        }

        /// <summary>The names that were asked for.</summary>
        public IReadOnlyCollection<string> Read => _read.ToList();
    }

    /// <summary>The value parsers of the generated options code.</summary>
    public static class OptionParsers
    {
        private static readonly Regex Unsigned = new(@"\A[0-9]+\z", RegexOptions.CultureInvariant);
        private static readonly Regex Signed = new(@"\A[+-]?[0-9]+\z", RegexOptions.CultureInvariant);
        private static readonly Regex Decimal = new(@"\A-?[0-9]+(\.[0-9]+)?\z", RegexOptions.CultureInvariant);

        /// <summary>A whole number from <paramref name="minimum"/> to <paramref name="maximum"/>, without a sign.</summary>
        public static long ParseUnsigned(string name, string value, long minimum, long maximum)
        {
            if (Unsigned.IsMatch(value)
                && long.TryParse(value, NumberStyles.None, CultureInfo.InvariantCulture, out var parsed)
                && parsed >= minimum && parsed <= maximum)
            {
                return parsed;
            }
            throw new PlcConnectionException($"{name} must be a whole number from {minimum} to {maximum}. Was {value}");
        }

        /// <summary>A whole number from <paramref name="minimum"/> to <paramref name="maximum"/>.</summary>
        public static long ParseSigned(string name, string value, long minimum, long maximum)
        {
            if (Signed.IsMatch(value)
                && long.TryParse(value, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out var parsed)
                && parsed >= minimum && parsed <= maximum)
            {
                return parsed;
            }
            throw new PlcConnectionException($"{name} must be a whole number from {minimum} to {maximum}. Was {value}");
        }

        /// <summary>
        /// true or false, in any case, and nothing else: plc4j reads a boolean option with Boolean.parseBoolean,
        /// so a "1" or a "yes" that switched an option on here would leave it off there.
        /// </summary>
        public static bool ParseBoolean(string name, string value)
        {
            if (value.Equals("true", StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
            if (value.Equals("false", StringComparison.OrdinalIgnoreCase))
            {
                return false;
            }
            throw new PlcConnectionException($"{name} must be true or false. Was {value}");
        }

        /// <summary>A decimal number with an optional fraction; no exponent, no NaN, no infinity.</summary>
        public static double ParseDouble(string name, string value)
        {
            if (Decimal.IsMatch(value)
                && double.TryParse(value, NumberStyles.AllowLeadingSign | NumberStyles.AllowDecimalPoint,
                    CultureInfo.InvariantCulture, out var parsed)
                // Too large for a double: Go's strconv.ParseFloat refuses it, .NET would give infinity.
                && double.IsFinite(parsed))
            {
                return parsed;
            }
            throw new PlcConnectionException($"{name} must be a decimal number. Was {value}");
        }

        /// <summary>One of the values in any case, returned as the specification writes it.</summary>
        public static string ParseChoice(string name, string value, params string[] values)
        {
            foreach (var candidate in values)
            {
                if (candidate.Equals(value, StringComparison.OrdinalIgnoreCase))
                {
                    return candidate;
                }
            }
            throw new PlcConnectionException($"{name} must be one of {string.Join(", ", values)}. Was {value}");
        }

        /// <summary>Exactly one of the values, in the same case, as plc4j's Enum.valueOf takes it.</summary>
        public static string ParseEnum(string name, string value, params string[] values)
        {
            if (values.Contains(value, StringComparer.Ordinal))
            {
                return value;
            }
            throw new PlcConnectionException($"{name} must be one of {string.Join(", ", values)}. Was {value}");
        }
    }
}
