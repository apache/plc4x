---
paths: "**/pom.xml,plc4go/go.mod,plc4go/tools.mod,plc4py/pyproject.toml,plc4net/**/*.csproj,LICENSE,NOTICE,licenses/**"
applyTo: "**/pom.xml,plc4go/go.mod,plc4go/tools.mod,plc4py/pyproject.toml,plc4net/**/*.csproj,LICENSE,NOTICE,licenses/**"
---
<!-- GENERATED from .agents/rules/dependencies.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Dependencies, LICENSE and NOTICE

- **License categories** ([ASF third-party policy](https://www.apache.org/legal/resolved.html)): Category A
  (Apache, MIT, BSD, …) may be used; Category B (e.g. EPL, MPL) only as a binary dependency, never copied into
  the source tree; Category X (GPL, LGPL, AGPL, SSPL, …) is not used: ask on `dev@plc4x.apache.org` before any
  exception. Check the license of a new dependency and name it in the PR body.
- **Copied third-party code** (a file or a function taken from another project) gets an entry in `LICENSE`
  (see the existing ones at its end) and, if the project's NOTICE requires it, in `NOTICE`; a non-Apache license
  text goes into `licenses/`.
- **Maven:** versions are managed once in the root `pom.xml` (`<properties>` + `<dependencyManagement>`); a module
  declares the dependency without a version. The enforcer fails on non-converging versions and duplicate classes;
  in `plc4j`, `dependency:analyze-only` fails on unused or undeclared dependencies.
- **Go:** library dependencies in `plc4go/go.mod`, build tools in `plc4go/tools.mod`; run `go mod tidy` in
  `plc4go/` and commit `go.sum`.
- **Dependabot** opens the routine bumps (one grouped PR per ecosystem, `build(deps)` commits); an agent does not
  open its own version-bump PRs for the same ecosystem unless the bump needs code changes.
