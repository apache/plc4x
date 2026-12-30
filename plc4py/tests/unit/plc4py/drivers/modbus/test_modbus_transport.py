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
#
import pytest

from plc4py.drivers.modbus.ModbusConfiguration import ModbusConfiguration
from plc4py.drivers.modbus.ModbusConnection import ModbusConnection


def test_the_default_transport_and_port():
    config = ModbusConfiguration("modbus://127.0.0.1")
    assert config.transport == "tcp"
    assert config.port == 502


@pytest.mark.asyncio
async def test_tcp_is_accepted_in_any_case():
    # Gets past the transport check and fails only when connecting to a port nothing listens on.
    with pytest.raises(OSError):
        await ModbusConnection.create("modbus:TCP://127.0.0.1:1")


@pytest.mark.asyncio
@pytest.mark.parametrize("transport", ["udp", "serial", "tls"])
async def test_a_transport_the_driver_does_not_have_is_refused(transport):
    # plc4py has only a TCP transport: a connection string that asks for another one must not
    # silently connect over TCP.
    with pytest.raises(ValueError, match=f"transport '{transport}'"):
        await ModbusConnection.create(f"modbus:{transport}://127.0.0.1:1")
