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
using System.Net;
using System.Text.RegularExpressions;
using org.apache.plc4net.exceptions;

namespace org.apache.plc4net.spi.drivers
{
    /// <summary>
    /// A parsed PLC4X connection string:
    /// <c>{protocol-code}(:{transport-code})?://{transport-config}(?{parameter-string})?</c>
    /// </summary>
    /// <remarks>
    /// The grammar is kept identical to the Java SPI3 <c>DriverBase.URI_PATTERN</c> so the
    /// same connection string addresses the same device from either language. Examples:
    /// <c>s7://192.168.0.1</c>, <c>s7:cotp://10.0.0.5:102?cotp.remote-rack=0&amp;cotp.remote-slot=1</c>,
    /// <c>modbus-tcp://10.0.0.9:502?default-unit-identifier=1</c>.
    /// </remarks>
    public sealed class ConnectionString
    {
        private static readonly Regex UriPattern = new Regex(
            @"^(?<protocolCode>[a-z0-9\-]*)(:(?<transportCode>[a-z0-9\-]*))?://(?<transportConfig>[^?]*)(\?(?<paramString>.*))?$",
            RegexOptions.Compiled);

        // Masks the value of any query parameter whose name looks like it carries a
        // credential, so connection strings can be logged safely.
        private static readonly Regex SecretParamPattern = new Regex(
            @"([?&][^=&]*(?:password|passwd|secret|token)[^=&]*=)[^&]*",
            RegexOptions.Compiled | RegexOptions.IgnoreCase);

        // The names a driver asked for, so the ones nobody read can be reported (DriverBase). Shared with
        // every OptionReader made from this connection string.
        private readonly HashSet<string> _read = new(StringComparer.Ordinal);

        private ConnectionString(
            string protocolCode,
            string? transportCode,
            string transportConfig,
            string paramString,
            IReadOnlyDictionary<string, string> parameters,
            IReadOnlyCollection<string> repeatedParameters)
        {
            ProtocolCode = protocolCode;
            TransportCode = transportCode;
            TransportConfig = transportConfig;
            ParamString = paramString;
            Parameters = parameters;
            RepeatedParameters = repeatedParameters;
        }

        /// <summary>e.g. "s7", "modbus-tcp".</summary>
        public string ProtocolCode { get; }

        /// <summary>e.g. "tcp", "cotp". Null when the string relies on the driver's default.</summary>
        public string? TransportCode { get; }

        /// <summary>The address the transport consumes, e.g. "192.168.0.1:102".</summary>
        public string TransportConfig { get; }

        /// <summary>The raw query string, without the leading '?'. Empty when absent.</summary>
        public string ParamString { get; }

        /// <summary>
        /// Query parameters, parsed. Names are matched exactly, in their case, and a name given more than once
        /// keeps its first value, as in plc4go (<c>url.Values.Get</c>) and plc4j (<c>ConfigurationFactory</c>).
        /// A bare name (<c>?verbose</c>) has the empty value, which every reader takes as "not set".
        /// </summary>
        public IReadOnlyDictionary<string, string> Parameters { get; }

        /// <summary>The names the connection string gives more than once, in the order they first appear.</summary>
        public IReadOnlyCollection<string> RepeatedParameters { get; }

        /// <summary>
        /// Marks an option as read by the driver, whether or not the connection string sets it, so it is not
        /// reported as unknown. <see cref="GetParameter"/> and an <c>OptionReader</c> do this themselves.
        /// </summary>
        public void MarkRead(string name)
        {
            lock (_read)
            {
                _read.Add(name);
            }
        }

        /// <summary>The names a driver asked for so far.</summary>
        public IReadOnlyCollection<string> ReadParameters
        {
            get
            {
                lock (_read)
                {
                    return _read.ToArray();
                }
            }
        }

        public static ConnectionString Parse(string? connectionString)
        {
            if (string.IsNullOrWhiteSpace(connectionString))
            {
                throw new PlcConnectionException("Connection string must not be empty.");
            }

            var match = UriPattern.Match(connectionString);
            if (!match.Success)
            {
                throw new PlcConnectionException(
                    "Connection string doesn't match the format " +
                    "'{protocol-code}(:{transport-code})?://{transport-config}(?{parameter-string})?'");
            }

            var protocolCode = match.Groups["protocolCode"].Value;
            if (string.IsNullOrEmpty(protocolCode))
            {
                throw new PlcConnectionException("Connection string is missing the protocol code.");
            }

            var transportGroup = match.Groups["transportCode"];
            var transportCode = transportGroup.Success && transportGroup.Value.Length > 0
                ? transportGroup.Value
                : null;

            var paramString = match.Groups["paramString"].Success
                ? match.Groups["paramString"].Value
                : string.Empty;

            var (parameters, repeated) = ParseParameters(paramString);
            return new ConnectionString(
                protocolCode,
                transportCode,
                match.Groups["transportConfig"].Value,
                paramString,
                parameters,
                repeated);
        }

        // The rules of plc4go's url.ParseQuery and url.Values.Get, which plc4j's ConfigurationFactory shares:
        // a name matches only in its own case, a bare name ("?verbose") has the empty value, and of a repeated
        // name the first value counts.
        private static (IReadOnlyDictionary<string, string>, IReadOnlyCollection<string>) ParseParameters(
            string paramString)
        {
            var result = new Dictionary<string, string>(StringComparer.Ordinal);
            var repeated = new List<string>();
            if (string.IsNullOrEmpty(paramString))
            {
                return (result, repeated);
            }

            foreach (var pair in paramString.Split('&'))
            {
                if (pair.Length == 0)
                {
                    continue;
                }
                var separator = pair.IndexOf('=');
                var key = Decode(separator < 0 ? pair : pair.Substring(0, separator));
                var value = separator < 0 ? string.Empty : Decode(pair.Substring(separator + 1));
                if (!result.TryAdd(key, value) && !repeated.Contains(key))
                {
                    repeated.Add(key);
                }
            }
            return (result, repeated);
        }

        /// <summary>
        /// Decodes one parameter name or value.
        /// </summary>
        /// <remarks>
        /// Java decodes parameter values with <c>URLDecoder.decode(value, UTF_8)</c>, which
        /// is the application/x-www-form-urlencoded decoder: it turns '+' into a space as
        /// well as resolving %XX escapes. <c>Uri.UnescapeDataString</c> resolves the escapes
        /// but leaves '+' alone, so "?name=a+b" would mean different things in each
        /// language. <c>WebUtility.UrlDecode</c> is the .NET equivalent of Java's decoder.
        /// </remarks>
        private static string Decode(string raw)
        {
            return WebUtility.UrlDecode(raw);
        }

        /// <summary>
        /// Looks up a parameter, returning <paramref name="defaultValue"/> when it is absent or empty (plc4go's
        /// drivers take an empty value as not set). Marks the name as read.
        /// </summary>
        public string? GetParameter(string name, string? defaultValue = null)
        {
            MarkRead(name);
            return Parameters.TryGetValue(name, out var value) && value.Length > 0 ? value : defaultValue;
        }

        public int GetIntParameter(string name, int defaultValue)
        {
            var raw = GetParameter(name);
            // Invariant culture: a connection string means the same thing regardless of
            // the machine's locale, matching Java's Integer.parseInt.
            return int.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out var value)
                ? value
                : defaultValue;
        }

        public bool GetBoolParameter(string name, bool defaultValue)
        {
            var raw = GetParameter(name);
            if (string.IsNullOrEmpty(raw))
                return defaultValue;
            // Accept .NET bool literals + numeric and on/off forms for
            // compatibility with common connection-string conventions.
            if (raw == "1" || raw.Equals("on", StringComparison.OrdinalIgnoreCase)
                || raw.Equals("yes", StringComparison.OrdinalIgnoreCase))
                return true;
            if (raw == "0" || raw.Equals("off", StringComparison.OrdinalIgnoreCase)
                || raw.Equals("no", StringComparison.OrdinalIgnoreCase))
                return false;
            return bool.TryParse(raw, out var value) ? value : defaultValue;
        }

        /// <summary>
        /// Replaces credential-bearing parameter values with '***' so a connection string
        /// can be written to a log.
        /// </summary>
        public static string? RedactSecrets(string? connectionString)
        {
            if (connectionString == null)
            {
                return null;
            }
            return SecretParamPattern.Replace(connectionString, "$1***");
        }

        public override string ToString()
        {
            var transport = TransportCode == null ? string.Empty : ":" + TransportCode;
            var parameters = ParamString.Length == 0 ? string.Empty : "?" + ParamString;
            // The argument is an interpolated string, so RedactSecrets cannot
            // return null here; the coalesce only satisfies its nullable return.
            return RedactSecrets($"{ProtocolCode}{transport}://{TransportConfig}{parameters}") ?? string.Empty;
        }
    }
}