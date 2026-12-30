#!/usr/bin/env python3
#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#

"""Regenerate PLC4Net protocol models or verify that they are up to date."""

import argparse
import subprocess
import sys
import tempfile
from pathlib import Path


REPOSITORY_ROOT = Path(__file__).resolve().parents[3]
PLC4NET_ROOT = REPOSITORY_ROOT / "plc4net"
CODE_GENERATOR = PLC4NET_ROOT / "tools" / "code-gen"
MODELS = (
    (
        "modbus",
        REPOSITORY_ROOT
        / "protocols"
        / "modbus"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "modbus"
        / "modbus.mspec",
        PLC4NET_ROOT / "drivers" / "modbus",
        (),
    ),
    (
        "s7",
        REPOSITORY_ROOT
        / "protocols"
        / "s7"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "s7"
        / "s7.mspec",
        PLC4NET_ROOT / "drivers" / "s7",
        ("--manual-static-calls",),
    ),
    (
        "slmp",
        REPOSITORY_ROOT
        / "protocols"
        / "slmp"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "slmp"
        / "slmp.mspec",
        PLC4NET_ROOT / "drivers" / "slmp",
        (),
    ),
)

# Connection options generated from a protocol's options specification: the
# specification, the checked-in file (relative to the repository root) and the
# namespace. A model's options file lives in that model's directory, so it is
# written after the model, which replaces the directory.
OPTIONS = (
    (
        REPOSITORY_ROOT
        / "protocols"
        / "modbus"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "modbus"
        / "modbus.options",
        Path("plc4net") / "drivers" / "modbus" / "model" / "ModbusOptions.cs",
        "org.apache.plc4net.drivers.modbus",
    ),
    (
        REPOSITORY_ROOT
        / "protocols"
        / "s7"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "s7"
        / "s7.options",
        Path("plc4net") / "drivers" / "s7" / "model" / "S7Options.cs",
        "org.apache.plc4net.drivers.s7",
    ),
    (
        REPOSITORY_ROOT
        / "code-generation"
        / "protocol-test"
        / "src"
        / "main"
        / "resources"
        / "protocols"
        / "test"
        / "test.options",
        Path("plc4net") / "test" / "code-gen-test" / "generated" / "TestOptions.cs",
        "org.apache.plc4net.test.codegen.options",
    ),
)


def generate(protocol, mspec, output, extra_arguments):
    subprocess.run(
        [
            "dotnet",
            "run",
            "--project",
            str(CODE_GENERATOR),
            "--configuration",
            "Release",
            "--",
            protocol,
            str(mspec),
            str(output),
            *extra_arguments,
        ],
        check=True,
        cwd=REPOSITORY_ROOT,
    )


def in_model_directory(options_output):
    return any(
        (REPOSITORY_ROOT / options_output).parent == driver_directory / "model"
        for _, _, driver_directory, _ in MODELS
    )


def generate_options(specification, output, namespace):
    subprocess.run(
        [
            "dotnet",
            "run",
            "--project",
            str(CODE_GENERATOR),
            "--configuration",
            "Release",
            "--",
            "--options",
            str(specification),
            str(output),
            namespace,
        ],
        check=True,
        cwd=REPOSITORY_ROOT,
    )


def options_differ(checked_in, generated):
    if not checked_in.is_file():
        print(f"Generated options file is missing: {checked_in}", file=sys.stderr)
        return True
    checked_in_bytes = checked_in.read_bytes()
    if checked_in_bytes.replace(b"\r\n", b"\n") != generated.read_bytes().replace(
        b"\r\n", b"\n"
    ):
        print(f"Generated options file differs: {checked_in}", file=sys.stderr)
        return True
    if not checked_in_bytes.endswith(b"\n"):
        print(f"  missing final LF: {checked_in}", file=sys.stderr)
        return True
    return False


def differs(checked_in, generated):
    checked_in_files = {
        path.relative_to(checked_in)
        for path in checked_in.rglob("*")
        if path.is_file()
    }
    generated_files = {
        path.relative_to(generated)
        for path in generated.rglob("*")
        if path.is_file()
    }
    missing_files = checked_in_files - generated_files
    unexpected_files = generated_files - checked_in_files
    changed_files = [
        path
        for path in checked_in_files & generated_files
        if (checked_in / path).read_bytes().replace(b"\r\n", b"\n")
        != (generated / path).read_bytes().replace(b"\r\n", b"\n")
    ]
    missing_final_newlines = [
        root / path
        for root, paths in (
            (checked_in, checked_in_files),
            (generated, generated_files),
        )
        for path in sorted(paths)
        if path.suffix == ".cs" and not (root / path).read_bytes().endswith(b"\n")
    ]
    if missing_files or unexpected_files or changed_files or missing_final_newlines:
        print("Generated model differs:", file=sys.stderr)
        print(f"  checked-in model: {checked_in}", file=sys.stderr)
        print(f"  generated model: {generated}", file=sys.stderr)
        for path in sorted(missing_files):
            print(f"  missing from generated output: {path}", file=sys.stderr)
        for path in sorted(unexpected_files):
            print(f"  unexpected generated output: {path}", file=sys.stderr)
        for path in sorted(changed_files):
            print(f"  changed generated file: {path}", file=sys.stderr)
        for path in missing_final_newlines:
            print(f"  missing final LF: {path}", file=sys.stderr)
        return True
    return False


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--check",
        action="store_true",
        help="regenerate into a temporary directory and fail on checked-in model drift",
    )
    arguments = parser.parse_args()

    if not arguments.check:
        for protocol, mspec, driver_directory, extra_arguments in MODELS:
            generate(protocol, mspec, driver_directory, extra_arguments)
        for specification, output, namespace in OPTIONS:
            generate_options(specification, REPOSITORY_ROOT / output, namespace)
        return 0

    with tempfile.TemporaryDirectory(prefix="plc4net-models-") as temporary_directory:
        temporary_root = Path(temporary_directory)
        has_drift = False
        for protocol, mspec, driver_directory, extra_arguments in MODELS:
            output = temporary_root / protocol
            generate(protocol, mspec, output, extra_arguments)
            # The options file of a model directory is part of what is compared.
            for specification, options_output, namespace in OPTIONS:
                if (REPOSITORY_ROOT / options_output).parent == driver_directory / "model":
                    generate_options(
                        specification,
                        output / "model" / options_output.name,
                        namespace,
                    )
            has_drift = differs(driver_directory / "model", output / "model") or has_drift
        for index, (specification, options_output, namespace) in enumerate(OPTIONS):
            if in_model_directory(options_output):
                continue
            generated = temporary_root / "options" / str(index) / options_output.name
            generate_options(specification, generated, namespace)
            has_drift = (
                options_differ(REPOSITORY_ROOT / options_output, generated) or has_drift
            )
        return 1 if has_drift else 0


if __name__ == "__main__":
    sys.exit(main())
