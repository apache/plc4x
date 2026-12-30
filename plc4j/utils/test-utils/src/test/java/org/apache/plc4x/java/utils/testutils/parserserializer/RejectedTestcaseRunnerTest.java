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

import org.apache.plc4x.java.utils.testutils.parserserializer.exceptions.ParserSerializerTestsuiteException;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.Test;
import org.opentest4j.AssertionFailedError;
import org.opentest4j.TestAbortedException;

import java.time.Duration;
import java.util.HashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;

/**
 * The rejected testcases of a parser testsuite: input every parser must refuse with an error.
 */
class RejectedTestcaseRunnerTest {

    private static final String SUITE = "/protocols/rejecttest/ParserSerializerTestsuite.xml";

    /** The runner with a short timeout, so that the case that hangs does not hold up the build. */
    private static class Runner extends ParserTruncationTestsuiteRunner {
        Runner(String... ignoredTestCases) {
            super(SUITE, ignoredTestCases);
        }

        @Override
        protected Duration getRejectionTimeout() {
            return Duration.ofMillis(500);
        }
    }

    private static Map<String, DynamicTest> rejectedTests(ParserTruncationTestsuiteRunner runner) throws Exception {
        Map<String, DynamicTest> tests = new HashMap<>();
        for (DynamicTest test : runner.getRejectedTestcaseTests()) {
            tests.put(test.getDisplayName(), test);
        }
        return tests;
    }

    private static Throwable outcome(String name, String... ignoredTestCases) throws Exception {
        DynamicTest test = rejectedTests(new Runner(ignoredTestCases)).get("Rejected testcases: " + name + " rejected");
        assertNotNull(test, name);
        try {
            test.getExecutable().execute();
            return null;
        } catch (Throwable t) {
            return t;
        }
    }

    @Test
    void everyRejectedTestcaseBecomesATest() throws Exception {
        assertEquals(6, rejectedTests(new Runner()).size());
    }

    @Test
    void anInputThatNeverReachesTheParserFails() throws Exception {
        // The resolver refuses the parser arguments with a BufferException of its own; that is no rejection.
        Throwable failure = outcome("Wrong parser arguments");
        assertInstanceOf(ParserSerializerTestsuiteException.class, failure);
        assertTrue(failure.getMessage().contains("could not be handed to the parser"), failure.getMessage());
    }

    @Test
    void theRejectedTestcasesAreNotParsedAsMessages() throws Exception {
        // Only the one testcase with a reference message is truncated; the rejected ones have none.
        int truncationTests = 0;
        for (DynamicTest ignored : new Runner().getTruncationTests()) {
            truncationTests++;
        }
        assertEquals(1, truncationTests);
    }

    @Test
    void anInputThatIsRefusedPasses() throws Exception {
        assertNull(outcome("Refused"));
    }

    @Test
    void anInputThatParsesFails() throws Exception {
        Throwable failure = outcome("Parsed");
        assertInstanceOf(ParserSerializerTestsuiteException.class, failure);
        assertTrue(failure.getMessage().contains("must be rejected, but parsed"), failure.getMessage());
    }

    @Test
    void anUncheckedExceptionFails() throws Exception {
        // The reflective parse call wraps it into a BufferException; the runner looks through that.
        Throwable failure = outcome("Unchecked");
        assertInstanceOf(ParserSerializerTestsuiteException.class, failure);
        assertInstanceOf(IllegalStateException.class, failure.getCause());
    }

    @Test
    void aStackOverflowFails() throws Exception {
        Throwable failure = outcome("Stack overflow");
        assertInstanceOf(ParserSerializerTestsuiteException.class, failure);
        assertInstanceOf(StackOverflowError.class, failure.getCause());
    }

    @Test
    void anInputThatHangsFailsAfterTheTimeout() throws Exception {
        Throwable failure = outcome("Hangs");
        assertInstanceOf(AssertionFailedError.class, failure);
        assertTrue(failure.getMessage().contains("neither parsed nor rejected"), failure.getMessage());
    }

    @Test
    void anIgnoredTestcaseIsSkipped() throws Exception {
        assertInstanceOf(TestAbortedException.class, outcome("Parsed", "Parsed"));
    }

    @Test
    void aTestsuiteWithoutRejectedTestcasesHasNoSuchTests() throws Exception {
        ParserTruncationTestsuiteRunner runner = new ParserTruncationTestsuiteRunner("/protocols/rejecttest/NoRejectedTestcases.xml");
        assertFalse(runner.getRejectedTestcaseTests().iterator().hasNext());
        assertEquals(ParserTruncationTestsuiteRunner.REJECTION_TIMEOUT, runner.getRejectionTimeout());
    }

    @Test
    void aTruncationThatThrowsAnUncheckedExceptionFails() throws Exception {
        // The reflective parse call wraps the unchecked exception into a BufferException; the truncation
        // runner looks through that as well.
        DynamicTest test = new ParserTruncationTestsuiteRunner("/protocols/rejecttest/UncheckedWhenTruncated.xml")
            .getTruncationTests().iterator().next();
        ParserSerializerTestsuiteException failure = assertThrows(ParserSerializerTestsuiteException.class,
            () -> test.getExecutable().execute());
        assertInstanceOf(IllegalStateException.class, failure.getCause());
        assertTrue(failure.getMessage().contains("truncated to 1 of 2 bytes"), failure.getMessage());
    }

    @Test
    void parseFailureCauseKeepsAnExceptionThatWasNotWrapped() {
        org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException e =
            new org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException("plain");
        assertSame(e, ParserTruncationTestsuiteRunner.parseFailureCause(e));
    }
}
