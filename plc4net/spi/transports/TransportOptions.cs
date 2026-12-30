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
using System.Text.RegularExpressions;

namespace org.apache.plc4net.spi.transports
{
    /// <summary>
    /// Reads a transport's own connection-string options.
    /// </summary>
    /// <remarks>
    /// A transport option is written with the code of the transport in use as its prefix
    /// (<c>tcp.connect-timeout-ms</c>, <c>serial.baud-rate</c>), as plc4j (<c>ConfigurationFactory</c>
    /// with the transport code as prefix) and plc4go (<c>spi/transports/*</c>) name them. The unprefixed
    /// spelling is not read: neither of them reads it. A value that is set but not valid is an error that
    /// names the option, as in plc4go, an empty one included; only a text option (an address, a file)
    /// reads an empty value as not set.
    /// </remarks>
    public static class TransportOptions
    {
        private static readonly Regex WholeNumber = new(@"\A-?[0-9]+\z", RegexOptions.CultureInvariant);

        /// <summary>The name of a transport's option as a connection string writes it.</summary>
        public static string Name(string transportCode, string option) => transportCode + "." + option;

        /// <summary>The value of a transport option, or null when it is absent or empty.</summary>
        public static string? Get(IReadOnlyDictionary<string, string> parameters, string transportCode, string option)
        {
            return parameters.TryGetValue(Name(transportCode, option), out var value) && value.Length > 0
                ? value
                : null;
        }

        /// <summary>
        /// The value of a transport option as the connection string gives it, empty included, or null when it is
        /// absent. plc4go's transports parse a present option's value as it is, so an empty number, boolean or
        /// choice is refused there and here.
        /// </summary>
        public static string? GetPresent(IReadOnlyDictionary<string, string> parameters, string transportCode, string option)
        {
            return parameters.TryGetValue(Name(transportCode, option), out var value) ? value : null;
        }

        /// <summary>A whole number from <paramref name="minimum"/> to <paramref name="maximum"/>.</summary>
        public static int GetInt(IReadOnlyDictionary<string, string> parameters, string transportCode,
            string option, int fallback, int minimum = int.MinValue, int maximum = int.MaxValue)
        {
            var raw = GetPresent(parameters, transportCode, option);
            if (raw == null)
            {
                return fallback;
            }
            if (WholeNumber.IsMatch(raw)
                && int.TryParse(raw, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out var value)
                && value >= minimum && value <= maximum)
            {
                return value;
            }
            throw Invalid(Name(transportCode, option), raw, $"must be a whole number from {minimum} to {maximum}");
        }

        /// <summary>true or false, in any case.</summary>
        public static bool GetBool(IReadOnlyDictionary<string, string> parameters, string transportCode,
            string option, bool fallback)
        {
            var raw = GetPresent(parameters, transportCode, option);
            if (raw == null)
            {
                return fallback;
            }
            if (raw.Equals("true", StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
            if (raw.Equals("false", StringComparison.OrdinalIgnoreCase))
            {
                return false;
            }
            throw Invalid(Name(transportCode, option), raw, "must be true or false");
        }

        /// <summary>The error for a value an option does not accept, worded as plc4go words it.</summary>
        public static TransportException Invalid(string name, string value, string requirement)
            => new($"error parsing option \"{name}\": invalid value \"{value}\" ({requirement})");
    }
}
