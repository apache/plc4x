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

"""Loopback Modbus TCP server for testing (pymodbus 3.x), on 127.0.0.1:502.

Usage: modbus_sim_server.py [port]  (default 502; use a port >= 1024 without root)

Run in the background while running tests/unit/plc4py/drivers/modbus/
test_modbus_connection.py with PLC4PY_MODBUS_TEST_URL=modbus://127.0.0.1:<port>.
"""

import asyncio
import sys

from pymodbus.pdu import ModbusControlBlock
from pymodbus.server import ModbusTcpServer
from pymodbus.simulator.simdata import SimData
from pymodbus.simulator.simdevice import SimDevice
from pymodbus.simulator.simutils import DataType

POINTS = 1000
device = SimDevice(
    1,
    simdata=(
        [SimData(0, values=[False] * POINTS, datatype=DataType.BITS)],  # coils
        [
            SimData(0, values=[False] * POINTS, datatype=DataType.BITS)
        ],  # discrete inputs
        [
            SimData(0, values=[0] * POINTS, datatype=DataType.REGISTERS)
        ],  # holding registers
        [
            SimData(0, values=[0] * POINTS, datatype=DataType.REGISTERS)
        ],  # input registers
    ),
    mcb=ModbusControlBlock(),
)


async def main():
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 502
    server = ModbusTcpServer([device], address=("127.0.0.1", port))
    await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main())
