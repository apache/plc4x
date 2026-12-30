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
"""
What the options code generated from a protocol's options specification
(protocols/<protocol>/src/main/resources/protocols/<protocol>/<protocol>.options) needs at runtime:
the reader of the connection-string options, the value parsers and the declarations.

The value parsers accept what plc4go's spi/options accepts, with the same messages. The connection
string is split into options by PlcConfiguration, as plc4go splits it.
"""

import logging
import re
from dataclasses import dataclass
from typing import Dict, Iterable, List, Optional, Sequence, Set

logger = logging.getLogger(__name__)


@dataclass(frozen=True)
class OptionDeclaration:
    """
    One connection option as the specification declares it. The generated code carries one per
    option of a driver, including the ones plc4py does not read, so tests can compare what a driver
    reads with what is declared.
    """

    # The option as it is written in a connection string.
    name: str
    # The type keyword of the specification: boolean, int, long, double, duration, string, file or enum.
    type: str
    # The default value as the specification writes it, None when there is none.
    default: Optional[str] = None
    # The connection string must set the option.
    required: bool = False
    # The value must not be logged.
    secret: bool = False
    # The reason plc4py does not read the option; None when it does.
    not_here: Optional[str] = None


@dataclass(frozen=True)
class TransportDeclaration:
    """
    One transport of a driver as the specification declares it, including the ones plc4py does not have.
    """

    code: str
    # The port used when the connection string names none.
    port: Optional[int] = None
    # The reason plc4py does not have the transport; None when it does.
    not_here: Optional[str] = None


class OptionReader:
    """
    Reads connection-string options and remembers which ones were asked for, so the ones nothing
    asked for can be reported, as plc4j and plc4go do.
    """

    def __init__(self, parameters: Dict[str, str], repeated: Iterable[str] = ()):
        """
        :param parameters: the options, the first value of each name.
        :param repeated: the names the connection string gives more than once.
        """
        self._parameters = dict(parameters)
        self._repeated: Set[str] = set(repeated)
        self._consumed: Set[str] = set()

    def get(self, name: str) -> Optional[str]:
        """
        The value of an option, or None when it was not supplied or is empty. Asking marks the
        option as read, whether or not it was supplied. A name given more than once is reported,
        as plc4go reports it, and its first value is used.
        """
        if name in self._repeated and name not in self._consumed:
            logger.warning("Option '%s' must be unique; the first value is used", name)
        self._consumed.add(name)
        value = self._parameters.get(name)
        if value is None or value == "":
            return None
        return value

    @property
    def read(self) -> Set[str]:
        """
        The names that were asked for.
        """
        return set(self._consumed)

    def unknown(self) -> List[str]:
        """
        The supplied options nothing asked for, sorted.
        """
        return sorted(name for name in self._parameters if name not in self._consumed)

    def report_unknown(
        self,
        protocol_code: str,
        declarations: Sequence[OptionDeclaration] = (),
    ) -> None:
        """
        Logs one warning per supplied option nothing read. A warning and never an error: a stray
        option must not break a connection that would otherwise work. An option the specification
        declares but plc4py does not read is reported with the reason.
        """
        not_here = {
            declaration.name: declaration.not_here
            for declaration in declarations
            if declaration.not_here is not None
        }
        for name in self.unknown():
            if name in not_here:
                logger.warning(
                    "Connection string option '%s' is ignored by the plc4py %s driver: %s",
                    name,
                    protocol_code,
                    not_here[name],
                )
            else:
                logger.warning(
                    "Connection string option '%s' is not known to the %s driver and is ignored",
                    name,
                    protocol_code,
                )


_UNSIGNED = re.compile(r"[0-9]+")
_SIGNED = re.compile(r"[+-]?[0-9]+")
_DECIMAL = re.compile(r"-?[0-9]+(\.[0-9]+)?")


def parse_unsigned(name: str, value: str, minimum: int, maximum: int) -> int:
    """
    Parses a whole number from minimum to maximum, without a sign.
    """
    if _UNSIGNED.fullmatch(value) is not None:
        parsed = int(value)
        if minimum <= parsed <= maximum:
            return parsed
    raise ValueError(
        f"{name} must be a whole number from {minimum} to {maximum}. Was {value}"
    )


def parse_signed(name: str, value: str, minimum: int, maximum: int) -> int:
    """
    Parses a whole number from minimum to maximum.
    """
    if _SIGNED.fullmatch(value) is not None:
        parsed = int(value)
        if minimum <= parsed <= maximum:
            return parsed
    raise ValueError(
        f"{name} must be a whole number from {minimum} to {maximum}. Was {value}"
    )


def parse_boolean(name: str, value: str) -> bool:
    """
    Accepts true and false, in any case, and nothing else: plc4j reads a boolean option with
    Boolean.parseBoolean, so a "1" or a "yes" that switched an option on here would leave it off
    there.
    """
    if value.lower() == "true":
        return True
    if value.lower() == "false":
        return False
    raise ValueError(f"{name} must be true or false. Was {value}")


def parse_double(name: str, value: str) -> float:
    """
    Parses a decimal number with an optional fraction; no exponent, no NaN, no infinity.
    """
    if _DECIMAL.fullmatch(value) is None:
        raise ValueError(f"{name} must be a decimal number. Was {value}")
    return float(value)


def parse_choice(name: str, value: str, *values: str) -> str:
    """
    Accepts one of the values in any case, and returns it as the specification writes it.
    """
    for candidate in values:
        if candidate.lower() == value.lower():
            return candidate
    raise ValueError(f"{name} must be one of {', '.join(values)}. Was {value}")


def parse_enum(name: str, value: str, *values: str) -> str:
    """
    Accepts exactly one of the values, in the same case, as plc4j's Enum.valueOf does.
    """
    if value in values:
        return value
    raise ValueError(f"{name} must be one of {', '.join(values)}. Was {value}")
