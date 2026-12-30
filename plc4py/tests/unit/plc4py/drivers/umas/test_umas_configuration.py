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
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration


def test_a_url_without_a_port_uses_the_umas_tcp_default_port():
    configuration = UmasConfiguration("umas://127.0.0.1")
    assert configuration.port == 502
    assert configuration.transport == "tcp"
    assert configuration.unit_identifier == 1


def test_a_url_with_a_port_keeps_it():
    assert UmasConfiguration("umas://127.0.0.1:5020").port == 5020


def test_the_unit_identifier_is_read_from_the_url():
    configuration = UmasConfiguration("umas://127.0.0.1?unit_identifier=3")
    assert configuration.port == 502
    assert configuration.unit_identifier == 3
