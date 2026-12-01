---
paths: "plc4j/**"
applyTo: "plc4j/**"
---
<!-- GENERATED from .agents/rules/plc4j.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
<!--
  Licensed to the Apache Software Foundation (ASF) under one
  or more contributor license agreements.  See the NOTICE file
  distributed with this work for additional information
  regarding copyright ownership.  The ASF licenses this file
  to you under the Apache License, Version 2.0 (the
  "License"); you may not use this file except in compliance
  with the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing,
  software distributed under the License is distributed on an
  "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
  KIND, either express or implied.  See the License for the
  specific language governing permissions and limitations
  under the License.
  -->

# plc4j (Java)

- **Generated code:** `plc4j/drivers/<p>/src/main/generated/` (the `readwrite` packages), produced by the driver's
  `update-generated-code` profile. Never edit it; hand-written code (`StaticHelper.java`, the driver, its
  configuration) lives in `src/main/java/`.
- **Build and test one driver:** `./mvnw -P with-java -pl :plc4j-driver-<p> -am install` (`build-and-test` skill).
  The test suites from `protocols/<p>` run through `ParserSerializerTestsuiteRunner` and `DriverTestsuiteRunner`
  test classes. CI adds `-P enable-all-checks`, which also runs the code-generation tests and JUnit tests tagged
  `require-all-tests` that a local build skips.
- **Coverage gate:** `jacoco` `check-coverage` (phase `verify`) fails a module below its minimum instruction
  coverage (80% in `plc4j/pom.xml`, some modules override it) or with a class no test touches. A new class comes
  with its test.
- **Connection parameters** are `@ConfigurationParameter` fields on the driver's configuration class. They are the
  reference for other languages: `plc4go/tests/configparity` reads them from these sources and fails when a Go
  driver does not accept a name. A new or renamed parameter needs the matching change in every other language
  that ships the driver (AGENTS.md, "covers every language"). The configuration tables on the website
  (`website/asciidoc/modules/users/partials/<p>.adoc`) are generated from these annotations by
  `./mvnw -P with-java site -pl :plc4j-driver-all`.
- **New driver:** register it in `src/main/resources/META-INF/services/org.apache.plc4x.java.api.PlcDriver` and
  in `plc4j/drivers/all/pom.xml` (its comment says how a driver not yet marked supported is listed).
- Java 21 (`java.version` in the root `pom.xml`); the enforcer checks dependency convergence and duplicate classes.
