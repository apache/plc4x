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
package org.apache.plc4x.java.utils.testutils.parserserializer;

import org.apache.plc4x.java.spi.buffers.api.Message;
import org.apache.plc4x.java.spi.buffers.api.MessageInput;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;
import org.apache.plc4x.java.spi.buffers.asciiboxbased.utils.ascii.AsciiBoxWriter;
import org.apache.plc4x.java.spi.buffers.asciiboxbased.utils.hex.Hex;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.buffers.xmlbased.WriteBufferXmlBased;
import org.apache.plc4x.java.utils.testutils.XmlTestsuiteLoader;
import org.apache.plc4x.java.utils.testutils.parserserializer.exceptions.ParserSerializerTestsuiteException;
import org.apache.plc4x.java.utils.testutils.parserserializer.model.ParserSerializerTestsuite;
import org.apache.plc4x.java.utils.testutils.parserserializer.model.Testcase;
import org.apache.plc4x.java.utils.testutils.utils.dom4j.LocationAwareDocumentFactory;
import org.apache.plc4x.java.utils.testutils.utils.dom4j.LocationAwareElement;
import org.apache.plc4x.java.utils.testutils.utils.dom4j.LocationAwareSAXReader;
import org.apache.plc4x.java.utils.testutils.utils.hex.HexDiff;
import org.apache.plc4x.java.utils.testutils.utils.migration.MessageResolver;
import org.apache.plc4x.java.utils.testutils.utils.migration.MessageValidatorAndMigrator;
import org.apache.plc4x.java.utils.testutils.utils.xml.XmlHelper;
import org.dom4j.Document;
import org.dom4j.DocumentException;
import org.dom4j.Element;
import org.dom4j.QName;
import org.dom4j.io.SAXReader;
import org.junit.jupiter.api.Assertions;
import org.junit.jupiter.api.Assumptions;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.TestFactory;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.lang.reflect.InvocationTargetException;
import java.time.Duration;
import java.util.*;

import static org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption.WithByteOrder;
import static org.apache.plc4x.java.spi.utils.StaticHelper.DECODE_HEX;
import static org.apache.plc4x.java.spi.utils.StaticHelper.ENCODE_HEX;

/**
 * Parses every prefix of every reference message of a testsuite, requiring each one to fail, if it
 * fails, with a {@link BufferException} rather than with an unchecked exception. See
 * {@link #getTruncationTests()}. It also parses the testsuite's rejected testcases, input every
 * parser must refuse with an error; see {@link #getRejectedTestcaseTests()}.
 * <p>
 * This is separate from {@link ParserSerializerTestsuiteRunner} so that a protocol whose reference
 * xml has drifted can still be held to it: the two answer different questions, and the corpus is
 * useful for this one whether or not it still describes what the parser produces.
 */
public class ParserTruncationTestsuiteRunner extends XmlTestsuiteLoader {

    private static final Logger LOGGER = LoggerFactory.getLogger(ParserTruncationTestsuiteRunner.class);

    /**
     * How long a rejected testcase may take to be refused. Its input is a few bytes; a parser that has
     * not given up after this long is looping, and the test fails instead of hanging the build.
     */
    public static final Duration REJECTION_TIMEOUT = Duration.ofSeconds(10);

    protected final Set<String> ignoredTestCases = new HashSet<>();

    public ParserTruncationTestsuiteRunner(String testsuiteDocument, String... ignoredTestCases) {
        super(testsuiteDocument);
        Collections.addAll(this.ignoredTestCases, ignoredTestCases);
    }

    /**
     * Parses every prefix of every reference message and requires each one to fail, if it fails, with
     * a {@link BufferException} rather than with an unchecked exception.
     * <p>
     * The remote end decides where a message ends: a datagram can arrive short and a stream can be
     * closed mid-message, so every prefix of a well formed message is something a driver can be
     * handed. Truncation is worth exercising in particular because a field read that runs out of
     * bytes is reported as an absent optional rather than as a failure, so anything deriving a value
     * from that field sees it unset in a case the surrounding condition says cannot happen. An
     * unchecked exception from there escapes the receive path's error handling entirely.
     * <p>
     * Whether a prefix parses is left open - a truncated message may legitimately parse into a
     * smaller one. Only the manner of failure is asserted.
     */
    @TestFactory
    public Iterable<DynamicTest> getTruncationTests() throws ParserSerializerTestsuiteException {
        ParserSerializerTestsuite testSuite = parseTestsuite();
        List<DynamicTest> dynamicTests = new LinkedList<>();
        for (Testcase testcase : testSuite.testcases()) {
            String testcaseName = testcase.getName();
            String testcaseLabel = testSuite.name() + ": " + testcaseName + " truncated";
            dynamicTests.add(DynamicTest.dynamicTest(testcaseLabel, getSourceUri(testcase), () -> {
                    Assumptions.assumeFalse(() -> ignoredTestCases.contains(testcaseName), "Testcase " + testcaseName + " ignored");
                    runTruncations(testSuite, testcase);
                }
            ));
        }
        return dynamicTests;
    }

    private void runTruncations(ParserSerializerTestsuite testSuite, Testcase testcase) throws ParserSerializerTestsuiteException {
        byte[] testcaseRaw = testcase.getRaw();
        MessageInput<?> messageInput = MessageResolver.getMessageIOStaticLinked(
            testSuite.options(),
            testcase.getRootType(),
            testcase.getParserArguments()
        );

        // Up to and including the whole message, so the untruncated case is covered too.
        for (int length = 0; length <= testcaseRaw.length; length++) {
            byte[] truncated = Arrays.copyOf(testcaseRaw, length);
            ReadBufferByteBased readBuffer = new ReadBufferByteBased(truncated, WithByteOrder(testSuite.byteOrderName()));
            try {
                messageInput.parse(readBuffer);
            } catch (BufferException e) {
                // A message we cannot parse is allowed to be rejected - with a BufferException of the
                // parser's own, not with one the reflective parse call wrapped around something else.
                Throwable cause = parseFailureCause(e);
                if (!(cause instanceof BufferException)) {
                    throw new ParserSerializerTestsuiteException(String.format(
                        "Parsing %s truncated to %d of %d bytes (%s) failed with %s",
                        testcase.getName(), length, testcaseRaw.length, ENCODE_HEX(truncated), cause), cause);
                }
            } catch (Exception | StackOverflowError e) {
                throw new ParserSerializerTestsuiteException(String.format(
                    "Parsing %s truncated to %d of %d bytes (%s) failed with %s",
                    testcase.getName(), length, testcaseRaw.length, ENCODE_HEX(truncated), e), e);
            }
        }
    }

    /**
     * Parses the input of every {@code rejected-testcase} of the testsuite and requires it to fail with a
     * {@link BufferException} within {@link #getRejectionTimeout()}. Such a testcase states that the bytes
     * are malformed for its root type (a count or length larger than the message, an element that
     * consumes nothing, a value wider than its type allows): every language's parser must refuse them,
     * so a fix made in one language shows up here as a failing case in the others.
     * <p>
     * Returning a message fails the test, and so does an unchecked exception or an error (a
     * {@link StackOverflowError}, an {@link OutOfMemoryError}): the parser has to notice the problem,
     * not run into it.
     */
    @TestFactory
    public Iterable<DynamicTest> getRejectedTestcaseTests() throws ParserSerializerTestsuiteException {
        ParserSerializerTestsuite testSuite = parseTestsuite();
        List<DynamicTest> dynamicTests = new LinkedList<>();
        for (Testcase testcase : testSuite.rejectedTestcases()) {
            String testcaseName = testcase.getName();
            String testcaseLabel = testSuite.name() + ": " + testcaseName + " rejected";
            dynamicTests.add(DynamicTest.dynamicTest(testcaseLabel, getSourceUri(testcase), () -> {
                    Assumptions.assumeFalse(() -> ignoredTestCases.contains(testcaseName), "Testcase " + testcaseName + " ignored");
                    runRejected(testSuite, testcase);
                }
            ));
        }
        return dynamicTests;
    }

    private void runRejected(ParserSerializerTestsuite testSuite, Testcase testcase) throws ParserSerializerTestsuiteException {
        byte[] raw = testcase.getRaw();
        MessageInput<?> messageInput = MessageResolver.getMessageIOStaticLinked(
            testSuite.options(),
            testcase.getRootType(),
            testcase.getParserArguments()
        );
        Duration timeout = getRejectionTimeout();
        Throwable failure = Assertions.assertTimeoutPreemptively(timeout, () -> {
            ReadBufferByteBased readBuffer = new ReadBufferByteBased(raw, WithByteOrder(testSuite.byteOrderName()));
            try {
                Object message = messageInput.parse(readBuffer);
                return new ParserSerializerTestsuiteException(String.format(
                    "%s (%s) must be rejected, but parsed into %s", testcase.getName(), ENCODE_HEX(raw), message));
            } catch (BufferException e) {
                // Only an error from the parser itself counts: the resolver throws a BufferException of its
                // own before calling the parser (wrong number or type of parser-arguments).
                if (!(e.getCause() instanceof InvocationTargetException)) {
                    return new ParserSerializerTestsuiteException(String.format(
                        "%s could not be handed to the parser: %s", testcase.getName(), e.getMessage()), e);
                }
                Throwable cause = parseFailureCause(e);
                if (cause instanceof BufferException) {
                    LOGGER.info("{} was rejected: {}", testcase.getName(), cause.getMessage());
                    return null;
                }
                return cause;
            } catch (Exception | Error e) {
                return e;
            }
        }, () -> String.format("%s (%s) was neither parsed nor rejected within %s",
            testcase.getName(), ENCODE_HEX(raw), timeout));
        if (failure instanceof ParserSerializerTestsuiteException e) {
            throw e;
        }
        if (failure != null) {
            throw new ParserSerializerTestsuiteException(String.format(
                "%s (%s) must be rejected with a BufferException, but failed with %s",
                testcase.getName(), ENCODE_HEX(raw), failure), failure);
        }
    }

    /**
     * @return how long a rejected testcase may take to be refused, {@link #REJECTION_TIMEOUT}
     */
    protected Duration getRejectionTimeout() {
        return REJECTION_TIMEOUT;
    }

    /**
     * The test suites parse through a reflective call of the generated {@code staticParse}, which wraps
     * whatever the parser throws into a {@link BufferException}. This returns what the parser threw.
     *
     * @param e the exception parsing ended with
     * @return the throwable the parser threw itself
     */
    static Throwable parseFailureCause(BufferException e) {
        if (e.getCause() instanceof InvocationTargetException invocationTargetException
            && invocationTargetException.getCause() != null) {
            return invocationTargetException.getCause();
        }
        return e;
    }

    protected ParserSerializerTestsuite parseTestsuite() throws ParserSerializerTestsuiteException {
        try {
            SAXReader reader = new LocationAwareSAXReader();
            reader.setDocumentFactory(new LocationAwareDocumentFactory());
            Document document = reader.read(testsuiteDocumentXml);
            Element testsuiteXml = document.getRootElement();
            String byteOrderName = testsuiteXml.attributeValue("byteOrder", "BIG_ENDIAN");
            String testsuiteName = testsuiteXml.element(new QName("name")).getStringValue();
            String protocolName = testsuiteXml.element(new QName("protocol-name")).getStringValue();
            String outputFlavor = testsuiteXml.element(new QName("output-flavor")).getStringValue();

            Element optionsElement = testsuiteXml.element(new QName("options"));
            Map<String, String> options = new HashMap<>(XmlHelper.parseParameters(optionsElement));
            options.put("protocol-name", protocolName);
            options.put("output-flavor", outputFlavor);

            List<Testcase> testcases = new ArrayList<>();
            for (Element testcaseXml : testsuiteXml.elements(new QName("testcase"))) {
                testcases.add(parseTestcase(testcaseXml, testsuiteName, protocolName, outputFlavor));
            }
            // Input that must not parse: a testcase without reference xml.
            List<Testcase> rejectedTestcases = new ArrayList<>();
            for (Element testcaseXml : testsuiteXml.elements(new QName("rejected-testcase"))) {
                rejectedTestcases.add(parseTestcase(testcaseXml, testsuiteName, protocolName, outputFlavor));
            }
            LOGGER.info(String.format("Found %d testcases and %d rejected testcases.", testcases.size(), rejectedTestcases.size()));
            return new ParserSerializerTestsuite(testsuiteName, testcases, byteOrderName, options, rejectedTestcases);
        } catch (DocumentException e) {
            throw new ParserSerializerTestsuiteException("Error parsing testsuite xml", e);
        }
    }

    private static Testcase parseTestcase(Element testcaseXml, String testsuiteName, String protocolName, String outputFlavor) {
        Element nameElement = testcaseXml.element(new QName("name"));
        Element descriptionElement = testcaseXml.element(new QName("description"));
        Element rawElement = testcaseXml.element(new QName("raw"));
        Element rootTypeElement = testcaseXml.element(new QName("root-type"));
        Element parserArgumentsElement = testcaseXml.element(new QName("parser-arguments"));
        Element xmlElement = testcaseXml.element(new QName("xml"));

        String name = nameElement.getTextTrim();
        String description = (descriptionElement != null) ? descriptionElement.getTextTrim() : null;
        byte[] raw = DECODE_HEX(rawElement.getTextTrim());
        String rootType = rootTypeElement.getTextTrim();

        // Parse additional parser arguments.
        List<String> parserArguments = new LinkedList<>();
        if (parserArgumentsElement != null) {
            for (Element element : parserArgumentsElement.elements()) {
                parserArguments.add(element.getTextTrim());
            }
        }
        Testcase testcase = new Testcase(testsuiteName, protocolName, outputFlavor, name, description, raw, rootType, parserArguments, xmlElement);
        if (testcaseXml instanceof LocationAwareElement) {
            // pass source location to test
            testcase.setLocation(((LocationAwareElement) testcaseXml).getLocation());
        }
        return testcase;
    }
}
