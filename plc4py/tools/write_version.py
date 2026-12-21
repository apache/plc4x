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
"""Write the Maven project version, mapped to PEP 440, into a version file.

The Maven project version is the single source of truth for the release
version of PLC4X. This script maps it to a PEP 440 compliant version and
writes it into ``VERSION.txt``, which ``pyproject.toml`` reads via
``[tool.setuptools.dynamic]`` so that the Python package metadata always
matches the release it is built for.

Mapping:
    ``1.1.0-SNAPSHOT`` -> ``1.1.0.dev0``   (development build)
    ``1.1.0-rc1``      -> ``1.1.0rc1``     (release candidate)
    ``1.1.0``          -> ``1.1.0``        (final release, identity)

Usage:
    write_version.py <maven-version> [output-file]

The output file defaults to ``VERSION.txt`` in the current directory.

Selftest (used to verify the mapping table):
    write_version.py --selftest
"""

import re
import sys

_RC_RE = re.compile(r"^(?P<base>.+?)-rc(?P<num>\d+)$", re.IGNORECASE)


def map_version(maven_version: str) -> str:
    """Map a Maven project version to a PEP 440 version string."""
    version = maven_version.strip()
    if version.upper().endswith("-SNAPSHOT"):
        return version[: -len("-SNAPSHOT")] + ".dev0"
    match = _RC_RE.match(version)
    if match:
        return f"{match.group('base')}rc{match.group('num')}"
    return version


def selftest() -> int:
    """Run the mapping table and return a non-zero exit code on failure."""
    cases = [
        ("1.1.0-SNAPSHOT", "1.1.0.dev0"),
        ("1.1.0-rc1", "1.1.0rc1"),
        ("1.1.0-RC2", "1.1.0rc2"),
        ("1.1.0", "1.1.0"),
        ("1.0.0", "1.0.0"),
    ]
    failures = 0
    for maven_version, expected in cases:
        actual = map_version(maven_version)
        if actual == expected:
            print(f"ok:   {maven_version!r} -> {actual!r}")
        else:
            print(f"FAIL: {maven_version!r} -> {actual!r} (expected {expected!r})")
            failures += 1
    return 1 if failures else 0


def main(argv: list[str]) -> int:
    if len(argv) == 2 and argv[1] == "--selftest":
        return selftest()
    if len(argv) != 3:
        print(__doc__)
        return 2
    version = map_version(argv[1])
    output = argv[2]
    with open(output, "w", encoding="utf-8") as file:
        file.write(version + "\n")
    print(f"wrote {output}: {version}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
