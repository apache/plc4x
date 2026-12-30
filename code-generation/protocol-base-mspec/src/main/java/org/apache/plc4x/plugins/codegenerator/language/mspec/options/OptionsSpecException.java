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

import java.util.List;

/**
 * An options file that cannot be used: a syntax error, or a declaration that contradicts itself. Every problem
 * names the file, line and column ({@code modbus.options:12:5: ...}), as the mspec parser does.
 */
public class OptionsSpecException extends RuntimeException {

    /**
     * One problem.
     *
     * @param line    the line, counted from 1
     * @param column  the column, counted from 1
     * @param message what is wrong
     */
    public record Problem(int line, int column, String message) {
    }

    private final String sourceName;

    private final List<Problem> problems;

    public OptionsSpecException(String sourceName, List<Problem> problems) {
        super(buildMessage(sourceName, problems));
        this.sourceName = sourceName;
        this.problems = List.copyOf(problems);
    }

    public String getSourceName() {
        return sourceName;
    }

    public List<Problem> getProblems() {
        return problems;
    }

    private static String buildMessage(String sourceName, List<Problem> problems) {
        StringBuilder message = new StringBuilder()
            .append(problems.size())
            .append(problems.size() == 1 ? " problem in " : " problems in ")
            .append(sourceName)
            .append(':');
        for (Problem problem : problems) {
            message.append(System.lineSeparator())
                .append(sourceName).append(':').append(problem.line()).append(':').append(problem.column())
                .append(": ").append(problem.message());
        }
        return message.toString();
    }

}
