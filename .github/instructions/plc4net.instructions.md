---
paths: "plc4net/**"
applyTo: "plc4net/**"
---
<!-- GENERATED from .agents/rules/plc4net.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# plc4net (.NET)

`plc4net/plc4net.sln` (`net8.0`, `Directory.Build.props`): `api/`, `spi/`, `transports/`, `drivers/<p>/`, `test/`.
It does not use the FreeMarker templates: `plc4net/tools/code-gen/` is its own mspec → C# generator
(`README.md` there).

- **Generated code:** `drivers/<p>/model/` (`Code generated from the mspec by plc4net-code-gen. DO NOT EDIT.`).
  Which protocols it generates: `tools/code-gen/generate_protocol_models.py`. Hand-written partial classes are
  `*.Manual.cs` next to it. A protocol with an options specification also gets `model/<Protocol>Options.cs`
  (`Code generated from <protocol>.options ...`), written by the same script (`OPTIONS`) from
  `protocols/<p>/.../<protocol>.options`: a connection option is declared there, not read by hand.
- **Regenerate / check** (from the repository root):

  ```bash
  ./mvnw -f plc4net/pom.xml -Pupdate-generated-code generate-sources   # rewrite the checked-in models
  ./mvnw -f plc4net/pom.xml -Pcheck-generated-code generate-sources    # fail on drift (CI runs this)
  python plc4net/tools/code-gen/generate_parsers.py --check            # checked-in ANTLR parser (CI)
  ```

  Generated C# files end with an LF; the CI check rejects them otherwise.
- **Build and test:** `dotnet build plc4net/plc4net.sln` and `dotnet test plc4net/plc4net.sln`, or
  `./mvnw -P with-dotnet -pl :plc4net install`. Generator tests:
  `python -m unittest discover -s plc4net/tools/code-gen -p 'test_generate_protocol_models.py'`.
- A driver here reads the same connection-string parameters as plc4j (`@ConfigurationParameter` in
  `plc4j/drivers/<p>`); a parameter added only here is a cross-language change (AGENTS.md).
