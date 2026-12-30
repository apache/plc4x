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
import re
from dataclasses import InitVar, dataclass, field
from typing import Dict, Optional, Set
from urllib.parse import unquote_plus

# protocol[:transport]://authority[/path][?options]
_CONNECTION_STRING = re.compile(
    r"^(?P<protocol>[^:/?#]*)(:(?P<transport>[^:/?#]*))?://(?P<authority>[^/?#]*)[^?#]*(\?(?P<options>[^#]*))?"
)


@dataclass
class PlcConfiguration:
    url: InitVar[str]
    protocol: Optional[str] = None
    transport: Optional[str] = None
    host: Optional[str] = None
    port: Optional[int] = None
    parameters: Dict[str, str] = field(default_factory=lambda: {})
    # The option names the connection string sets more than once; parameters holds the first value.
    repeated_parameters: Set[str] = field(default_factory=set)

    def __post_init__(self, url):
        self._parse_configuration(url)

    def _parse_configuration(self, url):
        matches = _CONNECTION_STRING.search(url)
        if matches is None:
            raise ValueError(f"Not a connection string: {url}")

        self.protocol = matches.group("protocol")

        if matches.group("transport") is not None:
            self.transport = matches.group("transport")

        # host[:port], the host as written (plc4go keeps its case); an IPv6 address is in brackets
        host, colon, port = matches.group("authority").rpartition(":")
        if not colon or "]" in port:
            host, port = matches.group("authority"), ""
        self.host = host
        if port != "":
            if not port.isdigit():
                raise ValueError(f"Invalid port {port!r} in connection string {url}")
            self.port = int(port)

        self.parameters, self.repeated_parameters = parse_options(
            matches.group("options") or ""
        )


def parse_options(query: str):
    """
    Splits the options of a connection string as plc4go does (url.Values): '&' separates them, the
    first '=' separates name and value, both are percent-decoded ('+' is a space), names keep their
    case, a bare name has an empty value and the first of a repeated name counts.

    :return: the options, first value per name, and the names that were given more than once.
    """
    parameters: Dict[str, str] = {}
    repeated: Set[str] = set()
    for item in query.split("&"):
        if item == "":
            continue
        name, _, value = item.partition("=")
        name = unquote_plus(name)
        value = unquote_plus(value)
        if name in parameters:
            repeated.add(name)
            continue
        parameters[name] = value
    return parameters, repeated
