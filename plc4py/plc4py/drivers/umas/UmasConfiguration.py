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

from plc4py.protocols.umas.readwrite.Constants import Constants
from plc4py.spi.configuration.Options import OptionReader, parse_unsigned
from plc4py.spi.configuration.PlcConfiguration import PlcConfiguration

# How long one request waits for its answer, in milliseconds: plc4j's and plc4go's default
# for the same request-timeout-ms option.
DEFAULT_REQUEST_TIMEOUT_MS = 4000

# plc4j's @IntDefaultValue(0) and plc4go's default for the unit-identifier option.
DEFAULT_UNIT_IDENTIFIER = 0

logger = logging.getLogger(__name__)


class UmasConfiguration(PlcConfiguration):
    """
    Specific Umas Configuration: the options plc4j and plc4go read, under their names. Like them it
    reports every option it does not read.
    """

    def __init__(self, url):
        super().__init__(url)

        if self.transport is None:
            self.transport = "tcp"

        if self.port is None:
            self.port = Constants.UMAS_TCP_DEFAULT_PORT

        reader = OptionReader(self.parameters, self.repeated_parameters)
        # Reported also when a value is refused, as plc4go defers its ReportUnknown.
        try:
            unit_identifier = reader.get("unit-identifier")
            # The name plc4py read before it read plc4j's and plc4go's: still accepted, with a warning.
            legacy_unit_identifier = reader.get("unit_identifier")
            if legacy_unit_identifier is not None:
                if unit_identifier is not None:
                    logger.warning(
                        "Connection string option 'unit_identifier' is ignored: 'unit-identifier' is set as well"
                    )
                else:
                    logger.warning(
                        "Connection string option 'unit_identifier' is deprecated, use 'unit-identifier'"
                    )
                    unit_identifier = legacy_unit_identifier
            self.unit_identifier = (
                DEFAULT_UNIT_IDENTIFIER
                if unit_identifier is None
                else parse_unsigned("unit-identifier", unit_identifier, 0, 255)
            )

            timeout = reader.get("request-timeout-ms")
            if timeout is None:
                self.request_timeout_ms = DEFAULT_REQUEST_TIMEOUT_MS
            else:
                # strconv.ParseUint(value, 10, 32), as plc4go parses it
                self.request_timeout_ms = parse_unsigned(
                    "request-timeout-ms", timeout, 0, 2**32 - 1
                )
                if self.request_timeout_ms == 0:
                    raise ValueError("request-timeout-ms must be greater than zero")
        finally:
            reader.report_unknown("umas")
