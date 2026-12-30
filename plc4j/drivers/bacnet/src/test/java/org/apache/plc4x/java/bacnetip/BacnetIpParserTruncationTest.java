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

package org.apache.plc4x.java.bacnetip;

import org.apache.plc4x.java.utils.testutils.parserserializer.ParserTruncationTestsuiteRunner;

/**
 * Only the truncation half of the testsuite: the reference xml of this protocol has drifted from
 * what the parser produces, so {@link org.apache.plc4x.java.utils.testutils.parserserializer.ParserSerializerTestsuiteRunner}
 * cannot be used here yet - but the reference messages are still the corpus this needs.
 */
public class BacnetIpParserTruncationTest extends ParserTruncationTestsuiteRunner {

    public BacnetIpParserTruncationTest() {
        super("/protocols/bacnet/ParserSerializerTestsuite.xml",
            // Open: plc4j reads an enumerated value of 5 to 8 bytes into a long (StaticHelper.readEnumGeneric),
            // plc4go refuses one longer than 4 bytes.
            "property identifier enumerated value of 5 bytes");
    }

}
