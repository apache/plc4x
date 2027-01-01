#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#     https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#
"""
Runs the shared Modbus all-datatypes wire fixtures
(protocols/modbus/src/test/resources/.../Modbus-all-datatypes.xml and its
little-endian variant) against the plc4py driver — the same single-element
read/write cases for all 14 datatypes that plc4j's ModbusTcpAllDatatypesIT /
ModbusTcpAllDatatypesLittleEndianIT run. The little-endian variant pins
default-payload-byte-order=LITTLE_ENDIAN via the suite's driver-parameters, so
it re-proves the byte-order layout (commit 1 of this PR) cross-language.

Known gaps are marked as strict xfails with the parity-matrix gap id: the seven
single-register write cases per file pin function code 0x06 (G5), which the
driver does not emit yet (it uses 0x10 for all register writes), and the
little-endian 8-bit/bit values are still padded with the big-endian layout
(G1b). They flip to plain passes when those land.
"""

import os

import pytest

from ...utils.DriverTestSuiteRunner import DriverTestSuiteRunner

SUITE_FILES = [
    "Modbus-all-datatypes.xml",
    "Modbus-all-datatypes-little-endian.xml",
]

SUITES = [
    DriverTestSuiteRunner(
        os.path.join(
            os.path.dirname(__file__),
            "..",
            "..",
            "..",
            "..",
            "..",
            "..",
            "protocols",
            "modbus",
            "src",
            "test",
            "resources",
            "protocols",
            "modbus",
            "tcp",
            suite_file,
        )
    )
    for suite_file in SUITE_FILES
]


def _suite_id(suite) -> str:
    return os.path.basename(suite.path)


def _marks(test_case):
    marks = []
    if test_case.expects_single_register_write:
        marks.append(
            pytest.mark.xfail(
                strict=True,
                reason="G5: single-register writes with function code 0x06 are not emitted yet",
            )
        )
    if test_case.uses_little_endian_padded_value:
        marks.append(
            pytest.mark.xfail(
                strict=True,
                reason="G1b: 8-bit and bit values are still padded with the big-endian layout under little-endian",
            )
        )
    return marks


def pytest_generate_tests(metafunc):
    params = []
    ids = []
    for suite in SUITES:
        for test_case in suite.test_case_tests:
            params.append(pytest.param(test_case, marks=_marks(test_case)))
            ids.append(f"{_suite_id(suite)}/{test_case.name}")
    metafunc.parametrize("test_case", params, ids=ids)


@pytest.mark.asyncio
async def test_all_datatypes(test_case) -> None:
    await test_case.run(test_case.make_device())
