---
name: change-protocol
description: Use when adding or changing a protocol field, type or enum in an mspec, a shared test suite, or a driver feature (connection-string parameter, tag syntax, data type, default) — carries the change through every language that implements the protocol, or records why a language is left out.
---
<!-- GENERATED from .agents/skills/change-protocol/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Change a protocol across languages

The failure this prevents: a protocol fixed or extended in one language stays broken or different in the others,
and nobody notices until a user mixes them. Read `.agents/rules/protocols.md` first.

## 1. Inventory

For the protocol name(s) from `protocols/<dir>/src/main/java/**/*Protocol.java` (`getName()`), fill this table
before changing anything; it goes into the PR body at the end.

| Language | Generates the model | Ships a driver | Hand-written code that uses the changed part |
|----------|---------------------|----------------|----------------------------------------------|
| plc4j    | pom `<protocolName>` | matrix         | `plc4j/drivers/<p>/src/main/java`           |
| plc4go   |                     |                | `plc4go/internal/<p>`                        |
| plc4c    |                     |                | `plc4c/drivers/<p>`                          |
| plc4net  | `generate_protocol_models.py` |      | `plc4net/drivers/<p>`                        |
| plc4py   |                     |                | `plc4py/plc4py/drivers/<p>`                  |

"Generates" comes from the commands in the `protocols` rule, "ships" from
`website/asciidoc/modules/users/pages/protocols/index.adoc`. Search every driver for the names you change.

## 2. Test first

- Parsing or serializing: add a case to `protocols/<dir>/src/test/resources/protocols/<dir>/ParserSerializerTestsuite.xml`,
  with bytes from a capture or a worked example (not invented to match the code). Every language that runs the
  suite now fails until it is fixed.
- Driver behaviour: `DriverTestsuite.xml` in the same place, or a unit test per language.
- Connection parameters: `plc4go/tests/configparity` already compares Go with plc4j's `@ConfigurationParameter`
  fields.

## 3. Change and regenerate

1. Change the mspec (or the template, or the driver feature in its reference language, usually plc4j).
2. Regenerate every language from the inventory (`regenerate-code` skill), deleting stale files first for a removed
   or renamed type.
3. Hand-written code per language: `STATIC_CALL` helpers, drivers using renamed types, tag parsers (array selection and
   type suffix are the same in every driver: `website/asciidoc/modules/users/pages/array-notation.adoc`), configuration classes.
4. Refresh `plc4go/assets/testing/` when a test suite changed (the Maven build of `plc4go` copies it).
5. Docs: the protocol page `website/asciidoc/modules/users/pages/protocols/<p>.adoc`, the matrix when a driver
   gains or loses a language, the generated configuration tables (`website` rule), `RELEASE_NOTES` for a
   user-visible or incompatible change.

## 4. Verify per language

Run the tests of every language in the inventory (`build-and-test` skill), not only the one you started with.
A language you cannot build locally (missing toolchain) is named in the PR body as "not run locally", and CI runs
it.

## 5. PR body

The inventory table with a last column: what this PR does for that language (regenerated / helper added / tests
run), or why nothing ("no driver for this protocol", "model only, no driver code uses the field",
"follow-up: #N"). An empty row is not allowed: reviewers check it against the diff.
