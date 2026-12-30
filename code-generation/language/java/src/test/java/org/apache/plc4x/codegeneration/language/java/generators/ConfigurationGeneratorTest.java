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
package org.apache.plc4x.codegeneration.language.java.generators;

import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsParser;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Map;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

import static org.junit.jupiter.api.Assertions.assertEquals;

/**
 * Every option of a specification carries {@code @Specified} with the range and the values PLC4J reads it with, so
 * {@code ConfigurationFactory} refuses what PLC4Go's generated parser refuses.
 */
class ConfigurationGeneratorTest {

    private static final String SPEC = """
        [languages plc4j plc4go]
        [options demo-tcp default-transport tcp
            [option 'timeout-ms' duration default '10' range '1..' doc 'A duration from 1.']
            [option 'unit' int default '1' range '0..255' doc 'An int with a range.']
            [option 'big' long range '-5000000000..5000000000' doc 'A long whose range goes past an int.']
            [option 'small' long range '..-2147483648' doc 'Open at the start, closed at the smallest int.']
            [option 'plain' int doc 'An int without a range.']
            [option 'flag' boolean default 'false' doc 'A boolean.']
            [option 'name' string doc 'Any text.']
            [option 'level' string values 'low' 'high' default 'low' doc 'A string with values.'
                [in plc4j values 'low' 'high' 'max' reason 'plc4j also has a maximum']]
            [option 'single' string values 'only' doc 'One value.']
            [option 'choice' string values 'a' 'b' doc 'Other values in Go only.'
                [in plc4go values 'a' 'b' 'c' reason 'plc4go also has c']]
            [option 'mode' enum DemoMode values 'FAST' 'SAFE' default 'SAFE' doc 'An enum.']
            [option 'go-only' int range '0..1' doc 'Not in Java.' [only plc4go reason 'Go only']]
            [option 'tcp.window' int default '4' range '1..64' doc 'An option of the tcp transport.']
            [transport tcp port '502']
        ]
        """;

    @TempDir
    Path outputDir;

    private String generated(String className) throws Exception {
        OptionsSpec spec = new OptionsParser().parse(SPEC, "demo.options");
        new ConfigurationGenerator(outputDir.toFile(), "demo", Map.of("DemoMode", "org.example.DemoMode"),
            Map.of("demo-tcp", "org.example.demo"), Map.of(), Map.of()).generate(spec);
        return Files.readString(outputDir.resolve("org/example/demo/" + className + ".java"), StandardCharsets.UTF_8);
    }

    /**
     * The {@code @Specified} annotation of the field of an option, on one line, or {@code null} when there is none.
     */
    private static String specifiedOf(String source, String option) {
        Matcher matcher = Pattern.compile("@ConfigurationParameter\\(\"" + Pattern.quote(option)
            + "\"\\)\\s*(@Specified(\\([^)]*\\))?)?").matcher(source);
        if (!matcher.find()) {
            throw new AssertionError("no field for " + option + " in\n" + source);
        }
        // JavaPoet writes an annotation with several members one member per line.
        return matcher.group(1) == null ? null
            : matcher.group(1).replaceAll("\\(\\s+", "(").replaceAll(",\\s+", ", ").replaceAll("\\s+\\)", ")");
    }

    @Test
    void writesTheRangeOfANumberAsSpecified() throws Exception {
        String source = generated("DemoTcpConfiguration");

        assertEquals("@Specified(min = 1)", specifiedOf(source, "timeout-ms"));
        assertEquals("@Specified(min = 0, max = 255)", specifiedOf(source, "unit"));
        assertEquals("@Specified(min = -5000000000L, max = 5000000000L)", specifiedOf(source, "big"));
        assertEquals("@Specified(max = -2147483648)", specifiedOf(source, "small"));
        // Without a range the field's type is the limit, as the type is Go's.
        assertEquals("@Specified", specifiedOf(source, "plain"));
    }

    @Test
    void marksEveryOptionAlsoOneWithoutRule() throws Exception {
        String source = generated("DemoTcpConfiguration");

        assertEquals("@Specified", specifiedOf(source, "flag"));
        assertEquals("@Specified", specifiedOf(source, "name"));
    }

    @Test
    void writesTheValuesPlc4jReads() throws Exception {
        String source = generated("DemoTcpConfiguration");

        // 'in plc4j values' gives Java its own values; 'in plc4go values' does not reach it.
        assertEquals("@Specified(values = {\"low\", \"high\", \"max\"})", specifiedOf(source, "level"));
        assertEquals("@Specified(values = \"only\")", specifiedOf(source, "single"));
        assertEquals("@Specified(values = {\"a\", \"b\"})", specifiedOf(source, "choice"));
        assertEquals("@Specified(values = {\"FAST\", \"SAFE\"})", specifiedOf(source, "mode"));
    }

    @Test
    void marksTheOptionOfATransportOnItsConfiguration() throws Exception {
        assertEquals("@Specified(min = 1, max = 64)", specifiedOf(generated("DemoTcpTcpTransportConfiguration"), "window"));
    }
}
