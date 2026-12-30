<!--
  Licensed to the Apache Software Foundation (ASF) under one
  or more contributor license agreements.  See the NOTICE file
  distributed with this work for additional information
  regarding copyright ownership.  The ASF licenses this file
  to you under the Apache License, Version 2.0 (the
  "License"); you may not use this file except in compliance
  with the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing,
  software distributed under the License is distributed on an
  "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
  KIND, either express or implied.  See the License for the
  specific language governing permissions and limitations
  under the License.
  -->

# OPC UA Integration Tests

End-to-end tests of the plc4go OPC UA driver against a real OPC UA server: the
Eclipse Milo test server that the plc4j OPC UA tests start
(`plc4j/drivers/opcua/src/test/java/org/apache/plc4x/java/opcua/MiloTestContainer.java`).

## How to run

The plc4j tests build the server image `plc4x-milo-test` (about 360 MB) the
first time they run; run them once to get it:

```sh
# From the repository root:
./mvnw -P with-java -pl :plc4j-driver-opcua -am test -Dtest=OpcuaPlcDriverTest -Dsurefire.failIfNoSpecifiedTests=false
```

Then start the server and run the tests:

```sh
docker run -d --rm --name plc4x-opcua-it -p 127.0.0.1:12686:12686 plc4x-milo-test:latest
# From plc4go/:
OPCUA_IT=1 go test -tags integration -count=1 ./tests/integration/opcua/
docker stop plc4x-opcua-it
```

`OPCUA_IT_HOST` (default `localhost:12686`) points the tests at another
server. The server advertises its endpoints with the host name `localhost`,
and the driver takes only an endpoint with the host, port and path it
connected to, so use `localhost`, not `127.0.0.1`.

## Scope

Security policy None with anonymous access: connect, read scalar nodes of a few
types, write them, read the written values back, and close.
