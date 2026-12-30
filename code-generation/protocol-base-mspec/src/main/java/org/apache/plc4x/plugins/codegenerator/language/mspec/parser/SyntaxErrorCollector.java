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
package org.apache.plc4x.plugins.codegenerator.language.mspec.parser;

import org.antlr.v4.runtime.BaseErrorListener;
import org.antlr.v4.runtime.Parser;
import org.antlr.v4.runtime.RecognitionException;
import org.antlr.v4.runtime.Recognizer;

import java.util.ArrayList;
import java.util.List;

/**
 * Collects the syntax errors of a lexer and a parser instead of printing them to stderr (ANTLR's default), so a
 * source that does not match the grammar fails instead of being parsed from a recovered tree.
 */
public class SyntaxErrorCollector extends BaseErrorListener {

    private final String sourceName;

    private final List<MspecSyntaxException.SyntaxError> errors = new ArrayList<>();

    public SyntaxErrorCollector(String sourceName) {
        this.sourceName = sourceName;
    }

    /**
     * Replaces the default console listeners of the lexer and the parser with this collector.
     */
    public void attachTo(Recognizer<?, ?> lexer, Parser parser) {
        lexer.removeErrorListeners();
        lexer.addErrorListener(this);
        parser.removeErrorListeners();
        parser.addErrorListener(this);
    }

    @Override
    public void syntaxError(Recognizer<?, ?> recognizer, Object offendingSymbol, int line, int charPositionInLine,
                            String msg, RecognitionException e) {
        errors.add(new MspecSyntaxException.SyntaxError(line, charPositionInLine + 1, msg));
    }

    /**
     * @throws MspecSyntaxException listing every collected error, if there is one
     */
    public void throwIfAny() {
        if (!errors.isEmpty()) {
            throw new MspecSyntaxException(sourceName, errors);
        }
    }

}
