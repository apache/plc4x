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

The multi-element case reads two tags and pins one merged range request: the
read optimizer merges tags of one area and unit-id into a single block read,
and the response is split back apart to serve each tag.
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


def pytest_generate_tests(metafunc):
    metafunc.parametrize(
        "test_case",
        [test_case for test_case in SUITE.test_case_tests],
        ids=[test_case.name for test_case in SUITE.test_case_tests],
    )


@pytest.mark.asyncio
async def test_driver_testsuite_optimized(test_case) -> None:
    await test_case.run(test_case.make_device())
