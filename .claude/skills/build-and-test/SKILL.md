---
name: build-and-test
description: Use when building or testing PLC4X code — the Maven wrapper commands per language (plc4j, plc4go, plc4c, plc4net, plc4py), how to scope a build to one module, run a single test, and run the license (RAT) check.
---
<!-- GENERATED from .agents/skills/build-and-test/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Build and test

Always `./mvnw` (Maven 4, version pinned in `.mvn/wrapper/maven-wrapper.properties`) with Java 21. The
`prerequisite-check` at the start of every build reports a missing toolchain for the active profiles; toolchain
setup: `website/asciidoc/modules/developers/pages/preparing/`. Scope every build to what you changed: an
all-language build takes long and needs every toolchain; CI runs it.

| Language | Build and test one module                                   | Quick loop after the first build                          |
|----------|-------------------------------------------------------------|-----------------------------------------------------------|
| Java     | `./mvnw -P with-java -pl :plc4j-driver-<p> -am install`     | `./mvnw -P with-java -pl :plc4j-driver-<p> test -Dtest=<Class>` |
| Go       | `./mvnw -P with-go -pl :plc4go -am install`                 | `cd plc4go && go test ./internal/<p>/... ./protocols/<p>/...` |
| C        | `./mvnw -P with-c -pl :plc4c -am install`                   | (rerun the Maven command; CMake builds incrementally)      |
| C#       | `./mvnw -P with-dotnet -pl :plc4net -am install`            | `dotnet test plc4net/plc4net.sln`                          |
| Python   | `./mvnw -P with-python -pl :plc4py -am install`             | `cd plc4py && venv/bin/python -m pytest tests/unit/<path>` |
| mspec / generator | `./mvnw -pl :plc4x-protocols-<dir> -am install`    | `-P enable-all-checks` also runs the code-generation tests |

- `-am` builds the modules the target depends on (code generation, the protocol); after one successful run,
  `-o` (offline) saves the dependency checks.
- A Java test filter with `-am` needs `-Dsurefire.failIfNoSpecifiedTests=false`.
- CI adds `-P enable-all-checks` (all test groups, code-generation tests) and `update-generated-code`; run them
  locally before calling a protocol change done.
- `-DskipTests` is for regenerating code only. A result is reported as it is: name the commands run, failing
  tests with their output, and what was not run (e.g. no C toolchain).
- **License check:** RAT runs in phase `test` of every module. For new files only: build the module, or run
  `./mvnw -N apache-rat:check` at the root for the files outside any language module.
