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
using System.Text;

namespace org.apache.plc4net.tools.codegen.options
{
    /// <summary>
    /// The connection options of one protocol, as its <c>&lt;protocol&gt;.options</c> file declares them
    /// (format: <c>website/asciidoc/modules/developers/pages/code-gen/protocol/options.adoc</c>). The .NET
    /// counterpart of <c>OptionsSpec</c> in <c>code-generation/protocol-base-mspec</c>; the Java one is the
    /// reference, and the tests compare both on the same files.
    /// </summary>
    public sealed record OptionsSpec(
        string SourceName, IReadOnlyList<string> Languages, IReadOnlyList<OptionsDriver> Drivers, string Sha256)
    {
        /// <summary>The languages a deviation can name.</summary>
        public static readonly IReadOnlyList<string> KnownLanguages =
            new[] { "plc4j", "plc4go", "plc4c", "plc4net", "plc4py" };

        public OptionsDriver? Driver(string code) => Drivers.FirstOrDefault(driver => driver.Code == code);

        /// <summary>The drivers a language has, in file order.</summary>
        public IReadOnlyList<OptionsDriver> DriversIn(string language) =>
            Drivers.Where(driver => driver.IsIn(language)).ToList();
    }

    /// <summary>One <c>[options ...]</c> block: the options of one protocol code.</summary>
    public sealed record OptionsDriver(
        string Code, string? DefaultTransport, IReadOnlyList<OptionSpec> Options,
        IReadOnlyList<TransportSpec> Transports, IReadOnlyList<Deviation> Deviations)
    {
        public bool IsIn(string language) => Deviation.IsIn(Deviations, language);

        public string? NotInReason(string language) => Deviation.NotInReason(Deviations, language);

        /// <summary>
        /// The transport a language uses when the connection string names none: its own
        /// (<c>[in &lt;language&gt; default-transport &lt;code&gt; ...]</c>, kept as that deviation's
        /// <c>DefaultValue</c>), else the shared one; <c>null</c> if there is none.
        /// </summary>
        public string? DefaultTransportIn(string language) => Deviations.FirstOrDefault(deviation =>
            deviation.Kind == DeviationKind.In && deviation.Languages.Contains(language))?.DefaultValue ?? DefaultTransport;

        public IReadOnlyList<OptionSpec> OptionsIn(string language) =>
            Options.Where(option => option.IsIn(language)).ToList();

        public IReadOnlyList<TransportSpec> TransportsIn(string language) =>
            Transports.Where(transport => transport.IsIn(language)).ToList();

        public string CamelName => OptionsNames.UpperCamel(Code);
    }

    public enum OptionType
    {
        Boolean, Int, Long, Double, String, File, Duration, Enum
    }

    public static class OptionTypes
    {
        public static OptionType? Of(string keyword) => keyword switch
        {
            "boolean" => OptionType.Boolean,
            "int" => OptionType.Int,
            "long" => OptionType.Long,
            "double" => OptionType.Double,
            "string" => OptionType.String,
            "file" => OptionType.File,
            "duration" => OptionType.Duration,
            "enum" => OptionType.Enum,
            _ => null
        };

        public static string Keyword(this OptionType type) => type.ToString().ToLowerInvariant();

        public static bool IsInteger(this OptionType type) =>
            type is OptionType.Int or OptionType.Long or OptionType.Duration;

        public static long Minimum(this OptionType type) => type == OptionType.Long ? long.MinValue : int.MinValue;

        public static long Maximum(this OptionType type) => type == OptionType.Long ? long.MaxValue : int.MaxValue;
    }

    public sealed record OptionRange(long? Min, long? Max);

    /// <summary>One option.</summary>
    public sealed record OptionSpec(
        string Name, OptionType Type, string? EnumName, IReadOnlyList<string> Values, string? DefaultValue,
        bool Required, bool Secret, string? Since, OptionRange? Range, IReadOnlyList<string> Doc,
        IReadOnlyList<Deviation> Deviations)
    {
        public string DocText => string.Join("\n", Doc);

        public bool IsIn(string language) => Deviation.IsIn(Deviations, language);

        public string? NotInReason(string language) => Deviation.NotInReason(Deviations, language);

        public Deviation? DeviationIn(string language) => Deviations.FirstOrDefault(deviation =>
            deviation.Kind == DeviationKind.In && deviation.Languages.Contains(language));

        public string? DefaultValueIn(string language) => DeviationIn(language)?.DefaultValue ?? DefaultValue;

        public IReadOnlyList<string> ValuesIn(string language)
        {
            var values = DeviationIn(language)?.Values;
            return values is { Count: > 0 } ? values : Values;
        }

        /// <summary>The field name of the generated Java and Go code: lower camel, a duration without its -ms.</summary>
        public string Identifier
        {
            get
            {
                var name = Type == OptionType.Duration && Name.EndsWith("-ms", StringComparison.Ordinal)
                    ? Name[..^3]
                    : Name;
                var upper = OptionsNames.UpperCamel(name);
                return char.ToLowerInvariant(upper[0]) + upper[1..];
            }
        }

        public string UpperIdentifier => OptionsNames.UpperCamel(Identifier);

        public long Minimum => Range?.Min ?? Type.Minimum();

        public long Maximum => Range?.Max ?? Type.Maximum();
    }

    public enum DeviationKind
    {
        NotIn, Only, In
    }

    public sealed record Deviation(
        DeviationKind Kind, IReadOnlyList<string> Languages, IReadOnlyList<string> Values, string? DefaultValue,
        string Reason)
    {
        public static bool IsIn(IReadOnlyList<Deviation> deviations, string language) =>
            NotInReason(deviations, language) == null;

        public static string? NotInReason(IReadOnlyList<Deviation> deviations, string language)
        {
            foreach (var deviation in deviations)
            {
                if (deviation.Kind == DeviationKind.NotIn && deviation.Languages.Contains(language))
                {
                    return deviation.Reason;
                }
                if (deviation.Kind == DeviationKind.Only && !deviation.Languages.Contains(language))
                {
                    return deviation.Reason;
                }
            }
            return null;
        }
    }

    public sealed record TransportSpec(string Code, int? Port, IReadOnlyList<Deviation> Deviations)
    {
        public bool IsIn(string language) => Deviation.IsIn(Deviations, language);

        public string? NotInReason(string language) => Deviation.NotInReason(Deviations, language);
    }

    public static class OptionsNames
    {
        public static string UpperCamel(string text)
        {
            var result = new StringBuilder();
            var upper = true;
            foreach (var character in text)
            {
                if (character is '-' or '.' or '_')
                {
                    upper = true;
                    continue;
                }
                result.Append(upper ? char.ToUpperInvariant(character) : character);
                upper = false;
            }
            return result.ToString();
        }
    }
}
