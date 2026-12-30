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
import logging
from typing import Dict

from plc4py.protocols.modbus.ModbusOptions import (
    MODBUS_TCP_DEFAULT_PORTS,
    MODBUS_TCP_DEFAULT_TRANSPORT,
    MODBUS_TCP_OPTION_DECLARATIONS,
    ModbusByteOrder,
    ModbusTcpOptions,
)
from plc4py.spi.configuration.Options import OptionReader
from plc4py.spi.configuration.PlcConfiguration import PlcConfiguration
from plc4py.utils.GenericTypes import ByteOrder

logger = logging.getLogger(__name__)

# The byte order the register codec uses for each value of default-payload-byte-order.
BYTE_ORDERS: Dict[ModbusByteOrder, ByteOrder] = {
    ModbusByteOrder.BIG_ENDIAN: ByteOrder.BIG_ENDIAN,
    ModbusByteOrder.LITTLE_ENDIAN: ByteOrder.LITTLE_ENDIAN,
    ModbusByteOrder.BIG_ENDIAN_BYTE_SWAP: ByteOrder.BIG_ENDIAN_BYTE_SWAP,
    ModbusByteOrder.LITTLE_ENDIAN_BYTE_SWAP: ByteOrder.LITTLE_ENDIAN_BYTE_SWAP,
}

# Option names plc4py read before it read the names of modbus.options, which plc4j and plc4go
# read: still accepted, with a warning, so existing connection strings keep working.
LEGACY_OPTION_NAMES: Dict[str, str] = {
    "unit_identifier": "default-unit-identifier",
    "byte_order": "default-payload-byte-order",
}


class ModbusConfiguration(PlcConfiguration):
    """
    Specific Modbus Configuration: the options of modbus.options, parsed by the code generated
    from it (plc4py.protocols.modbus.ModbusOptions).
    """

    def __init__(self, url):
        """
        Initializes the ModbusConfiguration with the given URL.

        Args:
            url (str): The URL of the Modbus device.

        Raises:
            ValueError: when an option has a value it does not accept.
        """
        super().__init__(url)

        # The default transport and its port, when the connection string names none
        self.transport = self.transport or MODBUS_TCP_DEFAULT_TRANSPORT
        self.port = self.port or MODBUS_TCP_DEFAULT_PORTS.get(self.transport.lower())

        reader = OptionReader(self.parameters, self.repeated_parameters)
        # Reported also when a value is refused, as plc4go defers its ReportUnknown.
        try:
            self.options: ModbusTcpOptions = ModbusTcpOptions.parse(reader)
            self._apply_legacy_options(reader)
        finally:
            reader.report_unknown("modbus-tcp", MODBUS_TCP_OPTION_DECLARATIONS)

        # The unit identifier (slave id) of the device
        self.unit_identifier: int = self.options.default_unit_identifier
        # Specifies the byte/word order of the payload
        self.byte_order: ByteOrder = BYTE_ORDERS[
            self.options.default_payload_byte_order
        ]

    def _apply_legacy_options(self, reader: OptionReader) -> None:
        for legacy_name, name in LEGACY_OPTION_NAMES.items():
            value = reader.get(legacy_name)
            if value is None:
                continue
            if self.parameters.get(name):
                logger.warning(
                    "Connection string option '%s' is ignored: '%s' is set as well",
                    legacy_name,
                    name,
                )
                continue
            logger.warning(
                "Connection string option '%s' is deprecated, use '%s'",
                legacy_name,
                name,
            )
            # Parsed by the generated code under its current name, so it accepts what that accepts.
            try:
                legacy = ModbusTcpOptions.parse(OptionReader({name: value}))
            except ValueError as e:
                raise ValueError(f"{legacy_name} (now {name}): {e}") from e
            attribute = name.replace("-", "_")
            setattr(self.options, attribute, getattr(legacy, attribute))
