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
from plc4py.protocols.umas.readwrite.Constants import Constants
from plc4py.spi.configuration.PlcConfiguration import PlcConfiguration

# How long one request waits for its answer, in milliseconds: plc4j's and plc4go's default
# for the same request-timeout-ms option.
DEFAULT_REQUEST_TIMEOUT_MS = 4000


class UmasConfiguration(PlcConfiguration):
    """
    Specific Umas Configuration
    """

    def __init__(self, url):
        super().__init__(url)

        if self.transport is None:
            self.transport = "tcp"

        if self.port is None:
            self.port = Constants.UMAS_TCP_DEFAULT_PORT

        self.unit_identifier = int(self.parameters.get("unit_identifier", 1))

        timeout = self.parameters.get("request-timeout-ms", DEFAULT_REQUEST_TIMEOUT_MS)
        try:
            self.request_timeout_ms = int(timeout)
        except ValueError:
            raise ValueError(
                f"request-timeout-ms must be a number of milliseconds, not {timeout!r}"
            ) from None
        if self.request_timeout_ms <= 0:
            raise ValueError("request-timeout-ms must be greater than zero")
