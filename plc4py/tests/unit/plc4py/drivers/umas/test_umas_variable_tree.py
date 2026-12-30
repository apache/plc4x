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
from typing import Dict, List

from plc4py.api.exceptions.exceptions import PlcDataTypeNotFoundException
from plc4py.drivers.umas.UmasConfiguration import UmasConfiguration
from plc4py.drivers.umas.UmasDevice import UmasDevice
from plc4py.drivers.umas.UmasVariables import (
    _ARRAY_COMPILED,
    MAX_TYPE_NESTING_DEPTH,
    UmasArrayVariable,
    UmasCustomVariable,
    UmasElementryVariable,
    UmasVariable,
    UmasVariableBuilder,
)
from plc4py.protocols.umas.readwrite.UmasDatatypeReference import (
    UmasDatatypeReference,
)
from plc4py.protocols.umas.readwrite.UmasUDTDefinition import UmasUDTDefinition
from plc4py.protocols.umas.readwrite.UmasUnlocatedVariableReference import (
    UmasUnlocatedVariableReference,
)

STRUCT_CLASS = 2
ARRAY_CLASS = 4
INT = 5
FIRST_CUSTOM_TYPE = 100


def struct_type(index: int) -> UmasDatatypeReference:
    return UmasDatatypeReference(
        2, 0, STRUCT_CLASS, FIRST_CUSTOM_TYPE + index, 6, f"T{index}"
    )


def member(name: str, data_type: int = INT) -> UmasUDTDefinition:
    return UmasUDTDefinition(data_type, 0, 0, 0, name)


def symbol(name: str, data_type: int) -> UmasUnlocatedVariableReference:
    return UmasUnlocatedVariableReference(data_type, 1, 0, 0, len(name), name)


def device() -> UmasDevice:
    return UmasDevice(UmasConfiguration("umas://127.0.0.1:502"))


def count_members(variable: UmasVariable) -> int:
    if not isinstance(variable, UmasCustomVariable):
        return 0
    return sum(1 + count_members(child) for child in variable.children.values())


def depth_of(variable: UmasVariable) -> int:
    if not isinstance(variable, UmasCustomVariable) or not variable.children:
        return 0
    return 1 + max(depth_of(child) for child in variable.children.values())


def test_a_nested_struct_is_listed_completely():
    types = [struct_type(0), struct_type(1)]
    definitions = {
        "T0": [member("inner", FIRST_CUSTOM_TYPE + 1), member("count")],
        "T1": [member("x"), member("y")],
    }
    tree = device()._generate_variable_tree(
        {"S": symbol("S", FIRST_CUSTOM_TYPE)}, types, definitions
    )
    assert set(tree["S"].children) == {"inner", "count"}
    assert set(tree["S"].children["inner"].children) == {"x", "y"}
    assert isinstance(tree["S"].children["count"], UmasElementryVariable)


def test_a_struct_containing_itself_is_listed_without_its_members_inside(caplog):
    types = [struct_type(0)]
    definitions = {"T0": [member("value"), member("next", FIRST_CUSTOM_TYPE)]}
    with caplog.at_level(logging.WARNING):
        tree = device()._generate_variable_tree(
            {"S": symbol("S", FIRST_CUSTOM_TYPE)}, types, definitions
        )
    assert set(tree["S"].children) == {"value", "next"}
    assert isinstance(tree["S"].children["next"], UmasCustomVariable)
    assert tree["S"].children["next"].children == {}
    assert "contains itself" in caplog.text


def test_members_are_listed_at_most_the_nesting_depth_deep():
    levels = MAX_TYPE_NESTING_DEPTH + 4
    types = [struct_type(i) for i in range(levels)]
    definitions = {
        f"T{i}": [member("next", FIRST_CUSTOM_TYPE + i + 1)] for i in range(levels - 1)
    }
    definitions[f"T{levels - 1}"] = [member("leaf")]
    tree = device()._generate_variable_tree(
        {"S": symbol("S", FIRST_CUSTOM_TYPE)}, types, definitions
    )
    assert depth_of(tree["S"]) == MAX_TYPE_NESTING_DEPTH


def test_the_tree_lists_members_for_at_most_its_cost_budget(caplog):
    # Four levels of structs, each holding twenty members of the next: 20^4 paths.
    levels, fan_out = 4, 20
    types = [struct_type(i) for i in range(levels)]
    definitions: Dict[str, List[UmasUDTDefinition]] = {
        f"T{i}": [
            member(f"m{m}", FIRST_CUSTOM_TYPE + i + 1 if i + 1 < levels else INT)
            for m in range(fan_out)
        ]
        for i in range(levels)
    }
    umas_device = device()
    umas_device.max_variable_tree_cost = 100 * 1030
    with caplog.at_level(logging.WARNING):
        tree = umas_device._generate_variable_tree(
            {
                "S1": symbol("S1", FIRST_CUSTOM_TYPE),
                "S2": symbol("S2", FIRST_CUSTOM_TYPE),
            },
            types,
            definitions,
        )
    # Every symbol is listed, the members only as far as the budget goes.
    assert set(tree) == {"S1", "S2"}
    assert 90 <= count_members(tree["S1"]) + count_members(tree["S2"]) <= 100
    assert "first members" in caplog.text


def test_an_array_member_costs_its_dimension_too():
    types = [
        struct_type(0),
        UmasDatatypeReference(
            20, 0, ARRAY_CLASS, FIRST_CUSTOM_TYPE + 1, 19, "ARRAY[1..10] OF INT"
        ),
    ]
    definitions = {
        "T0": [member(f"a{m}", FIRST_CUSTOM_TYPE + 1) for m in range(10)],
    }
    umas_device = device()
    # Room for nine array members (1024 + 2 + 64 each), not ten.
    umas_device.max_variable_tree_cost = 9 * (1024 + 2 + 64) + 100
    tree = umas_device._generate_variable_tree(
        {"S": symbol("S", FIRST_CUSTOM_TYPE)}, types, definitions
    )
    assert len(tree["S"].children) == 9
    assert all(
        isinstance(child, UmasArrayVariable) for child in tree["S"].children.values()
    )


def array_symbol_tree(type_name: str) -> UmasVariable:
    types = [
        UmasDatatypeReference(
            20, 0, ARRAY_CLASS, FIRST_CUSTOM_TYPE, len(type_name), type_name
        )
    ]
    tree = device()._generate_variable_tree(
        {"A": symbol("A", FIRST_CUSTOM_TYPE)}, types, {}
    )
    return tree["A"]


def test_an_array_type_name_gives_its_bounds():
    array = array_symbol_tree("ARRAY[1..10] OF INT")
    assert isinstance(array, UmasArrayVariable)
    assert (array.start_index, array.end_index) == (1, 10)


def test_an_array_type_name_may_start_below_zero():
    array = array_symbol_tree("ARRAY[-2..3] OF INT")
    assert (array.start_index, array.end_index) == (-2, 3)


@pytest.mark.parametrize(
    "type_name, element_type",
    [
        # An underscore belongs to the element type's name,
        ("ARRAY[1..10] OF MY_TYPE", "MY_TYPE"),
        # the characters between Z and a in ASCII do not.
        ("ARRAY[1..10] OF INT[X", "INT"),
        ("ARRAY[1..10] OF INT\\X", "INT"),
        ("ARRAY[1..10] OF INT]X", "INT"),
        ("ARRAY[1..10] OF INT^X", "INT"),
        ("ARRAY[1..10] OF INT`X", "INT"),
    ],
)
def test_an_array_type_name_gives_its_element_type(type_name, element_type):
    match = _ARRAY_COMPILED.match(type_name)
    assert match is not None
    assert match.group("data_type") == element_type


@pytest.mark.parametrize(
    "type_name",
    [
        "ARRAY[1xx10] OF INT",
        "ARRAY[..] OF INT",
        "STRUCT_ONE",
        "ARRAY[0.." + "9" * 5000 + "] OF INT",
    ],
)
def test_an_array_type_name_without_bounds_is_rejected(type_name):
    types = [
        UmasDatatypeReference(
            20, 0, ARRAY_CLASS, FIRST_CUSTOM_TYPE, len(type_name), type_name
        )
    ]
    builder = UmasVariableBuilder(
        "A", symbol("A", FIRST_CUSTOM_TYPE), types, {}, base_offset=0
    )
    with pytest.raises(PlcDataTypeNotFoundException, match="array type"):
        builder.build()
    # In the tree, the symbol is left out and the others stay.
    tree = device()._generate_variable_tree(
        {"A": symbol("A", FIRST_CUSTOM_TYPE), "B": symbol("B", INT)}, types, {}
    )
    assert set(tree) == {"B"}
