/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package org.apache.plc4x.plugins.codegenerator.language.mspec.options;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Deviation;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Driver;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Option;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Range;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Transport;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec.Type;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpecException.Problem;

import javax.lang.model.SourceVersion;
import java.io.IOException;
import java.io.UncheckedIOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HexFormat;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Reads a {@code <protocol>.options} file. The format is described in
 * {@code website/asciidoc/modules/developers/pages/code-gen/protocol/options.adoc}.
 *
 * <p>The syntax is small enough for a hand-written tokenizer and recursive-descent parser: bracketed blocks, bare
 * words, single-quoted strings and comments. A syntax error ends the parse at once; the checks of what was
 * declared run afterwards and report every problem they find. Either way the result is an
 * {@link OptionsSpecException} that names file, line and column.</p>
 */
public class OptionsParser {

    private static final Pattern OPTION_NAME = Pattern.compile("[a-z][a-z0-9]*([.-][a-z0-9]+)*");
    private static final Pattern CODE = Pattern.compile("[a-z0-9]+(-[a-z0-9]+)*");
    private static final Pattern ENUM_NAME = Pattern.compile("[A-Z][A-Za-z0-9]*");
    // An enum value becomes a constant of the generated code in every language.
    private static final Pattern ENUM_VALUE = Pattern.compile("[A-Za-z][A-Za-z0-9_]*");
    private static final Pattern RANGE = Pattern.compile("(-?[0-9]+)?\\.\\.(-?[0-9]+)?");
    // Defaults become literals of the generated code: no leading zero, which Java and Go read as octal.
    private static final Pattern INTEGER = Pattern.compile("-?(0|[1-9][0-9]*)");
    private static final Pattern DECIMAL = Pattern.compile("-?(0|[1-9][0-9]*)(\\.[0-9]+)?");
    private static final Pattern VERSION = Pattern.compile("[0-9]+\\.[0-9]+\\.[0-9]+");

    public OptionsSpec parse(InputStream inputStream, String sourceName) {
        Objects.requireNonNull(inputStream, "inputStream must be set");
        Objects.requireNonNull(sourceName, "sourceName must be set");
        String text;
        try {
            text = new String(inputStream.readAllBytes(), StandardCharsets.UTF_8);
        } catch (IOException e) {
            throw new UncheckedIOException("Error reading " + sourceName, e);
        }
        return parse(text, sourceName);
    }

    public OptionsSpec parse(String text, String sourceName) {
        List<Token> tokens;
        RawFile raw;
        try {
            tokens = new Tokenizer(text).tokenize();
            raw = new Parser(tokens).parseFile();
        } catch (SyntaxError e) {
            throw new OptionsSpecException(sourceName, List.of(new Problem(e.line, e.column, e.getMessage())));
        }
        return new Checker(sourceName, raw, sha256(text)).check();
    }

    /**
     * The SHA-256 of the text with every line break read as {@code \n}, so a checkout that writes CRLF gives the
     * same digest.
     */
    static String sha256(String text) {
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256")
                .digest(text.replace("\r\n", "\n").replace('\r', '\n').getBytes(StandardCharsets.UTF_8));
            return HexFormat.of().formatHex(digest);
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("Every Java runtime has SHA-256", e);
        }
    }

    // ------------------------------------------------------------------------------------------------------------
    // Tokens
    // ------------------------------------------------------------------------------------------------------------

    private enum TokenKind {OPEN, CLOSE, WORD, STRING, END}

    private record Token(TokenKind kind, String text, int line, int column) {
        boolean isWord(String word) {
            return kind == TokenKind.WORD && text.equals(word);
        }

        String describe() {
            return switch (kind) {
                case OPEN -> "'['";
                case CLOSE -> "']'";
                case WORD -> "'" + text + "'";
                case STRING -> "the string '" + text + "'";
                case END -> "the end of the file";
            };
        }
    }

    private static class SyntaxError extends RuntimeException {
        final int line;
        final int column;

        SyntaxError(int line, int column, String message) {
            super(message);
            this.line = line;
            this.column = column;
        }

        SyntaxError(Token token, String message) {
            this(token.line(), token.column(), message);
        }
    }

    private static class Tokenizer {
        private final String text;
        private int position;
        private int line = 1;
        private int column = 1;

        Tokenizer(String text) {
            this.text = text;
        }

        List<Token> tokenize() {
            List<Token> tokens = new ArrayList<>();
            while (true) {
                skipWhitespaceAndComments();
                if (position >= text.length()) {
                    tokens.add(new Token(TokenKind.END, "", line, column));
                    return tokens;
                }
                int startLine = line;
                int startColumn = column;
                char character = text.charAt(position);
                if (character == '[') {
                    advance();
                    tokens.add(new Token(TokenKind.OPEN, "[", startLine, startColumn));
                } else if (character == ']') {
                    advance();
                    tokens.add(new Token(TokenKind.CLOSE, "]", startLine, startColumn));
                } else if (character == '\'') {
                    tokens.add(new Token(TokenKind.STRING, readString(startLine, startColumn), startLine, startColumn));
                } else if (isWordCharacter(character)) {
                    StringBuilder word = new StringBuilder();
                    while (position < text.length() && isWordCharacter(text.charAt(position))) {
                        word.append(text.charAt(position));
                        advance();
                    }
                    tokens.add(new Token(TokenKind.WORD, word.toString(), startLine, startColumn));
                } else {
                    throw new SyntaxError(startLine, startColumn, "unexpected character '" + character + "'");
                }
            }
        }

        private String readString(int startLine, int startColumn) {
            // Opening quote.
            advance();
            StringBuilder value = new StringBuilder();
            while (true) {
                if (position >= text.length() || text.charAt(position) == '\n' || text.charAt(position) == '\r') {
                    throw new SyntaxError(startLine, startColumn, "string is not closed on its line");
                }
                char character = text.charAt(position);
                if (character == '\'') {
                    if (position + 1 < text.length() && text.charAt(position + 1) == '\'') {
                        // A doubled quote is one quote in the value.
                        value.append('\'');
                        advance();
                        advance();
                        continue;
                    }
                    advance();
                    return value.toString();
                }
                value.append(character);
                advance();
            }
        }

        private void skipWhitespaceAndComments() {
            while (position < text.length()) {
                char character = text.charAt(position);
                if (Character.isWhitespace(character)) {
                    advance();
                } else if (text.startsWith("//", position)) {
                    while (position < text.length() && text.charAt(position) != '\n') {
                        advance();
                    }
                } else if (text.startsWith("/*", position)) {
                    int startLine = line;
                    int startColumn = column;
                    int end = text.indexOf("*/", position + 2);
                    if (end < 0) {
                        throw new SyntaxError(startLine, startColumn, "comment is not closed");
                    }
                    while (position < end + 2) {
                        advance();
                    }
                } else {
                    return;
                }
            }
        }

        private void advance() {
            if (text.charAt(position) == '\n') {
                line++;
                column = 1;
            } else {
                column++;
            }
            position++;
        }

        private static boolean isWordCharacter(char character) {
            return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
                || (character >= '0' && character <= '9') || character == '_' || character == '-' || character == '.';
        }
    }

    // ------------------------------------------------------------------------------------------------------------
    // Syntax: tokens to the raw declarations
    // ------------------------------------------------------------------------------------------------------------

    private record RawFile(List<Token> languages, Token languagesToken, List<RawDriver> drivers) {
    }

    private record RawDriver(Token code, Token extendsCode, Token defaultTransport, List<RawOption> options,
                             List<RawOverride> overrides, List<RawTransport> transports,
                             List<RawDeviation> deviations) {
    }

    private record RawOption(Token name, Token type, Token enumName, List<Token> values, Token defaultValue,
                             boolean required, boolean secret, Token since, Token range, List<Token> doc,
                             List<RawDeviation> deviations) {
    }

    private record RawOverride(Token name, List<Token> doc) {
    }

    private record RawTransport(Token code, Token port, List<RawDeviation> deviations) {
    }

    private record RawDeviation(Token kind, List<Token> languages, List<Token> values, Token defaultValue,
                                Token defaultTransport, Token reason) {
    }

    private static class Parser {
        private final List<Token> tokens;
        private int position;

        Parser(List<Token> tokens) {
            this.tokens = tokens;
        }

        RawFile parseFile() {
            List<Token> languages = null;
            Token languagesToken = null;
            List<RawDriver> drivers = new ArrayList<>();
            while (peek().kind() != TokenKind.END) {
                expect(TokenKind.OPEN, "'['");
                Token keyword = expect(TokenKind.WORD, "'languages' or 'options'");
                switch (keyword.text()) {
                    case "languages" -> {
                        if (languages != null) {
                            throw new SyntaxError(keyword, "'languages' is declared twice");
                        }
                        if (!drivers.isEmpty()) {
                            throw new SyntaxError(keyword, "'languages' comes before the first 'options' block");
                        }
                        languagesToken = keyword;
                        languages = new ArrayList<>();
                        while (peek().kind() == TokenKind.WORD) {
                            languages.add(next());
                        }
                        if (languages.isEmpty()) {
                            throw new SyntaxError(peek(), "'languages' names at least one language");
                        }
                        expect(TokenKind.CLOSE, "']'");
                    }
                    case "options" -> {
                        if (languages == null) {
                            throw new SyntaxError(keyword, "the file starts with a 'languages' block");
                        }
                        drivers.add(parseDriver());
                    }
                    default -> throw new SyntaxError(keyword, "expected 'languages' or 'options', found " + keyword.describe());
                }
            }
            if (languages == null) {
                throw new SyntaxError(peek(), "the file has no 'languages' block");
            }
            return new RawFile(languages, languagesToken, drivers);
        }

        private RawDriver parseDriver() {
            Token code = expect(TokenKind.WORD, "the driver code");
            Token extendsCode = null;
            Token defaultTransport = null;
            while (peek().kind() == TokenKind.WORD) {
                Token keyword = next();
                switch (keyword.text()) {
                    case "extends" -> extendsCode = once(extendsCode, keyword, expect(TokenKind.WORD, "the driver code it extends"));
                    case "default-transport" -> defaultTransport = once(defaultTransport, keyword, expect(TokenKind.WORD, "a transport code"));
                    default -> throw new SyntaxError(keyword, "expected 'extends', 'default-transport' or '[', found " + keyword.describe());
                }
            }
            List<RawOption> options = new ArrayList<>();
            List<RawOverride> overrides = new ArrayList<>();
            List<RawTransport> transports = new ArrayList<>();
            List<RawDeviation> deviations = new ArrayList<>();
            while (peek().kind() == TokenKind.OPEN) {
                next();
                if (peek().isWord("not-in") || peek().isWord("only") || peek().isWord("in")) {
                    // Which languages have the driver; checked with the declarations.
                    deviations.add(parseDeviation());
                    continue;
                }
                Token keyword = expect(TokenKind.WORD, "'option', 'override', 'transport', 'not-in' or 'only'");
                switch (keyword.text()) {
                    case "option" -> options.add(parseOption());
                    case "override" -> overrides.add(parseOverride());
                    case "transport" -> transports.add(parseTransport());
                    default -> throw new SyntaxError(keyword, "expected 'option', 'override', 'transport', 'not-in' or 'only', found " + keyword.describe());
                }
            }
            expect(TokenKind.CLOSE, "']'");
            return new RawDriver(code, extendsCode, defaultTransport, options, overrides, transports, deviations);
        }

        private RawOption parseOption() {
            Token name = expect(TokenKind.STRING, "the option name");
            Token type = expect(TokenKind.WORD, "the option type");
            Token enumName = null;
            List<Token> values = new ArrayList<>();
            if (type.isWord("enum")) {
                enumName = expect(TokenKind.WORD, "the name of the enum type");
                expectWord("values");
                values = strings("at least one value");
            } else if (type.isWord("string") && peek().isWord("values")) {
                next();
                values = strings("at least one value");
            }
            Token defaultValue = null;
            boolean required = false;
            boolean secret = false;
            Token since = null;
            Token range = null;
            List<Token> doc = null;
            List<RawDeviation> deviations = new ArrayList<>();
            while (peek().kind() != TokenKind.CLOSE) {
                if (peek().kind() == TokenKind.OPEN) {
                    next();
                    deviations.add(parseDeviation());
                    continue;
                }
                Token keyword = expect(TokenKind.WORD, "an attribute, a deviation or ']'");
                switch (keyword.text()) {
                    case "default" -> defaultValue = once(defaultValue, keyword, expect(TokenKind.STRING, "the default value"));
                    case "required" -> required = true;
                    case "secret" -> secret = true;
                    case "since" -> since = once(since, keyword, expect(TokenKind.STRING, "the release"));
                    case "range" -> range = once(range, keyword, expect(TokenKind.STRING, "the range"));
                    case "doc" -> {
                        if (doc != null) {
                            throw new SyntaxError(keyword, "'doc' is given twice");
                        }
                        doc = strings("the description");
                    }
                    case "values" -> throw new SyntaxError(keyword, "'values' follows the type: 'enum <Name> values ...' or 'string values ...'");
                    default -> throw new SyntaxError(keyword, "expected an attribute (default, required, secret, since, range, doc), a deviation or ']', found " + keyword.describe());
                }
            }
            next();
            return new RawOption(name, type, enumName, values, defaultValue, required, secret, since, range,
                doc == null ? List.of() : doc, deviations);
        }

        private RawOverride parseOverride() {
            Token name = expect(TokenKind.STRING, "the name of the inherited option");
            expectWord("doc");
            List<Token> doc = strings("the description");
            expect(TokenKind.CLOSE, "']' (an override can only change 'doc')");
            return new RawOverride(name, doc);
        }

        private RawTransport parseTransport() {
            Token code = expect(TokenKind.WORD, "the transport code");
            Token port = null;
            if (peek().isWord("port")) {
                next();
                port = expect(TokenKind.STRING, "the default port");
            }
            List<RawDeviation> deviations = new ArrayList<>();
            while (peek().kind() == TokenKind.OPEN) {
                next();
                deviations.add(parseDeviation());
            }
            expect(TokenKind.CLOSE, "']'");
            return new RawTransport(code, port, deviations);
        }

        private RawDeviation parseDeviation() {
            Token kind = expect(TokenKind.WORD, "'not-in', 'only' or 'in'");
            List<Token> languages = new ArrayList<>();
            List<Token> values = new ArrayList<>();
            Token defaultValue = null;
            Token defaultTransport = null;
            switch (kind.text()) {
                case "not-in", "only" -> {
                    while (peek().kind() == TokenKind.WORD && !peek().isWord("reason")) {
                        languages.add(next());
                    }
                }
                case "in" -> {
                    languages.add(expect(TokenKind.WORD, "a language"));
                    while (peek().kind() == TokenKind.WORD && !peek().isWord("reason")) {
                        Token keyword = next();
                        switch (keyword.text()) {
                            case "values" -> {
                                if (!values.isEmpty()) {
                                    throw new SyntaxError(keyword, "'values' is given twice");
                                }
                                values = strings("at least one value");
                            }
                            case "default" -> defaultValue = once(defaultValue, keyword, expect(TokenKind.STRING, "the default value"));
                            // Only for a driver; the checks say so for an option.
                            case "default-transport" -> defaultTransport = once(defaultTransport, keyword, expect(TokenKind.WORD, "a transport code"));
                            default -> throw new SyntaxError(keyword, "expected 'values', 'default', 'default-transport' or 'reason', found " + keyword.describe());
                        }
                    }
                }
                default -> throw new SyntaxError(kind, "expected 'not-in', 'only' or 'in', found " + kind.describe());
            }
            if (languages.isEmpty()) {
                throw new SyntaxError(peek(), "'" + kind.text() + "' names at least one language");
            }
            expectWord("reason");
            Token reason = expect(TokenKind.STRING, "the reason");
            expect(TokenKind.CLOSE, "']'");
            return new RawDeviation(kind, languages, values, defaultValue, defaultTransport, reason);
        }

        private List<Token> strings(String what) {
            List<Token> strings = new ArrayList<>();
            while (peek().kind() == TokenKind.STRING) {
                strings.add(next());
            }
            if (strings.isEmpty()) {
                throw new SyntaxError(peek(), "expected " + what + " as a quoted string, found " + peek().describe());
            }
            return strings;
        }

        private Token once(Token previous, Token keyword, Token value) {
            if (previous != null) {
                throw new SyntaxError(keyword, "'" + keyword.text() + "' is given twice");
            }
            return value;
        }

        private void expectWord(String word) {
            Token token = next();
            if (!token.isWord(word)) {
                throw new SyntaxError(token, "expected '" + word + "', found " + token.describe());
            }
        }

        private Token expect(TokenKind kind, String what) {
            Token token = next();
            if (token.kind() != kind) {
                throw new SyntaxError(token, "expected " + what + ", found " + token.describe());
            }
            return token;
        }

        private Token peek() {
            return tokens.get(position);
        }

        private Token next() {
            Token token = tokens.get(position);
            if (token.kind() != TokenKind.END) {
                position++;
            }
            return token;
        }
    }

    // ------------------------------------------------------------------------------------------------------------
    // Meaning: the raw declarations to a checked OptionsSpec
    // ------------------------------------------------------------------------------------------------------------

    private static class Checker {
        private final String sourceName;
        private final RawFile raw;
        private final List<Problem> problems = new ArrayList<>();
        private final List<String> languages = new ArrayList<>();
        private final Map<String, RawDriver> rawDrivers = new LinkedHashMap<>();
        private final Map<String, Driver> resolved = new LinkedHashMap<>();
        private final String sha256;

        Checker(String sourceName, RawFile raw, String sha256) {
            this.sourceName = sourceName;
            this.raw = raw;
            this.sha256 = sha256;
        }

        OptionsSpec check() {
            for (Token language : raw.languages()) {
                if (!OptionsSpec.KNOWN_LANGUAGES.contains(language.text())) {
                    problem(language, "unknown language '" + language.text() + "', expected one of " + OptionsSpec.KNOWN_LANGUAGES);
                } else if (languages.contains(language.text())) {
                    problem(language, "language '" + language.text() + "' is listed twice");
                } else {
                    languages.add(language.text());
                }
            }
            for (RawDriver driver : raw.drivers()) {
                String code = driver.code().text();
                if (!CODE.matcher(code).matches()) {
                    problem(driver.code(), "driver code '" + code + "' is not lower case words separated by '-'");
                }
                if (rawDrivers.containsKey(code)) {
                    problem(driver.code(), "driver '" + code + "' is declared twice");
                    continue;
                }
                rawDrivers.put(code, driver);
            }
            if (rawDrivers.isEmpty()) {
                problem(raw.languagesToken(), "the file declares no 'options' block");
            }
            for (RawDriver driver : rawDrivers.values()) {
                resolve(driver, new HashSet<>());
            }
            if (!problems.isEmpty()) {
                throw new OptionsSpecException(sourceName, problems);
            }
            return new OptionsSpec(sourceName, List.copyOf(languages), List.copyOf(resolved.values()), sha256);
        }

        private Driver resolve(RawDriver driver, Set<String> visiting) {
            String code = driver.code().text();
            if (resolved.containsKey(code)) {
                return resolved.get(code);
            }
            if (!visiting.add(code)) {
                problem(driver.code(), "driver '" + code + "' extends itself");
                return null;
            }
            // Which languages have the driver. Not inherited: like its transports, a driver states it itself.
            List<Deviation> driverDeviations = checkDeviations(driver.deviations(), null);
            for (RawDeviation deviation : driver.deviations()) {
                if (!deviation.kind().isWord("in")) {
                    continue;
                }
                // 'in' a driver gives a language a default transport of its own, and nothing else.
                if (deviation.defaultTransport() == null) {
                    problem(deviation.kind(), "a driver can only be 'not-in' or 'only' a language, or 'in' one with its own 'default-transport'");
                } else if (!deviation.values().isEmpty() || deviation.defaultValue() != null) {
                    problem(deviation.kind(), "a driver has no 'values' or 'default'; 'in' a driver only gives a language its own 'default-transport'");
                }
            }
            List<String> driverLanguages = languages.stream()
                .filter(language -> Deviation.isIn(driverDeviations, language)).toList();
            // Inherited options first, in their order; their declarations were checked with their own driver.
            Map<String, Option> options = new LinkedHashMap<>();
            if (driver.extendsCode() != null) {
                RawDriver parent = rawDrivers.get(driver.extendsCode().text());
                if (parent == null) {
                    problem(driver.extendsCode(), "driver '" + driver.extendsCode().text() + "' is not declared in this file");
                } else {
                    Driver resolvedParent = resolve(parent, visiting);
                    if (resolvedParent != null) {
                        resolvedParent.options().forEach(option -> options.put(option.name(), option));
                    }
                }
            }
            for (RawOverride override : driver.overrides()) {
                String name = override.name().text();
                Option inherited = options.get(name);
                if (driver.extendsCode() == null) {
                    problem(override.name(), "'override' is only possible in a driver that extends another");
                } else if (inherited == null) {
                    problem(override.name(), "'" + name + "' is not an option of '" + driver.extendsCode().text() + "'");
                } else {
                    options.put(name, new Option(inherited.name(), inherited.type(), inherited.enumName(),
                        inherited.values(), inherited.defaultValue(), inherited.required(), inherited.secret(),
                        inherited.since(), inherited.range(), texts(override.doc()), inherited.deviations()));
                }
            }
            for (RawOption rawOption : driver.options()) {
                checkDriverHasLanguages(code, driverLanguages, rawOption.deviations());
                Option option = checkOption(rawOption);
                if (option == null) {
                    continue;
                }
                if (options.containsKey(option.name())) {
                    problem(rawOption.name(), "option '" + option.name() + "' is declared twice for '" + code + "'"
                        + (driver.extendsCode() != null ? " (use 'override' to change the doc of an inherited option)" : ""));
                    continue;
                }
                // The generated code names a field after the option: it must be a name the languages allow (Java
                // field 'class'), and it must not be the name of a generated method (Go String()).
                if (SourceVersion.isKeyword(option.identifier()) || "String".equals(option.upperIdentifier())) {
                    problem(rawOption.name(), "option '" + option.name() + "' would get the name '"
                        + option.identifier() + "' in the generated code, which a language reserves");
                    continue;
                }
                // The generated code names a field after the option; two options must not end up with one name.
                Option clash = options.values().stream()
                    .filter(other -> other.identifier().equals(option.identifier())).findFirst().orElse(null);
                if (clash != null) {
                    problem(rawOption.name(), "option '" + option.name() + "' and option '" + clash.name()
                        + "' would get the same name '" + option.identifier() + "' in the generated code");
                    continue;
                }
                options.put(option.name(), option);
            }
            List<Transport> transports = new ArrayList<>();
            for (RawTransport rawTransport : driver.transports()) {
                String transportCode = rawTransport.code().text();
                if (!CODE.matcher(transportCode).matches()) {
                    problem(rawTransport.code(), "transport code '" + transportCode + "' is not lower case words separated by '-'");
                }
                if ("test".equals(transportCode)) {
                    problem(rawTransport.code(), "the 'test' transport is supported by every driver for its tests and is not declared");
                    continue;
                }
                if (transports.stream().anyMatch(transport -> transport.code().equals(transportCode))) {
                    problem(rawTransport.code(), "transport '" + transportCode + "' is declared twice for '" + code + "'");
                    continue;
                }
                Integer port = null;
                if (rawTransport.port() != null) {
                    String portText = rawTransport.port().text();
                    if (!INTEGER.matcher(portText).matches() || portText.length() > 5
                        || Integer.parseInt(portText) < 1 || Integer.parseInt(portText) > 65535) {
                        problem(rawTransport.port(), "port '" + portText + "' is not a number from 1 to 65535");
                    } else {
                        port = Integer.parseInt(portText);
                    }
                }
                checkDriverHasLanguages(code, driverLanguages, rawTransport.deviations());
                List<Deviation> deviations = checkDeviations(rawTransport.deviations(), null);
                for (RawDeviation deviation : rawTransport.deviations()) {
                    if (deviation.kind().isWord("in")) {
                        problem(deviation.kind(), "a transport can only be 'not-in' or 'only' a language");
                    }
                }
                transports.add(new Transport(transportCode, port, deviations));
            }
            String defaultTransport = driver.defaultTransport() == null ? null : driver.defaultTransport().text();
            // The languages that have a default transport of their own ('in <language> default-transport ...').
            Set<String> ownDefaults = new HashSet<>();
            for (RawDeviation deviation : driver.deviations()) {
                if (!deviation.kind().isWord("in") || deviation.defaultTransport() == null) {
                    continue;
                }
                String language = deviation.languages().get(0).text();
                Token own = deviation.defaultTransport();
                ownDefaults.add(language);
                Transport transport = transports.stream()
                    .filter(candidate -> candidate.code().equals(own.text())).findFirst().orElse(null);
                if (transport == null) {
                    problem(own, "default transport '" + own.text() + "' of " + language + " is not one of the transports of '" + code + "'");
                } else if (!transport.isIn(language)) {
                    problem(own, "default transport '" + own.text() + "' of " + language + " is not available in " + language);
                } else if (own.text().equals(defaultTransport)) {
                    problem(own, "'" + own.text() + "' is the default transport of '" + code + "' anyway; leave the 'in' out");
                }
            }
            Transport declaredDefault = defaultTransport == null ? null : transports.stream()
                .filter(transport -> transport.code().equals(defaultTransport)).findFirst().orElse(null);
            if (defaultTransport != null && declaredDefault == null) {
                problem(driver.defaultTransport(), "default transport '" + defaultTransport + "' is not one of the transports of '" + code + "'");
            } else if (declaredDefault != null && driverLanguages.stream()
                .anyMatch(language -> !ownDefaults.contains(language) && !declaredDefault.isIn(language))) {
                problem(driver.defaultTransport(), "default transport '" + defaultTransport + "' is not available in every language that has '" + code + "'"
                    + " (a language can have its own: '[in <language> default-transport <code> reason ...]')");
            }
            Driver result = new Driver(code, defaultTransport, List.copyOf(options.values()), List.copyOf(transports),
                driverDeviations);
            resolved.put(code, result);
            return result;
        }

        private Option checkOption(RawOption raw) {
            String name = raw.name().text();
            int problemsBefore = problems.size();
            if (!OPTION_NAME.matcher(name).matches()) {
                problem(raw.name(), "option name '" + name + "' is not lower case words separated by '-' or '.'");
            }
            Type type = Type.of(raw.type().text()).orElse(null);
            if (type == null) {
                problem(raw.type(), "unknown type '" + raw.type().text() + "', expected boolean, int, long, double, string, file, duration or enum");
                return null;
            }
            if (type == Type.DURATION && !name.endsWith("-ms")) {
                problem(raw.name(), "a duration is given in milliseconds, so its name ends in '-ms'");
            }
            String enumName = raw.enumName() == null ? null : raw.enumName().text();
            if (enumName != null && !ENUM_NAME.matcher(enumName).matches()) {
                problem(raw.enumName(), "enum type '" + enumName + "' is not an upper camel case name");
            }
            List<String> values = texts(raw.values());
            checkUnique(raw.values(), "value");
            if (type == Type.ENUM) {
                checkEnumValues(raw.values());
            }
            Range range = null;
            if (raw.range() != null) {
                range = checkRange(raw.range(), type);
            }
            if (raw.defaultValue() != null) {
                if (raw.required()) {
                    problem(raw.defaultValue(), "a required option has no default");
                }
                if (type == Type.FILE) {
                    problem(raw.defaultValue(), "a file option has no default");
                }
                checkValue(raw.defaultValue(), type, values, range);
            }
            if (raw.since() != null && !VERSION.matcher(raw.since().text()).matches()) {
                problem(raw.since(), "'since' is a release such as '1.1.0', found '" + raw.since().text() + "'");
            }
            if (raw.doc().isEmpty()) {
                problem(raw.name(), "option '" + name + "' has no 'doc': every option is documented");
            }
            if (raw.secret() && type != Type.STRING && type != Type.FILE) {
                problem(raw.name(), "only a string or a file can be a secret");
            }
            List<Deviation> deviations = checkDeviations(raw.deviations(), new OptionContext(type, values, range,
                raw.defaultValue() == null ? null : raw.defaultValue().text(), raw.required()));
            if (problems.size() > problemsBefore) {
                return null;
            }
            return new Option(name, type, enumName, values, raw.defaultValue() == null ? null : raw.defaultValue().text(),
                raw.required(), raw.secret(), raw.since() == null ? null : raw.since().text(), range,
                texts(raw.doc()), deviations);
        }

        /**
         * A deviation of an option or transport can only name a language that has the driver: anything it said about
         * another language would never reach generated code.
         */
        private void checkDriverHasLanguages(String code, List<String> driverLanguages, List<RawDeviation> deviations) {
            for (RawDeviation deviation : deviations) {
                for (Token language : deviation.languages()) {
                    if (languages.contains(language.text()) && !driverLanguages.contains(language.text())) {
                        problem(language, "'" + language.text() + "' does not have driver '" + code
                            + "', so nothing in it can say how it behaves there");
                    }
                }
            }
        }

        private record OptionContext(Type type, List<String> values, Range range, String defaultValue,
                                     boolean required) {
        }

        private List<Deviation> checkDeviations(List<RawDeviation> rawDeviations, OptionContext option) {
            List<Deviation> deviations = new ArrayList<>();
            Set<String> mentioned = new HashSet<>();
            boolean hasOnly = false;
            boolean hasNotIn = false;
            for (RawDeviation raw : rawDeviations) {
                Deviation.Kind kind = switch (raw.kind().text()) {
                    case "not-in" -> Deviation.Kind.NOT_IN;
                    case "only" -> Deviation.Kind.ONLY;
                    default -> Deviation.Kind.IN;
                };
                hasOnly |= kind == Deviation.Kind.ONLY;
                hasNotIn |= kind == Deviation.Kind.NOT_IN;
                for (Token language : raw.languages()) {
                    if (!languages.contains(language.text())) {
                        problem(language, "'" + language.text() + "' is not in the 'languages' of this file, so nothing here can say how it behaves");
                    } else if (!mentioned.add(kind + language.text())) {
                        problem(language, "'" + language.text() + "' is named twice in '" + raw.kind().text() + "'");
                    }
                }
                if (raw.reason().text().isBlank()) {
                    problem(raw.reason(), "every deviation says why: the reason is shown to users");
                }
                if (kind == Deviation.Kind.IN && option != null) {
                    List<String> values = texts(raw.values());
                    if (!values.isEmpty() && option.values().isEmpty()) {
                        problem(raw.kind(), "only an option with values (an enum or a string with values) can have other values");
                    }
                    checkUnique(raw.values(), "value");
                    if (option.type() == Type.ENUM) {
                        checkEnumValues(raw.values());
                    }
                    List<String> effectiveValues = values.isEmpty() ? option.values() : values;
                    if (raw.defaultValue() != null) {
                        if (option.required()) {
                            problem(raw.defaultValue(), "a required option has no default");
                        }
                        if (option.type() == Type.FILE) {
                            problem(raw.defaultValue(), "a file option has no default");
                        }
                        checkValue(raw.defaultValue(), option.type(), effectiveValues, option.range());
                    } else if (!values.isEmpty() && option.defaultValue() != null && !values.contains(option.defaultValue())) {
                        problem(raw.kind(), "the default '" + option.defaultValue() + "' is not one of the values of '"
                            + raw.languages().get(0).text() + "'; give that language its own 'default'");
                    }
                }
                String defaultValue = raw.defaultValue() == null ? null : raw.defaultValue().text();
                if (raw.defaultTransport() != null) {
                    if (option != null) {
                        problem(raw.defaultTransport(), "only a driver has a default transport");
                    } else {
                        // A driver's 'in': the language's own default transport.
                        defaultValue = raw.defaultTransport().text();
                    }
                }
                deviations.add(new Deviation(kind, texts(raw.languages()), texts(raw.values()), defaultValue,
                    raw.reason().text()));
            }
            if (hasOnly && hasNotIn) {
                problem(rawDeviations.get(0).kind(), "'only' and 'not-in' do not mix: say which languages have it, or which do not");
            }
            for (RawDeviation raw : rawDeviations) {
                if (raw.kind().isWord("in") && !Deviation.isIn(deviations, raw.languages().get(0).text())) {
                    problem(raw.kind(), "'in " + raw.languages().get(0).text() + "' describes a language that does not have it");
                }
            }
            if (!rawDeviations.isEmpty() && languages.stream().noneMatch(language -> Deviation.isIn(deviations, language))) {
                problem(rawDeviations.get(0).kind(), "no language is left that has it");
            }
            return deviations;
        }

        private void checkEnumValues(List<Token> values) {
            for (Token value : values) {
                if (!ENUM_VALUE.matcher(value.text()).matches()) {
                    problem(value, "enum value '" + value.text() + "' is not a name of letters, digits and '_'");
                }
            }
        }

        private Range checkRange(Token token, Type type) {
            if (!type.isInteger()) {
                problem(token, "only an int, a long or a duration has a range");
                return null;
            }
            Matcher matcher = RANGE.matcher(token.text());
            if (!matcher.matches()) {
                problem(token, "a range is 'min..max', either end may be left out; found '" + token.text() + "'");
                return null;
            }
            Long min = parseLong(matcher.group(1));
            Long max = parseLong(matcher.group(2));
            if ((matcher.group(1) != null && min == null) || (matcher.group(2) != null && max == null)
                || (min != null && (min < type.minimum() || min > type.maximum()))
                || (max != null && (max < type.minimum() || max > type.maximum()))) {
                problem(token, "range '" + token.text() + "' does not fit a " + type.keyword());
                return null;
            }
            if (min != null && max != null && min > max) {
                problem(token, "range '" + token.text() + "' is empty");
                return null;
            }
            return new Range(min, max);
        }

        private void checkValue(Token token, Type type, List<String> values, Range range) {
            String value = token.text();
            switch (type) {
                case BOOLEAN -> {
                    if (!value.equalsIgnoreCase("true") && !value.equalsIgnoreCase("false")) {
                        problem(token, "a boolean is 'true' or 'false', found '" + value + "'");
                    }
                }
                case INT, LONG, DURATION -> {
                    Long number = INTEGER.matcher(value).matches() ? parseLong(value) : null;
                    long min = (range != null && range.min() != null) ? range.min() : type.minimum();
                    long max = (range != null && range.max() != null) ? range.max() : type.maximum();
                    if (number == null || number < min || number > max) {
                        problem(token, "'" + value + "' is not a whole number from " + min + " to " + max);
                    }
                }
                case DOUBLE -> {
                    if (!DECIMAL.matcher(value).matches()) {
                        problem(token, "'" + value + "' is not a decimal number");
                    }
                }
                case ENUM -> {
                    if (!values.contains(value)) {
                        problem(token, "'" + value + "' is not one of " + values);
                    }
                }
                case STRING -> {
                    // A connection string may spell a value in any case; the default is written as it is listed,
                    // so every language starts from the same text.
                    if (!values.isEmpty() && !values.contains(value)) {
                        problem(token, "'" + value + "' is not one of " + values + ", written as listed");
                    }
                }
                case FILE -> {
                    // A path is a path.
                }
            }
        }

        private void checkUnique(List<Token> tokens, String what) {
            Set<String> seen = new HashSet<>();
            for (Token token : tokens) {
                if (!seen.add(token.text().toLowerCase(Locale.ROOT))) {
                    problem(token, what + " '" + token.text() + "' is listed twice");
                }
            }
        }

        private static Long parseLong(String text) {
            if (text == null) {
                return null;
            }
            try {
                return Long.parseLong(text);
            } catch (NumberFormatException e) {
                return null;
            }
        }

        private static List<String> texts(List<Token> tokens) {
            return tokens.stream().map(Token::text).toList();
        }

        private void problem(Token token, String message) {
            problems.add(new Problem(token.line(), token.column(), message));
        }
    }

}
