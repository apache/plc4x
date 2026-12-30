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

Then start the server, with its security directory on the host, and export its
certificate:

```sh
mkdir -p ~/.cache/opcua-it/security
docker run -d --rm --name plc4x-opcua-it -p 127.0.0.1:12686:12686 \
  -v ~/.cache/opcua-it/security:/tmp/server/security plc4x-milo-test:latest
# Once the server is up (it writes its key store on the first start):
docker exec plc4x-opcua-it keytool -exportcert -rfc -alias server-ai \
  -keystore /tmp/server/security/example-server.pfx -storetype pkcs12 -storepass password \
  > ~/.cache/opcua-it/server.pem
```

and run the tests:

```sh
# From plc4go/:
OPCUA_IT=1 \
OPCUA_IT_SECURITY_DIR=~/.cache/opcua-it/security \
OPCUA_IT_SERVER_CERTIFICATE=~/.cache/opcua-it/server.pem \
  go test -tags integration -count=1 ./tests/integration/opcua/
docker stop plc4x-opcua-it
```

`OPCUA_IT_HOST` (default `localhost:12686`) points the tests at another
server. The server advertises its endpoints with the host name `localhost`,
and the driver takes only an endpoint with the host, port and path it
connected to, so use `localhost`, not `127.0.0.1`.

The tests with a security policy create a client certificate each, put it into
the server's trust list (`pki/trusted/certs` in `OPCUA_IT_SECURITY_DIR`, which
the server picks up without a restart) and remove it afterwards; they pin the
server certificate with `server-certificate-file`. Without the two variables
they are skipped.

## Scope

- Security policy None, anonymous: connect, read scalar nodes of a few types,
  write them, read the written values back, and close.
- Basic256Sha256 with SignAndEncrypt and a username (`user`/`password1`):
  write and read back, a string larger than a chunk in both directions, a
  renewal of the channel with new keys (`channel-lifetime-ms=5000`), and
  close; a wrong password is refused.
- Anonymous with Basic256Sha256/Sign, Aes128_Sha256_RsaOaep/SignAndEncrypt
  and Aes256_Sha256_RsaPss with both modes.
- A pinned server certificate that is not the server's fails the connect.
- A username over security policy None: the server offers its UserName
  token policy there only with Basic128Rsa15, which the driver refuses, so
  the connect fails before the password goes out. The password encrypted to
  a trusted certificate over None is tested against a scripted server in
  `internal/opcua` (`TestConnection_none_usernameToATrustedCertificate`).
