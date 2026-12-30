---
paths: "plc4c/**"
applyTo: "plc4c/**"
---
<!-- GENERATED from .agents/rules/plc4c.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# plc4c (C)

- **Generated code:** `plc4c/generated-sources/<p>/` (`modbus`, `plc4x`, `s7`), produced by the
  `update-generated-code` profile of `plc4c/pom.xml`. Never edit it; the hand-written counterpart of a
  `STATIC_CALL` is `drivers/<p>/src/driver_<p>_static.c` with its header in `drivers/<p>/include/plc4c/`.
  `<p>/include/<p>_options.h` comes from `<p>.options` (`modbus`, `s7`: protocol code, default transport and ports,
  the declared option defaults): a driver takes those from it instead of literals of its own, and its test compares
  the header's SHA-256 with the specification.
- **Build and test:** `./mvnw -P with-c -pl :plc4c -am install`; Maven drives CMake (`cmake-maven-plugin`:
  generate, compile, test). Needs a C toolchain and CMake
  (`website/asciidoc/modules/developers/pages/preparing/`).
- **Conventions:** `plc4c/CODE_CONVENTIONS.md`: `src`/`include`/`test` per module, `plc4c_` prefix,
  `plc4c_{basetype}_{operation}` names, `_create`/`_destroy` pairs for every structure.
- Every allocation has its owner and its free on every path, error paths included; lengths from the wire are
  checked against the buffer before use.
