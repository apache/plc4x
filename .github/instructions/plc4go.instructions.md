---
paths: "plc4go/**"
applyTo: "plc4go/**"
---
<!-- GENERATED from .agents/rules/plc4go.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# plc4go (Go)

Module `github.com/apache/plc4x/plc4go` (`plc4go/go.mod`; Go version in `go.mod` and `go.version` in
`plc4go/pom.xml`). Public API in `pkg/api` (drivers registered in `pkg/api/drivers/drivers.go`), drivers in
`internal/<p>/`, shared runtime in `spi/`, cross-driver tests in `tests/`.

- **Three kinds of generated code, none edited by hand:**
  - `protocols/<p>/readwrite/` from the mspec (`update-generated-code` profile); `StaticHelper.go` and
    `StaticHelper_test.go` in it are hand-written;
  - `*_plc4xgen.go` and `stringer` output from `//go:generate` lines (`go generate ./...`);
  - `mocks_test.go` from mockery (`.mockery.yaml`).

  The Maven build of `plc4go` runs `go generate`, mockery, `go fmt`, `goimports-reviser` and `go vet`; commit
  what it changes.
- **Build tools** are in `tools.mod`, run as `go tool -modfile=tools.mod <tool>`; they stay out of `go.mod`.
- **Tests:** `cd plc4go && go test ./internal/<p>/... ./protocols/<p>/...` for one driver; the Maven build runs
  `gotestsum -- ./...`. The protocol test suites are read from the tracked copy in `assets/testing/`, which the
  Maven build refreshes from `protocols/` (`generate-resources`): after changing a suite in `protocols/`, run it
  and commit the refreshed copy.
- **Parameter parity:** `tests/configparity` extracts the connection parameters plc4j declares
  (`@ConfigurationParameter`) and fails when a Go driver does not read one. A new parameter in a Go driver that
  plc4j lacks, or the reverse, is a cross-language change (AGENTS.md).
- **Goroutines** started by a connection or driver end when it closes: tie them to its context and wait for them
  on close; a test proves it.
- Parsing never panics on wire data: return an error (`THREAT-MODEL.md`).
