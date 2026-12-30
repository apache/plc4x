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
using System.IO;
using System.Linq;
using System.Text;

namespace org.apache.plc4net.tools.codegen.options
{
    /// <summary>
    /// Generates the C# options code of one protocol from its options specification: per driver plc4net has, a
    /// record with one property per option plc4net reads, its parser, and the declarations of every option and
    /// transport (including those plc4net lacks, with the reason), so a test can compare a driver with the
    /// specification. The counterpart of the Go and Python generators in <c>code-generation/language</c>; the
    /// runtime it uses is <c>plc4net/spi/drivers/options</c>.
    /// </summary>
    public sealed class CSharpOptionsGenerator
    {
        public const string Language = "plc4net";

        // Members every generated record has, which an option's property must not hide.
        private static readonly HashSet<string> ReservedMembers = new(StringComparer.Ordinal)
        {
            "Parse", "Declarations", "Transports", "DefaultTransport", "DefaultPorts", "ToString", "Equals",
            "GetHashCode", "GetType", "EqualityContract", "PrintMembers", "Deconstruct", "Clone", "MemberwiseClone",
            "Finalize",
            // Types the generated code names without a namespace: a property of that name would hide them.
            "ArgumentNullException", "TimeSpan", "PlcConnectionException", "OptionReader", "OptionParsers",
            "OptionDeclaration", "TransportDeclaration"
        };

        private readonly OptionsSpec _spec;
        private readonly string _namespace;
        private readonly string _sourceFileName;

        public CSharpOptionsGenerator(OptionsSpec spec, string ns)
        {
            _spec = spec;
            _namespace = ns;
            _sourceFileName = Path.GetFileName(spec.SourceName);
        }

        /// <summary>The C# source, ending with one LF.</summary>
        public string Generate()
        {
            Check();
            var code = new StringBuilder();
            code.Append(LicenseHeader)
                .Append("// Code generated from ").Append(_sourceFileName).Append(" by plc4net-code-gen. DO NOT EDIT.\n\n")
                .Append("using System;\n")
                .Append("using System.Collections.Generic;\n")
                .Append("using org.apache.plc4net.exceptions;\n")
                .Append("using org.apache.plc4net.spi.drivers.options;\n\n")
                .Append("namespace ").Append(_namespace).Append("\n{\n");
            WriteSpecification(code);
            foreach (var (name, values) in Enums())
            {
                WriteEnum(code, name, values);
            }
            foreach (var driver in _spec.DriversIn(Language))
            {
                WriteDriver(code, driver);
            }
            code.Append("}\n");
            return code.ToString();
        }

        /// <summary>The name of the class that carries what belongs to the whole file.</summary>
        public string SpecificationClassName =>
            OptionsNames.UpperCamel(Path.GetFileNameWithoutExtension(_sourceFileName)) + "OptionsSpecification";

        private void Check()
        {
            var problems = new List<string>();
            if (!_spec.Languages.Contains(Language))
            {
                problems.Add($"'{Language}' is not in its 'languages', so nothing in it says how {Language} behaves");
            }
            var enumTypes = Enums().SelectMany(entry => new[] { entry.Name, entry.Name + "Names" }).ToHashSet();
            var typeNames = new Dictionary<string, string>();
            foreach (var name in enumTypes.Append(SpecificationClassName))
            {
                typeNames[name] = "an enum or the specification class";
            }
            foreach (var driver in _spec.DriversIn(Language))
            {
                var className = driver.CamelName + "Options";
                if (typeNames.TryGetValue(className, out var owner))
                {
                    problems.Add($"driver '{driver.Code}' would get the class name '{className}', which {owner} already has");
                }
                typeNames[className] = $"driver '{driver.Code}'";
                foreach (var option in driver.OptionsIn(Language))
                {
                    var property = option.UpperIdentifier;
                    // A property may share the name of its own enum type (C# resolves that), not of another type.
                    var ownEnum = option.Type == OptionType.Enum && (property == option.EnumName);
                    if (ReservedMembers.Contains(property) || property == className
                        || (enumTypes.Contains(property) && !ownEnum))
                    {
                        problems.Add($"option '{option.Name}' of '{driver.Code}' would get the name '{property}', "
                            + "which the generated C# record already uses");
                    }
                }
            }
            foreach (var (name, values) in Enums())
            {
                var members = values.Select(EnumMember).ToList();
                var clash = members.GroupBy(member => member).FirstOrDefault(group => group.Count() > 1);
                if (clash != null)
                {
                    problems.Add($"two values of enum '{name}' would get the C# name '{clash.Key}'");
                }
            }
            if (problems.Count > 0)
            {
                throw new InvalidOperationException(
                    $"{_sourceFileName} cannot be generated for C#:\n  " + string.Join("\n  ", problems));
            }
        }

        // ------------------------------------------------------------------------------------------------------
        // The whole file
        // ------------------------------------------------------------------------------------------------------

        private void WriteSpecification(StringBuilder code)
        {
            code.Append("    /// <summary>What ").Append(_sourceFileName).Append(" declares beyond the options of one driver.</summary>\n")
                .Append("    public static class ").Append(SpecificationClassName).Append("\n    {\n")
                .Append("        /// <summary>The SHA-256 of ").Append(_sourceFileName)
                .Append(" (UTF-8, LF line breaks) this code was generated from.</summary>\n")
                .Append("        public const string Sha256 = ").Append(Quote(_spec.Sha256)).Append(";\n\n")
                .Append("        /// <summary>The drivers of the specification plc4net does not have, with the reason.</summary>\n")
                .Append("        public static readonly IReadOnlyDictionary<string, string> DriversNotHere = new Dictionary<string, string>\n")
                .Append("        {\n");
            foreach (var driver in _spec.Drivers.Where(driver => !driver.IsIn(Language)))
            {
                code.Append("            [").Append(Quote(driver.Code)).Append("] = ")
                    .Append(Quote(driver.NotInReason(Language)!)).Append(",\n");
            }
            code.Append("        };\n    }\n\n");
        }

        /// <summary>The enum types of the options plc4net reads, in file order, with the values plc4net has.</summary>
        private IReadOnlyList<(string Name, IReadOnlyList<string> Values)> Enums()
        {
            var enums = new List<(string Name, IReadOnlyList<string> Values)>();
            foreach (var driver in _spec.DriversIn(Language))
            {
                foreach (var option in driver.OptionsIn(Language).Where(option => option.Type == OptionType.Enum))
                {
                    var values = option.ValuesIn(Language);
                    var known = enums.FindIndex(entry => entry.Name == option.EnumName);
                    if (known < 0)
                    {
                        enums.Add((option.EnumName!, values));
                    }
                    else if (!enums[known].Values.SequenceEqual(values))
                    {
                        throw new InvalidOperationException(
                            $"{_sourceFileName}: enum '{option.EnumName}' has different values in different options");
                    }
                }
            }
            return enums;
        }

        private static void WriteEnum(StringBuilder code, string name, IReadOnlyList<string> values)
        {
            code.Append("    /// <summary>A value of an option of type enum ").Append(name).Append(".</summary>\n")
                .Append("    public enum ").Append(name).Append("\n    {\n");
            foreach (var value in values)
            {
                code.Append("        /// <summary><c>").Append(Xml(value)).Append("</c></summary>\n")
                    .Append("        ").Append(EnumMember(value)).Append(",\n");
            }
            code.Append("    }\n\n")
                .Append("    /// <summary>The names of the values of ").Append(name).Append(" in a connection string.</summary>\n")
                .Append("    public static class ").Append(name).Append("Names\n    {\n")
                .Append("        /// <summary>The values as the specification writes them, in its order.</summary>\n")
                .Append("        public static readonly IReadOnlyList<string> All = new[] { ")
                .Append(string.Join(", ", values.Select(Quote))).Append(" };\n\n")
                .Append("        /// <summary>The value as a connection string writes it.</summary>\n")
                .Append("        public static string Name(this ").Append(name).Append(" value) => value switch\n        {\n");
            foreach (var value in values)
            {
                code.Append("            ").Append(name).Append('.').Append(EnumMember(value)).Append(" => ")
                    .Append(Quote(value)).Append(",\n");
            }
            code.Append("            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)\n        };\n\n")
                .Append("        /// <summary>The value a connection string names, exactly as the specification writes it.</summary>\n")
                .Append("        public static ").Append(name).Append(" Parse(string option, string value) => ")
                .Append("OptionParsers.ParseEnum(option, value, ").Append(string.Join(", ", values.Select(Quote)))
                .Append(") switch\n        {\n");
            foreach (var value in values)
            {
                code.Append("            ").Append(Quote(value)).Append(" => ").Append(name).Append('.')
                    .Append(EnumMember(value)).Append(",\n");
            }
            code.Append("            _ => throw new ArgumentOutOfRangeException(nameof(value), value, null)\n        };\n")
                .Append("    }\n\n");
        }

        // ------------------------------------------------------------------------------------------------------
        // One driver
        // ------------------------------------------------------------------------------------------------------

        private void WriteDriver(StringBuilder code, OptionsDriver driver)
        {
            var className = driver.CamelName + "Options";
            var options = driver.OptionsIn(Language);
            code.Append("    /// <summary>The connection options of ").Append(driver.Code).Append(".</summary>\n")
                .Append("    public sealed record ").Append(className).Append("\n    {\n");
            foreach (var option in options)
            {
                WriteComment(code, "        ", option);
                code.Append("        public ").Append(PropertyType(option)).Append(' ').Append(option.UpperIdentifier)
                    .Append(" { get; init; }");
                var initializer = DefaultLiteral(option);
                if (initializer != null)
                {
                    code.Append(" = ").Append(initializer).Append(';');
                }
                code.Append("\n\n");
            }

            // Parse
            code.Append("        /// <summary>Reads the options of ").Append(driver.Code)
                .Append(" through the reader, which records what was read.</summary>\n")
                .Append("        /// <exception cref=\"PlcConnectionException\">A value the option does not accept, or a required option that is missing.</exception>\n")
                .Append("        public static ").Append(className).Append(" Parse(OptionReader reader)\n        {\n")
                .Append("            ArgumentNullException.ThrowIfNull(reader);\n")
                .Append("            var result = new ").Append(className).Append("();\n");
            if (options.Count > 0)
            {
                code.Append("            string? value;\n");
            }
            foreach (var option in options)
            {
                code.Append("            value = reader.Get(").Append(Quote(option.Name)).Append(");\n")
                    .Append("            if (value != null)\n            {\n")
                    .Append("                result = result with { ").Append(option.UpperIdentifier).Append(" = ")
                    .Append(ParseExpression(option)).Append(" };\n            }\n");
                if (option.Required)
                {
                    code.Append("            else\n            {\n")
                        .Append("                throw new PlcConnectionException(").Append(Quote(option.Name + " is required"))
                        .Append(");\n            }\n");
                }
            }
            code.Append("            return result;\n        }\n\n");

            // ToString
            code.Append("        /// <summary>The options for a log line; a secret one is shown as &lt;redacted&gt;, whatever its value.</summary>\n")
                .Append("        public override string ToString() =>\n            $\"").Append(className).Append(" {{ ")
                .Append(string.Join(", ", options.Select(option => option.UpperIdentifier + " = "
                    + (option.Secret ? "<redacted>" : "{" + option.UpperIdentifier + "}"))))
                .Append(" }}\";\n\n");

            // Declarations
            code.Append("        /// <summary>The options the specification declares for ").Append(driver.Code)
                .Append(", including those plc4net does not read.</summary>\n")
                .Append("        public static readonly IReadOnlyList<OptionDeclaration> Declarations = new OptionDeclaration[]\n        {\n");
            foreach (var option in driver.Options)
            {
                code.Append("            new OptionDeclaration(").Append(Quote(option.Name)).Append(", ")
                    .Append(Quote(option.Type.Keyword()));
                var defaultValue = option.IsIn(Language) ? option.DefaultValueIn(Language) : option.DefaultValue;
                if (defaultValue != null)
                {
                    code.Append(", Default: ").Append(Quote(defaultValue));
                }
                if (option.Required)
                {
                    code.Append(", Required: true");
                }
                if (option.Secret)
                {
                    code.Append(", Secret: true");
                }
                var reason = option.NotInReason(Language);
                if (reason != null)
                {
                    code.Append(", NotHere: ").Append(Quote(reason));
                }
                code.Append("),\n");
            }
            code.Append("        };\n\n");

            // Transports
            code.Append("        /// <summary>The transports the specification declares for ").Append(driver.Code)
                .Append(", including those plc4net does not have.</summary>\n")
                .Append("        public static readonly IReadOnlyList<TransportDeclaration> Transports = new TransportDeclaration[]\n        {\n");
            foreach (var transport in driver.Transports)
            {
                code.Append("            new TransportDeclaration(").Append(Quote(transport.Code));
                if (transport.Port != null)
                {
                    code.Append(", Port: ").Append(transport.Port.Value.ToString(CultureInfo.InvariantCulture));
                }
                var reason = transport.NotInReason(Language);
                if (reason != null)
                {
                    code.Append(", NotHere: ").Append(Quote(reason));
                }
                code.Append("),\n");
            }
            code.Append("        };\n\n");

            code.Append("        /// <summary>The transport of a connection string that names none.</summary>\n")
                .Append(driver.DefaultTransportIn(Language) == null
                    ? "        public const string? DefaultTransport = null;\n\n"
                    : "        public const string DefaultTransport = " + Quote(driver.DefaultTransportIn(Language)!) + ";\n\n")
                .Append("        /// <summary>The port of each transport plc4net has, when the connection string names none.</summary>\n")
                .Append("        public static readonly IReadOnlyDictionary<string, int> DefaultPorts = new Dictionary<string, int>\n        {\n");
            foreach (var transport in driver.TransportsIn(Language).Where(transport => transport.Port != null))
            {
                code.Append("            [").Append(Quote(transport.Code)).Append("] = ")
                    .Append(transport.Port!.Value.ToString(CultureInfo.InvariantCulture)).Append(",\n");
            }
            code.Append("        };\n    }\n\n");
        }

        private static void WriteComment(StringBuilder code, string indent, OptionSpec option)
        {
            code.Append(indent).Append("/// <summary>\n")
                .Append(indent).Append("/// <c>").Append(Xml(option.Name)).Append("</c>");
            if (option.Since != null)
            {
                code.Append(" (since ").Append(Xml(option.Since)).Append(')');
            }
            code.Append(":\n");
            var lines = option.Doc.Where(line => line.Length > 0).ToList();
            for (var i = 0; i < lines.Count; i++)
            {
                code.Append(indent).Append("/// ").Append(Xml(lines[i])).Append(i < lines.Count - 1 ? "<br/>\n" : "\n");
            }
            var deviation = option.DeviationIn(Language);
            if (deviation != null)
            {
                code.Append(indent).Append("/// plc4net: ").Append(Xml(deviation.Reason)).Append('\n');
            }
            code.Append(indent).Append("/// </summary>\n");
        }

        // ------------------------------------------------------------------------------------------------------
        // Types and values
        // ------------------------------------------------------------------------------------------------------

        /// <summary>The C# type of the value: the smallest unsigned type that holds the range, as in Go.</summary>
        private static string ValueType(OptionSpec option) => option.Type switch
        {
            OptionType.Boolean => "bool",
            OptionType.Int when option.Minimum >= 0 && option.Maximum <= byte.MaxValue => "byte",
            OptionType.Int when option.Minimum >= 0 && option.Maximum <= ushort.MaxValue => "ushort",
            OptionType.Int => "int",
            OptionType.Long => "long",
            OptionType.Double => "double",
            OptionType.Duration => "TimeSpan",
            OptionType.Enum => option.EnumName!,
            _ => "string"
        };

        private static string PropertyType(OptionSpec option) =>
            option.DefaultValueIn(Language) == null ? ValueType(option) + "?" : ValueType(option);

        private static string? DefaultLiteral(OptionSpec option)
        {
            var value = option.DefaultValueIn(Language);
            if (value == null)
            {
                return null;
            }
            return option.Type switch
            {
                OptionType.Boolean => value.ToLowerInvariant(),
                OptionType.Int or OptionType.Long => value,
                OptionType.Double => DoubleLiteral(value),
                OptionType.Duration => "TimeSpan.FromMilliseconds(" + value + ")",
                OptionType.Enum => option.EnumName + "." + EnumMember(value),
                _ => Quote(value)
            };
        }

        private static string DoubleLiteral(string value) => value.Contains('.') ? value : value + ".0";

        private static string ParseExpression(OptionSpec option)
        {
            var name = Quote(option.Name);
            var min = option.Minimum.ToString(CultureInfo.InvariantCulture);
            var max = option.Maximum.ToString(CultureInfo.InvariantCulture);
            var integer = option.Minimum >= 0
                ? $"OptionParsers.ParseUnsigned({name}, value, {min}, {max})"
                : $"OptionParsers.ParseSigned({name}, value, {min}L, {max}L)";
            return option.Type switch
            {
                OptionType.Boolean => $"OptionParsers.ParseBoolean({name}, value)",
                OptionType.Int or OptionType.Long => "(" + ValueType(option) + ")" + integer,
                OptionType.Duration => "TimeSpan.FromMilliseconds(" + integer + ")",
                OptionType.Double => $"OptionParsers.ParseDouble({name}, value)",
                OptionType.Enum => option.EnumName + "Names.Parse(" + name + ", value)",
                OptionType.String when option.ValuesIn(Language).Count > 0 =>
                    $"OptionParsers.ParseChoice({name}, value, {string.Join(", ", option.ValuesIn(Language).Select(Quote))})",
                _ => "value"
            };
        }

        /// <summary>The C# member of an enum value: BIG_ENDIAN is BigEndian.</summary>
        public static string EnumMember(string value)
        {
            var result = new StringBuilder();
            foreach (var part in value.Split('_', StringSplitOptions.RemoveEmptyEntries))
            {
                result.Append(char.ToUpperInvariant(part[0])).Append(part[1..].ToLowerInvariant());
            }
            return result.ToString();
        }

        private static string Quote(string text)
        {
            var quoted = new StringBuilder("\"");
            foreach (var character in text)
            {
                quoted.Append(character switch
                {
                    '"' => "\\\"",
                    '\\' => "\\\\",
                    '\n' => "\\n",
                    '\r' => "\\r",
                    '\t' => "\\t",
                    // Line breaks to C#, though not control characters.
                    '\u2028' or '\u2029' => "\\u" + ((int)character).ToString("x4", CultureInfo.InvariantCulture),
                    _ when char.IsControl(character) => "\\u" + ((int)character).ToString("x4", CultureInfo.InvariantCulture),
                    _ => character.ToString()
                });
            }
            return quoted.Append('"').ToString();
        }

        // A doc comment ends at any C# line break, so those are written as character references.
        private static string Xml(string text) =>
            text.Replace("&", "&amp;").Replace("<", "&lt;").Replace(">", "&gt;")
                .Replace("\u0085", "&#x85;").Replace("\u2028", "&#x2028;").Replace("\u2029", "&#x2029;");

        private const string LicenseHeader =
            "//\n" +
            "// Licensed to the Apache Software Foundation (ASF) under one\n" +
            "// or more contributor license agreements.  See the NOTICE file\n" +
            "// distributed with this work for additional information\n" +
            "// regarding copyright ownership.  The ASF licenses this file\n" +
            "// to you under the Apache License, Version 2.0 (the\n" +
            "// \"License\"); you may not use this file except in compliance\n" +
            "// with the License.  You may obtain a copy of the License at\n" +
            "//\n" +
            "//      https://www.apache.org/licenses/LICENSE-2.0\n" +
            "//\n" +
            "// Unless required by applicable law or agreed to in writing,\n" +
            "// software distributed under the License is distributed on an\n" +
            "// \"AS IS\" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY\n" +
            "// KIND, either express or implied.  See the License for the\n" +
            "// specific language governing permissions and limitations\n" +
            "// under the License.\n" +
            "//\n\n";
    }
}
