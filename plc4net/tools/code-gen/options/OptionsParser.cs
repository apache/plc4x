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
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;

namespace org.apache.plc4net.tools.codegen.options
{
    /// <summary>One problem of an options file, at its line and column.</summary>
    public sealed record OptionsProblem(int Line, int Column, string Message);

    /// <summary>An options file that cannot be used, with every problem found.</summary>
    public sealed class OptionsSpecException : Exception
    {
        public OptionsSpecException(string sourceName, IReadOnlyList<OptionsProblem> problems)
            : base(Describe(sourceName, problems))
        {
            SourceName = sourceName;
            Problems = problems;
        }

        public string SourceName { get; }

        public IReadOnlyList<OptionsProblem> Problems { get; }

        private static string Describe(string sourceName, IReadOnlyList<OptionsProblem> problems)
        {
            var text = new StringBuilder();
            text.Append(problems.Count == 1 ? "1 problem" : $"{problems.Count} problems")
                .Append(" in ").Append(sourceName).Append(':');
            foreach (var problem in problems)
            {
                text.Append('\n').Append(sourceName).Append(':').Append(problem.Line).Append(':')
                    .Append(problem.Column).Append(": ").Append(problem.Message);
            }
            return text.ToString();
        }
    }

    /// <summary>
    /// Reads a <c>&lt;protocol&gt;.options</c> file. A port of <c>OptionsParser</c> in
    /// <c>code-generation/protocol-base-mspec</c>, so the .NET build needs no JDK: it accepts and refuses what the
    /// Java parser does, with the same messages, which <c>OptionsParserTests</c> checks on the repository's files
    /// and on the cases of the Java parser's tests. A syntax error ends the parse at once; the checks of what was
    /// declared run afterwards and report every problem they find.
    /// </summary>
    public sealed class OptionsParser
    {
        private static readonly Regex OptionName = new(@"\A[a-z][a-z0-9]*([.-][a-z0-9]+)*\z");
        private static readonly Regex Code = new(@"\A[a-z0-9]+(-[a-z0-9]+)*\z");
        private static readonly Regex EnumName = new(@"\A[A-Z][A-Za-z0-9]*\z");
        private static readonly Regex EnumValue = new(@"\A[A-Za-z][A-Za-z0-9_]*\z");
        private static readonly Regex RangePattern = new(@"\A(-?[0-9]+)?\.\.(-?[0-9]+)?\z");
        private static readonly Regex Integer = new(@"\A-?(0|[1-9][0-9]*)\z");
        private static readonly Regex Decimal = new(@"\A-?(0|[1-9][0-9]*)(\.[0-9]+)?\z");
        private static readonly Regex Version = new(@"\A[0-9]+\.[0-9]+\.[0-9]+\z");

        // What javax.lang.model.SourceVersion.isKeyword says of a lower camel case name: the generated Java field
        // is named after the option.
        private static readonly HashSet<string> JavaKeywords = new(StringComparer.Ordinal)
        {
            "abstract", "assert", "boolean", "break", "byte", "case", "catch", "char", "class", "const",
            "continue", "default", "do", "double", "else", "enum", "extends", "final", "finally", "float", "for",
            "goto", "if", "implements", "import", "instanceof", "int", "interface", "long", "native", "new",
            "package", "private", "protected", "public", "return", "short", "static", "strictfp", "super",
            "switch", "synchronized", "this", "throw", "throws", "transient", "try", "void", "volatile", "while",
            "true", "false", "null", "_"
        };

        public OptionsSpec Parse(string text, string sourceName)
        {
            RawFile raw;
            try
            {
                var tokens = new Tokenizer(text).Tokenize();
                raw = new Parser(tokens).ParseFile();
            }
            catch (SyntaxError e)
            {
                throw new OptionsSpecException(sourceName, new[] { new OptionsProblem(e.Line, e.Column, e.Message) });
            }
            return new Checker(sourceName, raw, Sha256(text)).Check();
        }

        /// <summary>The SHA-256 of the text with every line break read as LF, as the Java parser computes it.</summary>
        public static string Sha256(string text)
        {
            var normalized = text.Replace("\r\n", "\n").Replace('\r', '\n');
            return Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(normalized))).ToLowerInvariant();
        }

        // ------------------------------------------------------------------------------------------------------
        // Tokens
        // ------------------------------------------------------------------------------------------------------

        private enum TokenKind
        {
            Open, Close, Word, String, End
        }

        private sealed record Token(TokenKind Kind, string Text, int Line, int Column)
        {
            public bool IsWord(string word) => Kind == TokenKind.Word && Text == word;

            public string Describe() => Kind switch
            {
                TokenKind.Open => "'['",
                TokenKind.Close => "']'",
                TokenKind.Word => "'" + Text + "'",
                TokenKind.String => "the string '" + Text + "'",
                _ => "the end of the file"
            };
        }

        private sealed class SyntaxError : Exception
        {
            public SyntaxError(int line, int column, string message) : base(message)
            {
                Line = line;
                Column = column;
            }

            public SyntaxError(Token token, string message) : this(token.Line, token.Column, message)
            {
            }

            public int Line { get; }

            public int Column { get; }
        }

        private sealed class Tokenizer
        {
            private readonly string _text;
            private int _position;
            private int _line = 1;
            private int _column = 1;

            public Tokenizer(string text) => _text = text;

            public List<Token> Tokenize()
            {
                var tokens = new List<Token>();
                while (true)
                {
                    SkipWhitespaceAndComments();
                    if (_position >= _text.Length)
                    {
                        tokens.Add(new Token(TokenKind.End, "", _line, _column));
                        return tokens;
                    }
                    var startLine = _line;
                    var startColumn = _column;
                    var character = _text[_position];
                    if (character == '[')
                    {
                        Advance();
                        tokens.Add(new Token(TokenKind.Open, "[", startLine, startColumn));
                    }
                    else if (character == ']')
                    {
                        Advance();
                        tokens.Add(new Token(TokenKind.Close, "]", startLine, startColumn));
                    }
                    else if (character == '\'')
                    {
                        tokens.Add(new Token(TokenKind.String, ReadString(startLine, startColumn), startLine, startColumn));
                    }
                    else if (IsWordCharacter(character))
                    {
                        var word = new StringBuilder();
                        while (_position < _text.Length && IsWordCharacter(_text[_position]))
                        {
                            word.Append(_text[_position]);
                            Advance();
                        }
                        tokens.Add(new Token(TokenKind.Word, word.ToString(), startLine, startColumn));
                    }
                    else
                    {
                        throw new SyntaxError(startLine, startColumn, "unexpected character '" + character + "'");
                    }
                }
            }

            private string ReadString(int startLine, int startColumn)
            {
                Advance();
                var value = new StringBuilder();
                while (true)
                {
                    if (_position >= _text.Length || _text[_position] == '\n' || _text[_position] == '\r')
                    {
                        throw new SyntaxError(startLine, startColumn, "string is not closed on its line");
                    }
                    var character = _text[_position];
                    if (character == '\'')
                    {
                        if (_position + 1 < _text.Length && _text[_position + 1] == '\'')
                        {
                            value.Append('\'');
                            Advance();
                            Advance();
                            continue;
                        }
                        Advance();
                        return value.ToString();
                    }
                    value.Append(character);
                    Advance();
                }
            }

            private void SkipWhitespaceAndComments()
            {
                while (_position < _text.Length)
                {
                    var character = _text[_position];
                    if (IsJavaWhitespace(character))
                    {
                        Advance();
                    }
                    else if (string.CompareOrdinal(_text, _position, "//", 0, 2) == 0)
                    {
                        while (_position < _text.Length && _text[_position] != '\n')
                        {
                            Advance();
                        }
                    }
                    else if (string.CompareOrdinal(_text, _position, "/*", 0, 2) == 0)
                    {
                        var startLine = _line;
                        var startColumn = _column;
                        var end = _text.IndexOf("*/", _position + 2, StringComparison.Ordinal);
                        if (end < 0)
                        {
                            throw new SyntaxError(startLine, startColumn, "comment is not closed");
                        }
                        while (_position < end + 2)
                        {
                            Advance();
                        }
                    }
                    else
                    {
                        return;
                    }
                }
            }

            private void Advance()
            {
                if (_text[_position] == '\n')
                {
                    _line++;
                    _column = 1;
                }
                else
                {
                    _column++;
                }
                _position++;
            }

            // Java's Character.isWhitespace, which the Java tokenizer uses: no non-breaking spaces.
            internal static bool IsJavaWhitespace(char character) =>
                character is '\t' or '\n' or '\u000B' or '\f' or '\r' or >= '\u001C' and <= '\u001F'
                || (character is not ('\u00A0' or '\u2007' or '\u202F')
                    && CharUnicodeInfo.GetUnicodeCategory(character) is UnicodeCategory.SpaceSeparator
                        or UnicodeCategory.LineSeparator or UnicodeCategory.ParagraphSeparator);

            private static bool IsWordCharacter(char character) =>
                character is >= 'a' and <= 'z' or >= 'A' and <= 'Z' or >= '0' and <= '9' or '_' or '-' or '.';
        }

        // ------------------------------------------------------------------------------------------------------
        // Syntax: tokens to the raw declarations
        // ------------------------------------------------------------------------------------------------------

        private sealed record RawFile(List<Token> Languages, Token? LanguagesToken, List<RawDriver> Drivers);

        private sealed record RawDriver(Token Code, Token? ExtendsCode, Token? DefaultTransport, List<RawOption> Options,
            List<RawOverride> Overrides, List<RawTransport> Transports, List<RawDeviation> Deviations);

        private sealed record RawOption(Token Name, Token Type, Token? EnumName, List<Token> Values, Token? DefaultValue,
            bool Required, bool Secret, Token? Since, Token? Range, List<Token> Doc, List<RawDeviation> Deviations);

        private sealed record RawOverride(Token Name, List<Token> Doc);

        private sealed record RawTransport(Token Code, Token? Port, List<RawDeviation> Deviations);

        private sealed record RawDeviation(Token Kind, List<Token> Languages, List<Token> Values, Token? DefaultValue,
            Token? DefaultTransport, Token Reason);

        private sealed class Parser
        {
            private readonly List<Token> _tokens;
            private int _position;

            public Parser(List<Token> tokens) => _tokens = tokens;

            public RawFile ParseFile()
            {
                List<Token>? languages = null;
                Token? languagesToken = null;
                var drivers = new List<RawDriver>();
                while (Peek().Kind != TokenKind.End)
                {
                    Expect(TokenKind.Open, "'['");
                    var keyword = Expect(TokenKind.Word, "'languages' or 'options'");
                    switch (keyword.Text)
                    {
                        case "languages":
                            if (languages != null)
                            {
                                throw new SyntaxError(keyword, "'languages' is declared twice");
                            }
                            if (drivers.Count > 0)
                            {
                                throw new SyntaxError(keyword, "'languages' comes before the first 'options' block");
                            }
                            languagesToken = keyword;
                            languages = new List<Token>();
                            while (Peek().Kind == TokenKind.Word)
                            {
                                languages.Add(Next());
                            }
                            if (languages.Count == 0)
                            {
                                throw new SyntaxError(Peek(), "'languages' names at least one language");
                            }
                            Expect(TokenKind.Close, "']'");
                            break;
                        case "options":
                            if (languages == null)
                            {
                                throw new SyntaxError(keyword, "the file starts with a 'languages' block");
                            }
                            drivers.Add(ParseDriver());
                            break;
                        default:
                            throw new SyntaxError(keyword, "expected 'languages' or 'options', found " + keyword.Describe());
                    }
                }
                if (languages == null)
                {
                    throw new SyntaxError(Peek(), "the file has no 'languages' block");
                }
                return new RawFile(languages, languagesToken, drivers);
            }

            private RawDriver ParseDriver()
            {
                var code = Expect(TokenKind.Word, "the driver code");
                Token? extendsCode = null;
                Token? defaultTransport = null;
                while (Peek().Kind == TokenKind.Word)
                {
                    var keyword = Next();
                    switch (keyword.Text)
                    {
                        case "extends":
                            extendsCode = Once(extendsCode, keyword, Expect(TokenKind.Word, "the driver code it extends"));
                            break;
                        case "default-transport":
                            defaultTransport = Once(defaultTransport, keyword, Expect(TokenKind.Word, "a transport code"));
                            break;
                        default:
                            throw new SyntaxError(keyword, "expected 'extends', 'default-transport' or '[', found " + keyword.Describe());
                    }
                }
                var options = new List<RawOption>();
                var overrides = new List<RawOverride>();
                var transports = new List<RawTransport>();
                var deviations = new List<RawDeviation>();
                while (Peek().Kind == TokenKind.Open)
                {
                    Next();
                    if (Peek().IsWord("not-in") || Peek().IsWord("only") || Peek().IsWord("in"))
                    {
                        deviations.Add(ParseDeviation());
                        continue;
                    }
                    var keyword = Expect(TokenKind.Word, "'option', 'override', 'transport', 'not-in' or 'only'");
                    switch (keyword.Text)
                    {
                        case "option":
                            options.Add(ParseOption());
                            break;
                        case "override":
                            overrides.Add(ParseOverride());
                            break;
                        case "transport":
                            transports.Add(ParseTransport());
                            break;
                        default:
                            throw new SyntaxError(keyword, "expected 'option', 'override', 'transport', 'not-in' or 'only', found " + keyword.Describe());
                    }
                }
                Expect(TokenKind.Close, "']'");
                return new RawDriver(code, extendsCode, defaultTransport, options, overrides, transports, deviations);
            }

            private RawOption ParseOption()
            {
                var name = Expect(TokenKind.String, "the option name");
                var type = Expect(TokenKind.Word, "the option type");
                Token? enumName = null;
                var values = new List<Token>();
                if (type.IsWord("enum"))
                {
                    enumName = Expect(TokenKind.Word, "the name of the enum type");
                    ExpectWord("values");
                    values = Strings("at least one value");
                }
                else if (type.IsWord("string") && Peek().IsWord("values"))
                {
                    Next();
                    values = Strings("at least one value");
                }
                Token? defaultValue = null;
                var required = false;
                var secret = false;
                Token? since = null;
                Token? range = null;
                List<Token>? doc = null;
                var deviations = new List<RawDeviation>();
                while (Peek().Kind != TokenKind.Close)
                {
                    if (Peek().Kind == TokenKind.Open)
                    {
                        Next();
                        deviations.Add(ParseDeviation());
                        continue;
                    }
                    var keyword = Expect(TokenKind.Word, "an attribute, a deviation or ']'");
                    switch (keyword.Text)
                    {
                        case "default":
                            defaultValue = Once(defaultValue, keyword, Expect(TokenKind.String, "the default value"));
                            break;
                        case "required":
                            required = true;
                            break;
                        case "secret":
                            secret = true;
                            break;
                        case "since":
                            since = Once(since, keyword, Expect(TokenKind.String, "the release"));
                            break;
                        case "range":
                            range = Once(range, keyword, Expect(TokenKind.String, "the range"));
                            break;
                        case "doc":
                            if (doc != null)
                            {
                                throw new SyntaxError(keyword, "'doc' is given twice");
                            }
                            doc = Strings("the description");
                            break;
                        case "values":
                            throw new SyntaxError(keyword, "'values' follows the type: 'enum <Name> values ...' or 'string values ...'");
                        default:
                            throw new SyntaxError(keyword, "expected an attribute (default, required, secret, since, range, doc), a deviation or ']', found " + keyword.Describe());
                    }
                }
                Next();
                return new RawOption(name, type, enumName, values, defaultValue, required, secret, since, range,
                    doc ?? new List<Token>(), deviations);
            }

            private RawOverride ParseOverride()
            {
                var name = Expect(TokenKind.String, "the name of the inherited option");
                ExpectWord("doc");
                var doc = Strings("the description");
                Expect(TokenKind.Close, "']' (an override can only change 'doc')");
                return new RawOverride(name, doc);
            }

            private RawTransport ParseTransport()
            {
                var code = Expect(TokenKind.Word, "the transport code");
                Token? port = null;
                if (Peek().IsWord("port"))
                {
                    Next();
                    port = Expect(TokenKind.String, "the default port");
                }
                var deviations = new List<RawDeviation>();
                while (Peek().Kind == TokenKind.Open)
                {
                    Next();
                    deviations.Add(ParseDeviation());
                }
                Expect(TokenKind.Close, "']'");
                return new RawTransport(code, port, deviations);
            }

            private RawDeviation ParseDeviation()
            {
                var kind = Expect(TokenKind.Word, "'not-in', 'only' or 'in'");
                var languages = new List<Token>();
                var values = new List<Token>();
                Token? defaultValue = null;
                Token? defaultTransport = null;
                switch (kind.Text)
                {
                    case "not-in":
                    case "only":
                        while (Peek().Kind == TokenKind.Word && !Peek().IsWord("reason"))
                        {
                            languages.Add(Next());
                        }
                        break;
                    case "in":
                        languages.Add(Expect(TokenKind.Word, "a language"));
                        while (Peek().Kind == TokenKind.Word && !Peek().IsWord("reason"))
                        {
                            var keyword = Next();
                            switch (keyword.Text)
                            {
                                case "values":
                                    if (values.Count > 0)
                                    {
                                        throw new SyntaxError(keyword, "'values' is given twice");
                                    }
                                    values = Strings("at least one value");
                                    break;
                                case "default":
                                    defaultValue = Once(defaultValue, keyword, Expect(TokenKind.String, "the default value"));
                                    break;
                                // Only for a driver; the checks say so for an option.
                                case "default-transport":
                                    defaultTransport = Once(defaultTransport, keyword, Expect(TokenKind.Word, "a transport code"));
                                    break;
                                default:
                                    throw new SyntaxError(keyword, "expected 'values', 'default', 'default-transport' or 'reason', found " + keyword.Describe());
                            }
                        }
                        break;
                    default:
                        throw new SyntaxError(kind, "expected 'not-in', 'only' or 'in', found " + kind.Describe());
                }
                if (languages.Count == 0)
                {
                    throw new SyntaxError(Peek(), "'" + kind.Text + "' names at least one language");
                }
                ExpectWord("reason");
                var reason = Expect(TokenKind.String, "the reason");
                Expect(TokenKind.Close, "']'");
                return new RawDeviation(kind, languages, values, defaultValue, defaultTransport, reason);
            }

            private List<Token> Strings(string what)
            {
                var strings = new List<Token>();
                while (Peek().Kind == TokenKind.String)
                {
                    strings.Add(Next());
                }
                if (strings.Count == 0)
                {
                    throw new SyntaxError(Peek(), "expected " + what + " as a quoted string, found " + Peek().Describe());
                }
                return strings;
            }

            private static Token Once(Token? previous, Token keyword, Token value)
            {
                if (previous != null)
                {
                    throw new SyntaxError(keyword, "'" + keyword.Text + "' is given twice");
                }
                return value;
            }

            private void ExpectWord(string word)
            {
                var token = Next();
                if (!token.IsWord(word))
                {
                    throw new SyntaxError(token, "expected '" + word + "', found " + token.Describe());
                }
            }

            private Token Expect(TokenKind kind, string what)
            {
                var token = Next();
                if (token.Kind != kind)
                {
                    throw new SyntaxError(token, "expected " + what + ", found " + token.Describe());
                }
                return token;
            }

            private Token Peek() => _tokens[_position];

            private Token Next()
            {
                var token = _tokens[_position];
                if (token.Kind != TokenKind.End)
                {
                    _position++;
                }
                return token;
            }
        }

        // ------------------------------------------------------------------------------------------------------
        // Meaning: the raw declarations to a checked OptionsSpec
        // ------------------------------------------------------------------------------------------------------

        private sealed record OptionContext(OptionType Type, IReadOnlyList<string> Values, OptionRange? Range,
            string? DefaultValue, bool Required);

        private sealed class Checker
        {
            private readonly string _sourceName;
            private readonly RawFile _raw;
            private readonly string _sha256;
            private readonly List<OptionsProblem> _problems = new();
            private readonly List<string> _languages = new();
            private readonly Dictionary<string, RawDriver> _rawDrivers = new();
            private readonly List<string> _rawDriverOrder = new();
            private readonly Dictionary<string, OptionsDriver> _resolved = new();
            private readonly List<string> _resolvedOrder = new();

            public Checker(string sourceName, RawFile raw, string sha256)
            {
                _sourceName = sourceName;
                _raw = raw;
                _sha256 = sha256;
            }

            public OptionsSpec Check()
            {
                foreach (var language in _raw.Languages)
                {
                    if (!OptionsSpec.KnownLanguages.Contains(language.Text))
                    {
                        Problem(language, "unknown language '" + language.Text + "', expected one of ["
                            + string.Join(", ", OptionsSpec.KnownLanguages) + "]");
                    }
                    else if (_languages.Contains(language.Text))
                    {
                        Problem(language, "language '" + language.Text + "' is listed twice");
                    }
                    else
                    {
                        _languages.Add(language.Text);
                    }
                }
                foreach (var driver in _raw.Drivers)
                {
                    var code = driver.Code.Text;
                    if (!Code.IsMatch(code))
                    {
                        Problem(driver.Code, "driver code '" + code + "' is not lower case words separated by '-'");
                    }
                    if (_rawDrivers.ContainsKey(code))
                    {
                        Problem(driver.Code, "driver '" + code + "' is declared twice");
                        continue;
                    }
                    _rawDrivers[code] = driver;
                    _rawDriverOrder.Add(code);
                }
                if (_rawDrivers.Count == 0)
                {
                    Problem(_raw.LanguagesToken!, "the file declares no 'options' block");
                }
                foreach (var code in _rawDriverOrder)
                {
                    Resolve(_rawDrivers[code], new HashSet<string>());
                }
                if (_problems.Count > 0)
                {
                    throw new OptionsSpecException(_sourceName, _problems);
                }
                return new OptionsSpec(_sourceName, _languages.ToList(),
                    _resolvedOrder.Select(code => _resolved[code]).ToList(), _sha256);
            }

            private OptionsDriver? Resolve(RawDriver driver, HashSet<string> visiting)
            {
                var code = driver.Code.Text;
                if (_resolved.TryGetValue(code, out var known))
                {
                    return known;
                }
                if (!visiting.Add(code))
                {
                    Problem(driver.Code, "driver '" + code + "' extends itself");
                    return null;
                }
                var driverDeviations = CheckDeviations(driver.Deviations, null);
                foreach (var deviation in driver.Deviations)
                {
                    if (!deviation.Kind.IsWord("in"))
                    {
                        continue;
                    }
                    // 'in' a driver gives a language a default transport of its own, and nothing else.
                    if (deviation.DefaultTransport == null)
                    {
                        Problem(deviation.Kind, "a driver can only be 'not-in' or 'only' a language, or 'in' one with its own 'default-transport'");
                    }
                    else if (deviation.Values.Count > 0 || deviation.DefaultValue != null)
                    {
                        Problem(deviation.Kind, "a driver has no 'values' or 'default'; 'in' a driver only gives a language its own 'default-transport'");
                    }
                }
                var driverLanguages = _languages.Where(language => Deviation.IsIn(driverDeviations, language)).ToList();
                // Inherited options first, in their order; their declarations were checked with their own driver.
                var options = new List<OptionSpec>();
                if (driver.ExtendsCode != null)
                {
                    if (!_rawDrivers.TryGetValue(driver.ExtendsCode.Text, out var parent))
                    {
                        Problem(driver.ExtendsCode, "driver '" + driver.ExtendsCode.Text + "' is not declared in this file");
                    }
                    else
                    {
                        var resolvedParent = Resolve(parent, visiting);
                        if (resolvedParent != null)
                        {
                            options.AddRange(resolvedParent.Options);
                        }
                    }
                }
                foreach (var @override in driver.Overrides)
                {
                    var name = @override.Name.Text;
                    var index = options.FindIndex(option => option.Name == name);
                    if (driver.ExtendsCode == null)
                    {
                        Problem(@override.Name, "'override' is only possible in a driver that extends another");
                    }
                    else if (index < 0)
                    {
                        Problem(@override.Name, "'" + name + "' is not an option of '" + driver.ExtendsCode.Text + "'");
                    }
                    else
                    {
                        options[index] = options[index] with { Doc = Texts(@override.Doc) };
                    }
                }
                foreach (var rawOption in driver.Options)
                {
                    CheckDriverHasLanguages(code, driverLanguages, rawOption.Deviations);
                    var option = CheckOption(rawOption);
                    if (option == null)
                    {
                        continue;
                    }
                    if (options.Any(other => other.Name == option.Name))
                    {
                        Problem(rawOption.Name, "option '" + option.Name + "' is declared twice for '" + code + "'"
                            + (driver.ExtendsCode != null ? " (use 'override' to change the doc of an inherited option)" : ""));
                        continue;
                    }
                    if (JavaKeywords.Contains(option.Identifier) || option.UpperIdentifier == "String")
                    {
                        Problem(rawOption.Name, "option '" + option.Name + "' would get the name '"
                            + option.Identifier + "' in the generated code, which a language reserves");
                        continue;
                    }
                    var clash = options.FirstOrDefault(other => other.Identifier == option.Identifier);
                    if (clash != null)
                    {
                        Problem(rawOption.Name, "option '" + option.Name + "' and option '" + clash.Name
                            + "' would get the same name '" + option.Identifier + "' in the generated code");
                        continue;
                    }
                    options.Add(option);
                }
                var transports = new List<TransportSpec>();
                foreach (var rawTransport in driver.Transports)
                {
                    var transportCode = rawTransport.Code.Text;
                    if (!Code.IsMatch(transportCode))
                    {
                        Problem(rawTransport.Code, "transport code '" + transportCode + "' is not lower case words separated by '-'");
                    }
                    if (transportCode == "test")
                    {
                        Problem(rawTransport.Code, "the 'test' transport is supported by every driver for its tests and is not declared");
                        continue;
                    }
                    if (transports.Any(transport => transport.Code == transportCode))
                    {
                        Problem(rawTransport.Code, "transport '" + transportCode + "' is declared twice for '" + code + "'");
                        continue;
                    }
                    int? port = null;
                    if (rawTransport.Port != null)
                    {
                        var portText = rawTransport.Port.Text;
                        if (!Integer.IsMatch(portText) || portText.Length > 5
                            || int.Parse(portText, CultureInfo.InvariantCulture) < 1
                            || int.Parse(portText, CultureInfo.InvariantCulture) > 65535)
                        {
                            Problem(rawTransport.Port, "port '" + portText + "' is not a number from 1 to 65535");
                        }
                        else
                        {
                            port = int.Parse(portText, CultureInfo.InvariantCulture);
                        }
                    }
                    CheckDriverHasLanguages(code, driverLanguages, rawTransport.Deviations);
                    var deviations = CheckDeviations(rawTransport.Deviations, null);
                    foreach (var deviation in rawTransport.Deviations)
                    {
                        if (deviation.Kind.IsWord("in"))
                        {
                            Problem(deviation.Kind, "a transport can only be 'not-in' or 'only' a language");
                        }
                    }
                    transports.Add(new TransportSpec(transportCode, port, deviations));
                }
                var defaultTransport = driver.DefaultTransport?.Text;
                // The languages that have a default transport of their own ('in <language> default-transport ...').
                var ownDefaults = new HashSet<string>();
                foreach (var deviation in driver.Deviations)
                {
                    if (!deviation.Kind.IsWord("in") || deviation.DefaultTransport == null)
                    {
                        continue;
                    }
                    var language = deviation.Languages[0].Text;
                    var own = deviation.DefaultTransport;
                    ownDefaults.Add(language);
                    var transport = transports.FirstOrDefault(candidate => candidate.Code == own.Text);
                    if (transport == null)
                    {
                        Problem(own, "default transport '" + own.Text + "' of " + language + " is not one of the transports of '" + code + "'");
                    }
                    else if (!transport.IsIn(language))
                    {
                        Problem(own, "default transport '" + own.Text + "' of " + language + " is not available in " + language);
                    }
                    else if (own.Text == defaultTransport)
                    {
                        Problem(own, "'" + own.Text + "' is the default transport of '" + code + "' anyway; leave the 'in' out");
                    }
                }
                var declaredDefault = defaultTransport == null
                    ? null
                    : transports.FirstOrDefault(transport => transport.Code == defaultTransport);
                if (defaultTransport != null && declaredDefault == null)
                {
                    Problem(driver.DefaultTransport!, "default transport '" + defaultTransport + "' is not one of the transports of '" + code + "'");
                }
                else if (declaredDefault != null && driverLanguages.Any(language =>
                             !ownDefaults.Contains(language) && !declaredDefault.IsIn(language)))
                {
                    Problem(driver.DefaultTransport!, "default transport '" + defaultTransport + "' is not available in every language that has '" + code + "'"
                        + " (a language can have its own: '[in <language> default-transport <code> reason ...]')");
                }
                var result = new OptionsDriver(code, defaultTransport, options.ToList(), transports, driverDeviations);
                _resolved[code] = result;
                _resolvedOrder.Add(code);
                return result;
            }

            private OptionSpec? CheckOption(RawOption raw)
            {
                var name = raw.Name.Text;
                var problemsBefore = _problems.Count;
                if (!OptionName.IsMatch(name))
                {
                    Problem(raw.Name, "option name '" + name + "' is not lower case words separated by '-' or '.'");
                }
                var maybeType = OptionTypes.Of(raw.Type.Text);
                if (maybeType == null)
                {
                    Problem(raw.Type, "unknown type '" + raw.Type.Text + "', expected boolean, int, long, double, string, file, duration or enum");
                    return null;
                }
                var type = maybeType.Value;
                if (type == OptionType.Duration && !name.EndsWith("-ms", StringComparison.Ordinal))
                {
                    Problem(raw.Name, "a duration is given in milliseconds, so its name ends in '-ms'");
                }
                var enumName = raw.EnumName?.Text;
                if (enumName != null && !EnumName.IsMatch(enumName))
                {
                    Problem(raw.EnumName!, "enum type '" + enumName + "' is not an upper camel case name");
                }
                var values = Texts(raw.Values);
                CheckUnique(raw.Values, "value");
                if (type == OptionType.Enum)
                {
                    CheckEnumValues(raw.Values);
                }
                OptionRange? range = null;
                if (raw.Range != null)
                {
                    range = CheckRange(raw.Range, type);
                }
                if (raw.DefaultValue != null)
                {
                    if (raw.Required)
                    {
                        Problem(raw.DefaultValue, "a required option has no default");
                    }
                    if (type == OptionType.File)
                    {
                        Problem(raw.DefaultValue, "a file option has no default");
                    }
                    CheckValue(raw.DefaultValue, type, values, range);
                }
                if (raw.Since != null && !Version.IsMatch(raw.Since.Text))
                {
                    Problem(raw.Since, "'since' is a release such as '1.1.0', found '" + raw.Since.Text + "'");
                }
                if (raw.Doc.Count == 0)
                {
                    Problem(raw.Name, "option '" + name + "' has no 'doc': every option is documented");
                }
                if (raw.Secret && type != OptionType.String && type != OptionType.File)
                {
                    Problem(raw.Name, "only a string or a file can be a secret");
                }
                var deviations = CheckDeviations(raw.Deviations,
                    new OptionContext(type, values, range, raw.DefaultValue?.Text, raw.Required));
                if (_problems.Count > problemsBefore)
                {
                    return null;
                }
                return new OptionSpec(name, type, enumName, values, raw.DefaultValue?.Text, raw.Required, raw.Secret,
                    raw.Since?.Text, range, Texts(raw.Doc), deviations);
            }

            private void CheckDriverHasLanguages(string code, List<string> driverLanguages, List<RawDeviation> deviations)
            {
                foreach (var deviation in deviations)
                {
                    foreach (var language in deviation.Languages)
                    {
                        if (_languages.Contains(language.Text) && !driverLanguages.Contains(language.Text))
                        {
                            Problem(language, "'" + language.Text + "' does not have driver '" + code
                                + "', so nothing in it can say how it behaves there");
                        }
                    }
                }
            }

            private List<Deviation> CheckDeviations(List<RawDeviation> rawDeviations, OptionContext? option)
            {
                var deviations = new List<Deviation>();
                var mentioned = new HashSet<string>();
                var hasOnly = false;
                var hasNotIn = false;
                foreach (var raw in rawDeviations)
                {
                    var kind = raw.Kind.Text switch
                    {
                        "not-in" => DeviationKind.NotIn,
                        "only" => DeviationKind.Only,
                        _ => DeviationKind.In
                    };
                    hasOnly |= kind == DeviationKind.Only;
                    hasNotIn |= kind == DeviationKind.NotIn;
                    foreach (var language in raw.Languages)
                    {
                        if (!_languages.Contains(language.Text))
                        {
                            Problem(language, "'" + language.Text + "' is not in the 'languages' of this file, so nothing here can say how it behaves");
                        }
                        else if (!mentioned.Add(kind + language.Text))
                        {
                            Problem(language, "'" + language.Text + "' is named twice in '" + raw.Kind.Text + "'");
                        }
                    }
                    if (raw.Reason.Text.All(Tokenizer.IsJavaWhitespace)) // Java's isBlank
                    {
                        Problem(raw.Reason, "every deviation says why: the reason is shown to users");
                    }
                    if (kind == DeviationKind.In && option != null)
                    {
                        var values = Texts(raw.Values);
                        if (values.Count > 0 && option.Values.Count == 0)
                        {
                            Problem(raw.Kind, "only an option with values (an enum or a string with values) can have other values");
                        }
                        CheckUnique(raw.Values, "value");
                        if (option.Type == OptionType.Enum)
                        {
                            CheckEnumValues(raw.Values);
                        }
                        var effectiveValues = values.Count == 0 ? option.Values : values;
                        if (raw.DefaultValue != null)
                        {
                            if (option.Required)
                            {
                                Problem(raw.DefaultValue, "a required option has no default");
                            }
                            if (option.Type == OptionType.File)
                            {
                                Problem(raw.DefaultValue, "a file option has no default");
                            }
                            CheckValue(raw.DefaultValue, option.Type, effectiveValues, option.Range);
                        }
                        else if (values.Count > 0 && option.DefaultValue != null && !values.Contains(option.DefaultValue))
                        {
                            Problem(raw.Kind, "the default '" + option.DefaultValue + "' is not one of the values of '"
                                + raw.Languages[0].Text + "'; give that language its own 'default'");
                        }
                    }
                    var defaultValue = raw.DefaultValue?.Text;
                    if (raw.DefaultTransport != null)
                    {
                        if (option != null)
                        {
                            Problem(raw.DefaultTransport, "only a driver has a default transport");
                        }
                        else
                        {
                            // A driver's 'in': the language's own default transport.
                            defaultValue = raw.DefaultTransport.Text;
                        }
                    }
                    deviations.Add(new Deviation(kind, Texts(raw.Languages), Texts(raw.Values), defaultValue,
                        raw.Reason.Text));
                }
                if (hasOnly && hasNotIn)
                {
                    Problem(rawDeviations[0].Kind, "'only' and 'not-in' do not mix: say which languages have it, or which do not");
                }
                foreach (var raw in rawDeviations)
                {
                    if (raw.Kind.IsWord("in") && !Deviation.IsIn(deviations, raw.Languages[0].Text))
                    {
                        Problem(raw.Kind, "'in " + raw.Languages[0].Text + "' describes a language that does not have it");
                    }
                }
                if (rawDeviations.Count > 0 && !_languages.Any(language => Deviation.IsIn(deviations, language)))
                {
                    Problem(rawDeviations[0].Kind, "no language is left that has it");
                }
                return deviations;
            }

            private void CheckEnumValues(List<Token> values)
            {
                foreach (var value in values)
                {
                    if (!EnumValue.IsMatch(value.Text))
                    {
                        Problem(value, "enum value '" + value.Text + "' is not a name of letters, digits and '_'");
                    }
                }
            }

            private OptionRange? CheckRange(Token token, OptionType type)
            {
                if (!type.IsInteger())
                {
                    Problem(token, "only an int, a long or a duration has a range");
                    return null;
                }
                var match = RangePattern.Match(token.Text);
                if (!match.Success)
                {
                    Problem(token, "a range is 'min..max', either end may be left out; found '" + token.Text + "'");
                    return null;
                }
                var minText = match.Groups[1].Success ? match.Groups[1].Value : null;
                var maxText = match.Groups[2].Success ? match.Groups[2].Value : null;
                var min = ParseLong(minText);
                var max = ParseLong(maxText);
                if ((minText != null && min == null) || (maxText != null && max == null)
                    || (min != null && (min < type.Minimum() || min > type.Maximum()))
                    || (max != null && (max < type.Minimum() || max > type.Maximum())))
                {
                    Problem(token, "range '" + token.Text + "' does not fit a " + type.Keyword());
                    return null;
                }
                if (min != null && max != null && min > max)
                {
                    Problem(token, "range '" + token.Text + "' is empty");
                    return null;
                }
                return new OptionRange(min, max);
            }

            private void CheckValue(Token token, OptionType type, IReadOnlyList<string> values, OptionRange? range)
            {
                var value = token.Text;
                switch (type)
                {
                    case OptionType.Boolean:
                        if (!value.Equals("true", StringComparison.OrdinalIgnoreCase)
                            && !value.Equals("false", StringComparison.OrdinalIgnoreCase))
                        {
                            Problem(token, "a boolean is 'true' or 'false', found '" + value + "'");
                        }
                        break;
                    case OptionType.Int:
                    case OptionType.Long:
                    case OptionType.Duration:
                    {
                        var number = Integer.IsMatch(value) ? ParseLong(value) : null;
                        var min = range?.Min ?? type.Minimum();
                        var max = range?.Max ?? type.Maximum();
                        if (number == null || number < min || number > max)
                        {
                            Problem(token, "'" + value + "' is not a whole number from " + min + " to " + max);
                        }
                        break;
                    }
                    case OptionType.Double:
                        if (!Decimal.IsMatch(value))
                        {
                            Problem(token, "'" + value + "' is not a decimal number");
                        }
                        break;
                    case OptionType.Enum:
                        if (!values.Contains(value))
                        {
                            Problem(token, "'" + value + "' is not one of [" + string.Join(", ", values) + "]");
                        }
                        break;
                    case OptionType.String:
                        if (values.Count > 0 && !values.Contains(value))
                        {
                            Problem(token, "'" + value + "' is not one of [" + string.Join(", ", values) + "], written as listed");
                        }
                        break;
                    case OptionType.File:
                        break;
                }
            }

            private void CheckUnique(List<Token> tokens, string what)
            {
                var seen = new HashSet<string>();
                foreach (var token in tokens)
                {
                    if (!seen.Add(token.Text.ToLowerInvariant()))
                    {
                        Problem(token, what + " '" + token.Text + "' is listed twice");
                    }
                }
            }

            private static long? ParseLong(string? text)
            {
                if (text == null)
                {
                    return null;
                }
                return long.TryParse(text, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out var value)
                    ? value
                    : null;
            }

            private static List<string> Texts(List<Token> tokens) => tokens.Select(token => token.Text).ToList();

            private void Problem(Token token, string message) =>
                _problems.Add(new OptionsProblem(token.Line, token.Column, message));
        }
    }
}
