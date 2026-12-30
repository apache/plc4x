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
using Microsoft.Extensions.Logging;
using org.apache.plc4net.spi.transports;

namespace org.apache.plc4net.spi.drivers
{
    /// <summary>
    /// Reports the connection-string options that nothing read: the driver did not ask for them and the
    /// transport in use does not declare them.
    /// </summary>
    /// <remarks>
    /// A port of plc4go's <c>OptionReader.ReportUnknown</c> (plc4j: <c>UnknownParameterReporter</c>): one warning
    /// per option, never an error, so a stray option does not break a connection that works. An option another
    /// registered transport declares is reported as belonging to that transport; an option given more than once
    /// that was read is reported as not unique, since only its first value counts.
    /// </remarks>
    public static class UnknownOptionReporter
    {
        public static void Report(ILogger logger, ConnectionString connectionString, string protocolCode,
            ITransport activeTransport, IEnumerable<ITransport> transports)
        {
            ArgumentNullException.ThrowIfNull(logger);
            ArgumentNullException.ThrowIfNull(connectionString);
            ArgumentNullException.ThrowIfNull(activeTransport);
            var activeOptions = new HashSet<string>(activeTransport.OptionNames, StringComparer.Ordinal);
            var read = new HashSet<string>(connectionString.ReadParameters, StringComparer.Ordinal);
            var others = transports
                .Where(transport => !string.Equals(transport.TransportCode, activeTransport.TransportCode,
                    StringComparison.OrdinalIgnoreCase))
                .ToList();

            foreach (var name in connectionString.RepeatedParameters)
            {
                if (read.Contains(name) || activeOptions.Contains(name))
                {
                    logger.LogWarning("Option {Option} must be unique; the first value is used", name);
                }
            }

            var unknown = new List<string>();
            var misdirected = new List<(string Option, string Transport)>();
            foreach (var name in connectionString.Parameters.Keys)
            {
                if (read.Contains(name) || activeOptions.Contains(name))
                {
                    continue;
                }
                var owner = others.FirstOrDefault(transport => transport.OptionNames.Contains(name));
                if (owner != null)
                {
                    misdirected.Add((name, owner.TransportCode));
                }
                else
                {
                    unknown.Add(name);
                }
            }

            var candidates = read.Concat(activeOptions).ToList();
            foreach (var name in unknown.OrderBy(name => name, StringComparer.Ordinal))
            {
                var suggestion = SuggestionFor(name, candidates);
                if (suggestion == null)
                {
                    logger.LogWarning(
                        "Connection string option {Option} is not known to driver {Driver} and is ignored",
                        name, protocolCode);
                }
                else
                {
                    logger.LogWarning(
                        "Connection string option {Option} is not known to driver {Driver} and is ignored; did you mean {DidYouMean}?",
                        name, protocolCode, suggestion);
                }
            }
            foreach (var (name, transport) in misdirected.OrderBy(entry => entry.Option, StringComparer.Ordinal))
            {
                logger.LogWarning(
                    "Connection string option {Option} of driver {Driver} belongs to transport {OptionTransport}, which this connection does not use ({ActiveTransport}), and is ignored",
                    name, protocolCode, transport, activeTransport.TransportCode);
            }
        }

        /// <summary>
        /// The option the unknown one was most likely meant to be, or null: plc4go's suggestionFor, roughly one
        /// edit per four characters, among what the driver read and what the transport in use declares.
        /// </summary>
        internal static string? SuggestionFor(string unknown, IEnumerable<string> candidates)
        {
            var budget = Math.Clamp(unknown.Length / 4, 1, 3);
            string? best = null;
            var bestDistance = budget + 1;
            foreach (var candidate in candidates)
            {
                var distance = EditDistance(unknown, candidate);
                if (distance > budget)
                {
                    continue;
                }
                if (distance < bestDistance
                    || (distance == bestDistance && string.CompareOrdinal(candidate, best) < 0))
                {
                    best = candidate;
                    bestDistance = distance;
                }
            }
            return best;
        }

        private static int EditDistance(string left, string right)
        {
            var previous = new int[right.Length + 1];
            var current = new int[right.Length + 1];
            for (var j = 0; j <= right.Length; j++)
            {
                previous[j] = j;
            }
            for (var i = 1; i <= left.Length; i++)
            {
                current[0] = i;
                for (var j = 1; j <= right.Length; j++)
                {
                    var substitution = previous[j - 1] + (left[i - 1] == right[j - 1] ? 0 : 1);
                    current[j] = Math.Min(substitution, Math.Min(previous[j] + 1, current[j - 1] + 1));
                }
                (previous, current) = (current, previous);
            }
            return previous[right.Length];
        }
    }
}
