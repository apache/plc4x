---
name: regenerate-code
description: Use after changing an mspec, a code-generation template or generator, or a StaticHelper signature — regenerates the checked-in code of every affected language with the update-generated-code profiles and checks the diff before it is committed.
---
<!-- GENERATED from .agents/skills/regenerate-code/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Regenerate the checked-in code

Every language checks its generated code in; a normal build does **not** regenerate it. The
`update-generated-code` profile does (CI builds with it, so stale checked-in code shows up there as a diff
nobody committed). Run from the repository root with Java 21; each command also builds what the module needs
(`-am`), so it is a real build: run one language at a time.

## 1. Which languages

The `protocols` rule (`.agents/rules/protocols.md`) has the commands that list the languages generating a
protocol. A template change: every protocol of that language. An mspec grammar change: every language.

## 2. Removed or renamed types

The FreeMarker and Java generators write files but never delete them: a type removed or renamed in the mspec
leaves its old generated file behind, still compiled. Before regenerating, delete the generated files of that
protocol (only generated files: `tools/release-0-update-generated-code.sh` shows which ones are safe, e.g. it
keeps `StaticHelper.go` and `__init__.py`), then regenerate and let git show what came back. `plc4net`'s
generator replaces its `model/` directory itself.

## 3. Regenerate

```bash
./mvnw -P with-java,update-generated-code   -pl :plc4j-driver-<p> -am install -DskipTests   # Java, one driver
./mvnw -P with-go,update-generated-code     -pl :plc4go -am install -DskipTests             # Go, all protocols
./mvnw -P with-c,update-generated-code      -pl :plc4c -am install -DskipTests              # C
./mvnw -P with-python,update-generated-code  -pl :plc4py -am install -DskipTests             # Python
./mvnw -f plc4net/pom.xml -Pupdate-generated-code generate-sources                          # C#
./mvnw -f plc4net/pom.xml -Pcheck-generated-code generate-sources                           # C#: verify
```

With `-am`, the profile also reaches `protocols/bacnetip`, `knxnetip` and `opcua`, which regenerate parts of
their mspec from downloaded vendor data. A vendor-data change that is not part
of the task goes into a separate commit or is reverted, never mixed into the change.

## 4. Check the diff

```bash
git status --short -- plc4j/drivers/*/src/main/generated plc4go/protocols plc4c/generated-sources \
  plc4py/plc4py/protocols plc4net/drivers plc4go/assets/testing
```

- Every changed protocol is one you expected. An unrelated protocol changing means the template change has a
  side effect (or the checked-in code was already stale: say so in the PR, in a separate commit).
- Hand-written helpers still compile against the new API (`StaticHelper.*`, `*_static.c`, `*.Manual.cs`).
- Then run the tests of each touched language (`build-and-test` skill) and commit the regenerated files with the
  source change.
