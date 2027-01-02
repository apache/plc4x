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
