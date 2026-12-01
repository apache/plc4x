---
paths: "plc4py/**"
applyTo: "plc4py/**"
---
<!-- GENERATED from .agents/rules/plc4py.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# plc4py (Python)

- **Generated code:** `plc4py/plc4py/protocols/<p>/readwrite/` (`modbus`, `simulated`, `umas`), produced by the
  `update-generated-code` profile of `plc4py/pom.xml`. Never edit it; `StaticHelper.py` and `__init__.py` in
  `protocols/<p>/` are hand-written.
- **Drivers** live in `plc4py/plc4py/drivers/<p>/` and are registered as entry points
  (`[project.entry-points."plc4py.drivers"]` in `pyproject.toml`).
- **Build and test:** `./mvnw -P with-python -pl :plc4py -am install`: creates `plc4py/venv`, installs
  `.[dev]`, runs `black .` (formats in place: commit the result), `deptry` and `pytest tests`. Tests are under
  `plc4py/tests/unit/`; the shared test suites run through `ParserSerializerTestSuiteRunner.py`.
- Do not commit `venv/`, `build/`, `*.egg-info` or `__pycache__/`.
