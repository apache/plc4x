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
from plc4py.spi.configuration.PlcConfiguration import PlcConfiguration


def test_configuration_standard_raw_ip():
    config = PlcConfiguration(
        "profibus:raw://127.0.0.1:4664?host=localhost&mac=01:02:03:04:05:06"
    )
    assert config.protocol == "profibus"
    assert config.transport == "raw"
    assert config.host == "127.0.0.1"
    assert config.port == 4664
    assert config.parameters["host"] == "localhost"


def test_configuration_standard_tcp_localhost():
    config = PlcConfiguration(
        "profibus:tcp://localhost:4664?host=localhost&mac=01:02:03:04:05:06"
    )
    assert config.protocol == "profibus"
    assert config.transport == "tcp"
    assert config.host == "localhost"
    assert config.port == 4664
    assert config.parameters["host"] == "localhost"


def test_configuration_standard_no_transport():
    config = PlcConfiguration(
        "profibus://localhost:4664?host=localhost&mac=01:02:03:04:05:06"
    )
    assert config.protocol == "profibus"
    assert config.transport == None
    assert config.host == "localhost"
    assert config.port == 4664
    assert config.parameters["host"] == "localhost"


def test_configuration_standard_second_parameter():
    config = PlcConfiguration(
        "profibus://localhost:4664?host=localhost&mac=01:02:03:04:05:06"
    )
    assert config.protocol == "profibus"
    assert config.transport == None
    assert config.host == "localhost"
    assert config.port == 4664
    assert config.parameters["host"] == "localhost"
    assert config.parameters["mac"] == "01:02:03:04:05:06"


def test_configuration_standard_no_port():
    config = PlcConfiguration(
        "profibus://localhost?host=localhost&mac=01:02:03:04:05:06"
    )
    assert config.protocol == "profibus"
    assert config.transport == None
    assert config.host == "localhost"
    assert config.port == None
    assert config.parameters["host"] == "localhost"
    assert config.parameters["mac"] == "01:02:03:04:05:06"


def test_configuration_standard_no_parameters():
    config = PlcConfiguration("profibus://localhost")
    assert config.protocol == "profibus"
    assert config.transport == None
    assert config.host == "localhost"
    assert config.port == None
    assert config.parameters == {}


def test_configuration_standard_no_parameters():
    config = PlcConfiguration("eip://127.0.0.1?test=plc4x")
    assert config.protocol == "eip"
    assert config.transport == None
    assert config.host == "127.0.0.1"
    assert config.port == None
    assert config.parameters["test"] == "plc4x"


# The options are split as plc4go splits them (url.Values): '&' separates them, the first '='
# separates name and value, both are percent-decoded, names keep their case, a bare name has an
# empty value, and the first of a repeated name counts.


def test_a_bare_name_has_an_empty_value_and_the_other_options_are_kept():
    config = PlcConfiguration("modbus-tcp://127.0.0.1?flag&default-unit-identifier=5")
    assert config.parameters == {"flag": "", "default-unit-identifier": "5"}


def test_a_bare_name_at_the_end_is_kept():
    config = PlcConfiguration("modbus-tcp://127.0.0.1?default-unit-identifier=5&flag")
    assert config.parameters == {"default-unit-identifier": "5", "flag": ""}


def test_the_first_of_a_repeated_name_counts():
    config = PlcConfiguration("modbus-tcp://127.0.0.1?a=1&b=2&a=3")
    assert config.parameters == {"a": "1", "b": "2"}
    assert config.repeated_parameters == {"a"}


def test_names_and_values_are_percent_decoded_and_split_at_the_first_equals_sign():
    config = PlcConfiguration(
        "modbus-tcp://127.0.0.1?ping-address=4x00001%3ABOOL&a=b=c"
    )
    assert config.parameters == {"ping-address": "4x00001:BOOL", "a": "b=c"}


def test_names_keep_their_case():
    config = PlcConfiguration("modbus-tcp://127.0.0.1?Request-Timeout-Ms=5")
    assert config.parameters == {"Request-Timeout-Ms": "5"}


def test_a_host_name_with_a_hyphen_is_kept_whole():
    config = PlcConfiguration("modbus-tcp:tcp://plc-1.local:5020?a=1")
    assert config.protocol == "modbus-tcp"
    assert config.transport == "tcp"
    assert config.host == "plc-1.local"
    assert config.port == 5020
    assert config.parameters == {"a": "1"}


def test_the_host_keeps_its_case():
    config = PlcConfiguration("modbus-tcp://PLC-1:502")
    assert config.host == "PLC-1"
    assert config.port == 502
