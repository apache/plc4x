#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#   https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#
"""
The protocol codes the drivers register under: those of plc4j and plc4go.
"""

import logging

from plc4py.PlcDriverManager import PlcDriverManager
from plc4py.drivers.modbus.ModbusConnection import ModbusDriver
from plc4py.drivers.umas.UmasConnection import UmasDriver


def test_the_drivers_register_the_protocol_codes_of_plc4j_and_plc4go():
    drivers = PlcDriverManager().list_drivers()

    assert "modbus-tcp" in drivers
    assert "umas" in drivers
    assert "modbus" not in drivers


def test_modbus_tcp_finds_the_modbus_driver(caplog):
    manager = PlcDriverManager()

    with caplog.at_level(logging.WARNING):
        driver = manager.get_driver_for_url("modbus-tcp:tcp://127.0.0.1:502")

    assert driver is ModbusDriver
    assert manager.get_driver("umas") is UmasDriver
    assert caplog.text == ""


def test_the_old_code_modbus_still_works_with_a_warning(caplog):
    manager = PlcDriverManager()

    with caplog.at_level(logging.WARNING):
        by_url = manager.get_driver_for_url("modbus:tcp://127.0.0.1:502")
        by_code = manager.get_driver("modbus")

    assert by_url is ModbusDriver
    assert by_code is ModbusDriver
    assert (
        "Protocol code 'modbus' is deprecated, use 'modbus-tcp' as plc4j and plc4go do"
        in caplog.text
    )
