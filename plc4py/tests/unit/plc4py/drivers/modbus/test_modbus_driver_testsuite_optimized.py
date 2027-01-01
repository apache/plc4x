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
Runs the optimized Modbus driver-testsuite fixtures
(protocols/modbus/src/test/resources/.../DriverTestsuiteOptimized.xml) against
the plc4py driver — the same five cases as DriverTestsuite with the
max-coils-per-request / max-registers-per-request caps pinned, i.e. what plc4j's
optimized suite and plc4go (which always runs its read optimizer) verify.

Known gaps are marked as strict xfails with the parity-matrix gap id: the
multi-element case pins one merged range request (G3) and the array cases use
the [start..end] element syntax (G3). They flip to plain passes when those land.
"""

import os

import pytest

from ...utils.DriverTestSuiteRunner import DriverTestSuiteRunner

path = os.path.join(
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
    "DriverTestsuiteOptimized.xml",
)
SUITE = DriverTestSuiteRunner(path)


def _marks(test_case):
    marks = []
    if test_case.is_multi_tag_read:
        marks.append(
            pytest.mark.xfail(
                strict=True,
                reason="G3: multi-tag reads are not merged into one range request yet",
            )
        )
    if test_case.uses_range_syntax:
        marks.append(
            pytest.mark.xfail(
                strict=True,
                reason="G3: the [start..end] array element syntax is not supported yet",
            )
        )
    return marks


def pytest_generate_tests(metafunc):
    metafunc.parametrize(
        "test_case",
        [
            pytest.param(test_case, marks=_marks(test_case))
            for test_case in SUITE.test_case_tests
        ],
        ids=[test_case.name for test_case in SUITE.test_case_tests],
    )


@pytest.mark.asyncio
async def test_driver_testsuite_optimized(test_case) -> None:
    await test_case.run(test_case.make_device())
