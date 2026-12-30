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
The options code generated from test.options, which uses every part of the options format,
tested the way a driver uses it.
"""

import logging

import pytest

# Imported as a module: pytest would take the generated classes named Test... for test classes.
from plc4py.protocols.test import TestOptions as generated
from plc4py.protocols.test.TestOptions import (
    DRIVERS_NOT_HERE,
    TEST_DEVICE_DEFAULT_PORTS,
    TEST_DEVICE_DEFAULT_TRANSPORT,
    TEST_DEVICE_OPTION_DECLARATIONS,
    TEST_DEVICE_TRANSPORT_DECLARATIONS,
)
from plc4py.spi.configuration.Options import (
    OptionDeclaration,
    OptionReader,
    TransportDeclaration,
)


def parse(**options):
    parameters = {"host": "plc"}
    parameters.update(
        {name.replace("_", "-"): value for name, value in options.items()}
    )
    reader = OptionReader(parameters)
    return generated.TestDeviceOptions.parse(reader), reader


def test_the_defaults_are_those_of_the_specification():
    options, _ = parse()

    assert options.request_timeout_ms == 2000
    assert options.unit == 1
    assert options.offset == -5
    assert options.counter == 10000000000
    assert options.scale == 1.5
    assert options.limit == 3000000000.0
    assert isinstance(options.limit, float)
    assert options.enabled is True
    assert options.name is None
    assert options.password is None
    assert options.key_file is None
    # The shared values and defaults, not those of an 'in' deviation of another language.
    assert options.level == "low"
    assert options.mode == generated.TestMode.SAFE
    assert [mode.value for mode in generated.TestMode] == ["FAST", "SAFE"]
    assert options.retries == 3
    assert options.legacy is None


def test_reads_every_type():
    options, reader = parse(
        request_timeout_ms="250",
        unit="255",
        offset="-100",
        counter="-9000000000",
        scale="-0.25",
        enabled="FALSE",
        name="n",
        key_file="/etc/key.pem",
        level="HIGH",
        mode="FAST",
        legacy="old",
    )

    assert options.request_timeout_ms == 250
    assert options.unit == 255
    assert options.offset == -100
    assert options.counter == -9000000000
    assert options.scale == -0.25
    assert options.enabled is False
    assert options.name == "n"
    assert options.key_file == "/etc/key.pem"
    # A string with values is matched without regard to case and kept as listed.
    assert options.level == "high"
    assert options.mode == generated.TestMode.FAST
    assert options.legacy == "old"
    assert reader.unknown() == []


@pytest.mark.parametrize(
    "option, value, message",
    [
        ("request-timeout-ms", "0", "from 1 to 2147483647"),
        ("unit", "256", "from 0 to 255"),
        ("unit", "-1", "from 0 to 255"),
        ("offset", "101", "from -100 to 100"),
        ("offset", "1e2", "whole number"),
        ("scale", "1e5", "decimal number"),
        ("scale", "NaN", "decimal number"),
        ("enabled", "yes", "true or false"),
        ("enabled", "1", "true or false"),
        ("level", "mid", "one of low, high"),
        ("mode", "fast", "one of FAST, SAFE"),
        ("mode", "DEBUG", "one of FAST, SAFE"),
    ],
)
def test_refuses_a_value_the_option_does_not_accept(option, value, message):
    reader = OptionReader({"host": "plc", option: value})

    with pytest.raises(ValueError, match=message):
        generated.TestDeviceOptions.parse(reader)


def test_refuses_a_connection_string_without_a_required_option():
    with pytest.raises(ValueError, match="host is required"):
        generated.TestDeviceOptions.parse(OptionReader({}))


def test_never_shows_a_secret():
    options, _ = parse(password="hunter2")

    assert "password=<redacted>" in repr(options)
    assert "password=<redacted>" in str(options)
    assert "hunter2" not in repr(options)
    assert "host='plc'" in repr(options)


def test_options_of_other_languages_are_not_read(caplog):
    options, reader = parse(java_only="1", go_only="true")

    assert not hasattr(options, "java_only")
    assert not hasattr(options, "go_only")
    assert reader.unknown() == ["go-only", "java-only"]
    with caplog.at_level(logging.WARNING):
        reader.report_unknown("test-device")
    assert "'go-only' is not known to the test-device driver" in caplog.text


def test_declares_every_option_with_the_reason_plc4py_does_not_read_it():
    declarations = {
        declaration.name: declaration for declaration in TEST_DEVICE_OPTION_DECLARATIONS
    }

    assert list(declarations) == [
        "request-timeout-ms",
        "unit",
        "offset",
        "counter",
        "scale",
        "limit",
        "enabled",
        "name",
        "password",
        "host",
        "key-file",
        "level",
        "mode",
        "retries",
        "java-only",
        "go-only",
        "legacy",
    ]
    assert declarations["request-timeout-ms"] == OptionDeclaration(
        "request-timeout-ms", "duration", default="2000"
    )
    assert declarations["password"].secret
    assert declarations["host"].required
    assert declarations["java-only"].not_here == "only the Java runtime needs it"
    assert declarations["go-only"].not_here == "only the Go runtime needs it"
    assert declarations["legacy"].not_here is None


def test_declares_the_transports_and_their_ports():
    assert TEST_DEVICE_DEFAULT_TRANSPORT == "tcp"
    assert TEST_DEVICE_TRANSPORT_DECLARATIONS == [
        TransportDeclaration("tcp", port=1234),
        TransportDeclaration("udp", port=1235),
        TransportDeclaration(
            "tls", port=1236, not_here="only plc4j has a TLS transport"
        ),
    ]
    assert TEST_DEVICE_DEFAULT_PORTS == {"tcp": 1234, "udp": 1235}


def test_a_driver_plc4py_does_not_have_is_not_generated():
    assert DRIVERS_NOT_HERE == {"test-serial": "plc4py has no serial driver"}
    assert not hasattr(generated, "TestSerialOptions")
    assert len(generated.SPEC_SHA256) == 64
