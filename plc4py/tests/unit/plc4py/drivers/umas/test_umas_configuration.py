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

import pytest

from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration


def test_a_url_without_a_port_uses_the_umas_tcp_default_port():
    configuration = UmasConfiguration("umas://127.0.0.1")
    assert configuration.port == 502
    assert configuration.transport == "tcp"
    # plc4j's @IntDefaultValue(0) and plc4go's defaultUnitIdentifier
    assert configuration.unit_identifier == 0


def test_a_url_with_a_port_keeps_it():
    assert UmasConfiguration("umas://127.0.0.1:5020").port == 5020


def test_the_unit_identifier_is_read_from_the_url():
    configuration = UmasConfiguration("umas://127.0.0.1?unit-identifier=3")
    assert configuration.port == 502
    assert configuration.unit_identifier == 3


def test_the_old_name_of_the_unit_identifier_still_works_with_a_warning(caplog):
    with caplog.at_level(logging.WARNING):
        configuration = UmasConfiguration("umas://127.0.0.1?unit_identifier=3")
    assert configuration.unit_identifier == 3
    assert (
        "Connection string option 'unit_identifier' is deprecated, use 'unit-identifier'"
        in caplog.text
    )


@pytest.mark.parametrize("value", ["256", "-1", "x"])
def test_a_unit_identifier_that_does_not_fit_a_byte_is_refused(value):
    with pytest.raises(ValueError, match="unit-identifier"):
        UmasConfiguration(f"umas://127.0.0.1?unit-identifier={value}")


def test_an_unknown_option_is_reported_and_ignored(caplog):
    with caplog.at_level(logging.WARNING):
        UmasConfiguration("umas://127.0.0.1?unit-id=3&request-timeout-ms=100")
    assert (
        "Connection string option 'unit-id' is not known to the umas driver and is ignored"
        in caplog.text
    )
    assert "request-timeout-ms" not in caplog.text


def test_a_repeated_option_is_reported_and_the_first_value_is_used(caplog):
    with caplog.at_level(logging.WARNING):
        configuration = UmasConfiguration(
            "umas://127.0.0.1?unit-identifier=3&unit-identifier=4"
        )
    assert configuration.unit_identifier == 3
    assert "Option 'unit-identifier' must be unique" in caplog.text


def test_unknown_options_are_reported_also_when_a_value_is_refused(caplog):
    with caplog.at_level(logging.WARNING):
        with pytest.raises(ValueError):
            UmasConfiguration("umas://127.0.0.1?unit-id=3&unit-identifier=999")
    assert "'unit-id' is not known to the umas driver" in caplog.text
