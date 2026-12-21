<!--
  Licensed to the Apache Software Foundation (ASF) under one or more
  contributor license agreements.  See the NOTICE file distributed with
  this work for additional information regarding copyright ownership.
  The ASF licenses this file to You under the Apache License, Version 2.0
  (the "License"); you may not use this file except in compliance with
  the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing, software
  distributed under the License is distributed on an "AS IS" BASIS,
  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
  See the License for the specific language governing permissions and
  limitations under the License.
  -->

# PLC4X for Python (plc4py)

PLC4X is an open source, polyglot implementation of IEC 61131. This module is the
Python implementation of PLC4X.

> **Status:** actively developed, early stage. `plc4py` is **not published on PyPI**;
> install it from source as described below.

## Supported drivers

The Python implementation currently generates drivers for:

| Driver | Connection string prefix |
|---|---|
| Modbus | `modbus://` |
| Simulated (in-process) | `simulated://` |
| UMAS | `umas://` |

More PLC4X protocols are available in the Java, C, C#, and Go implementations (see the
main [PLC4X website](https://plc4x.apache.org)).

Feature availability per driver (read / write / browse / subscribe) can be checked at
runtime via the connection metadata (e.g. `connection.is_read_supported()`).

## Requirements

- Python 3.10 – 3.15
- Runtime dependencies (`aenum`, `bitarray`, `typing_extensions`, `pluggy`, `xsdata`)
  are declared in `pyproject.toml` and installed automatically with the package.

## Installation (from source)

```bash
git clone https://github.com/apache/plc4x.git
cd plc4x/plc4py

python3 -m venv .venv
source .venv/bin/activate        # Windows: .venv\Scripts\activate

pip install .
```

The package is built with `setuptools` (PEP 517) and is pure Python
(`py3-none-any` — no platform-specific code).

## Quickstart

The API is asynchronous (`asyncio`-based). This example reads from a Modbus slave:

```python
import asyncio
import logging
from plc4py.PlcDriverManager import PlcDriverManager

logging.basicConfig(level=logging.INFO)

connection_string = "modbus://127.0.0.1:5020"
driver_manager = PlcDriverManager()


async def communicate_with_plc():
    async with driver_manager.connection(connection_string) as connection:
        with connection.read_request_builder() as builder:
            builder.add_item("Random Tag", "4x00001[10]")
            request = builder.build()

        response = await connection.execute(request)
        print(response)


asyncio.run(communicate_with_plc())
```

If you don't have a real PLC at hand, set up a virtual Modbus slave as described in the
[Virtual Modbus PLC](https://plc4x.apache.org/plc4x/latest/users/getting-started/virtual-modbus.html)
documentation.

A fuller walkthrough (reading, writing, response codes) is in the
[Getting Started with Python](https://plc4x.apache.org/plc4x/latest/users/getting-started/plc4py.html)
page on the PLC4X website.

## Running the tests

```bash
pip install .[dev]
pytest
```

Some tests (e.g. the Modbus and UMAS connection tests) expect a local PLC or virtual
slave and are marked `xfail` when no such device is reachable.

The build is driven by Maven: the `with-python` profile runs the venv setup, code
verification (black), dependency check (deptry), tests, and wheel packaging — see
`pom.xml` in this directory.

## Project layout

```
plc4py/
├── plc4py/               # the Python package
│   ├── PlcDriverManager.py
│   ├── api/              # public API (requests, responses, values)
│   ├── drivers/          # generated driver entry points
│   ├── protocols/        # generated protocol code (modbus, simulated, umas)
│   ├── spi/              # service provider interfaces + values
│   └── utils/
├── tests/
│   ├── unit/             # pytest unit tests (incl. generated suites)
│   └── manual/           # manual examples (e.g. examples.py)
├── pom.xml               # Maven integration (exec-maven-plugin drives Python tooling)
└── pyproject.toml        # PEP 621 metadata
```

## Contributing

See the main repository's [contribution guide](https://plc4x.apache.org/plc4x/latest/developers/contributing.html)
and the [developer mailing list](mailto:dev@plc4x.apache.org).