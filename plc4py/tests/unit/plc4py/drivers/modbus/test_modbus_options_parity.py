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
The Modbus driver against its options specification, modbus.options: the generated module is
current, the driver reads every option the specification declares for plc4py through it and no
other, and it has the transports declared for plc4py and no other.

This is plc4py's part of what plc4go/tests/configparity checks for plc4go.
"""

import hashlib
import re
from pathlib import Path

import pytest

import plc4py.drivers.modbus.ModbusConfiguration as modbus_configuration
from plc4py.drivers.modbus.ModbusConfiguration import (
    LEGACY_OPTION_NAMES,
    ModbusConfiguration,
)
from plc4py.drivers.modbus.ModbusConnection import ModbusConnection
from plc4py.protocols.modbus import ModbusOptions
from plc4py.protocols.modbus.ModbusOptions import (
    MODBUS_TCP_DEFAULT_PORTS,
    MODBUS_TCP_DEFAULT_TRANSPORT,
    MODBUS_TCP_OPTION_DECLARATIONS,
    MODBUS_TCP_TRANSPORT_DECLARATIONS,
)
from plc4py.spi.configuration.Options import OptionReader

SPEC = Path("protocols/modbus/src/main/resources/protocols/modbus/modbus.options")
DRIVER_SOURCES = Path(modbus_configuration.__file__).parent


def _spec_file():
    for directory in Path(__file__).resolve().parents:
        if (directory / SPEC).is_file():
            return directory / SPEC
    return None


def test_the_generated_module_is_generated_from_the_current_specification():
    spec = _spec_file()
    if spec is None:
        pytest.skip("not run from a checkout of the repository")
    text = spec.read_bytes().decode("utf-8").replace("\r\n", "\n").replace("\r", "\n")

    assert (
        hashlib.sha256(text.encode("utf-8")).hexdigest() == ModbusOptions.SPEC_SHA256
    ), (
        f"{spec.name} changed after plc4py/protocols/modbus/ModbusOptions.py was generated: "
        "regenerate it (./mvnw -P with-python,update-generated-code -pl :plc4py -am install)"
    )


class _RecordingReader(OptionReader):
    readers = []

    def __init__(self, parameters, repeated=()):
        super().__init__(parameters, repeated)
        _RecordingReader.readers.append(self)


def _names_read(monkeypatch, url):
    _RecordingReader.readers = []
    monkeypatch.setattr(modbus_configuration, "OptionReader", _RecordingReader)
    ModbusConfiguration(url)
    return set().union(*(reader.read for reader in _RecordingReader.readers))


def test_the_driver_reads_every_option_declared_for_plc4py_and_no_other(monkeypatch):
    read = _names_read(monkeypatch, "modbus://127.0.0.1")

    declared = {
        declaration.name
        for declaration in MODBUS_TCP_OPTION_DECLARATIONS
        if declaration.not_here is None
    }
    not_here = {
        declaration.name
        for declaration in MODBUS_TCP_OPTION_DECLARATIONS
        if declaration.not_here is not None
    }
    assert declared <= read
    assert not (not_here & read)
    # Anything else it reads is an old name it still accepts for one of the declared options.
    assert read - declared == set(LEGACY_OPTION_NAMES)
    assert set(LEGACY_OPTION_NAMES.values()) <= declared


def test_no_hand_written_file_of_the_driver_reads_an_option_by_itself():
    # Options are read by the generated ModbusTcpOptions.parse; the hand-written code only reads
    # the old names, in ModbusConfiguration. A per-tag setting in the {…} block of a tag's
    # address is not a connection option, so ModbusTag may read those.
    literal_read = re.compile(r"""(\.get\(|parameters\[)\s*["']([^"']+)["']""")
    declared = {declaration.name for declaration in MODBUS_TCP_OPTION_DECLARATIONS}
    found = {}
    for source in sorted(DRIVER_SOURCES.glob("*.py")):
        names = [match.group(2) for match in literal_read.finditer(source.read_text())]
        if names:
            found[source.name] = names
    option_reads = [
        name for names in found.values() for name in names if name in declared
    ]
    assert (
        option_reads == []
    ), f"hand-written driver files read connection options themselves: {found}"


def test_the_default_transport_and_ports_are_the_declared_ones():
    config = ModbusConfiguration("modbus://127.0.0.1")

    assert config.transport == MODBUS_TCP_DEFAULT_TRANSPORT
    assert config.port == MODBUS_TCP_DEFAULT_PORTS[MODBUS_TCP_DEFAULT_TRANSPORT]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    "transport",
    [t for t in MODBUS_TCP_TRANSPORT_DECLARATIONS if t.not_here is not None],
    ids=lambda transport: transport.code,
)
async def test_a_transport_declared_not_here_is_refused_with_its_reason(transport):
    with pytest.raises(ValueError, match=re.escape(transport.not_here)):
        await ModbusConnection.create(f"modbus:{transport.code}://127.0.0.1:1")
