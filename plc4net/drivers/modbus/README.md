<!--
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements. See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License. You may obtain a copy of the License at

https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
-->

# PLC4Net Modbus

The protocol code selects framing independently of the transport:

| Protocol | Transports | Default transport |
| --- | --- | --- |
| `modbus-tcp` | `tcp`, `udp`, `tls` | `tcp` |
| `modbus-rtu` | `serial`, `tcp`, `udp`, `tls` | `serial` |
| `modbus-ascii` | `serial`, `tcp`, `udp`, `tls` | `serial` |

The transports, their default ports and the connection options come from
`protocols/modbus/.../modbus.options`, the description plc4j, plc4go and plc4py
use too; `model/ModbusOptions.cs` is generated from it
(`tools/code-gen/generate_protocol_models.py`). The options, with the
names, defaults and accepted values of plc4j and plc4go:

| Option | Default | Accepted |
| --- | --- | --- |
| `request-timeout-ms` | `5000` | 1 to 2147483647 |
| `default-unit-identifier` | `1` | 0 to 255, for every protocol code |
| `ping-address` | `holding-register:1:INT` | a tag address (plc4j and plc4go ping `4x00001:BOOL`; plc4net cannot read a holding register as BOOL yet) |
| `default-payload-byte-order` | `BIG_ENDIAN` | `BIG_ENDIAN`, `LITTLE_ENDIAN`, `BIG_ENDIAN_BYTE_SWAP`, `LITTLE_ENDIAN_BYTE_SWAP`, exactly so written |
| `max-coils-per-request` | `2000` | 0 to 65535 (see below) |
| `max-registers-per-request` | `125` | 0 to 65535 (see below) |
| `single-coil-write` | `false` | `true` or `false` in any case |

A whole number is digits only, with no sign or blanks. An empty value is the
default. A write of one coil uses write multiple coils (0x0F) unless
`single-coil-write=true`, which uses write single coil (0x05) and checks the
echo. A unit identifier outside 1 to 247 is accepted, as in plc4j and plc4go,
but a request to it over `modbus-rtu` or `modbus-ascii` is refused: no serial
device answers there.

An option this driver does not know is ignored without a warning, so a
misspelt name or one of the older names `unit-identifier` and
`request-timeout` leaves the default in place. As in every plc4net driver,
option names match in any case, a bare `?single-coil-write` means `true`, and
of a repeated option the last one counts (plc4j and plc4go take the first).

For example, `modbus-rtu:tcp://localhost:502` sends RTU frames over TCP.
The peer must support the selected combination. Network transports use port
502 by default; TLS uses port 802. TLS validates the server certificate and
hostname using platform trust by default. Applications constructing a
`TcpTransportConfiguration` directly can supply `TlsChainPolicy` for an
explicit private trust policy. There is no URL option to disable validation.

### Client certificates and private trust

Use `tls.trust-store` for a PEM bundle containing the trusted CA certificates.
It replaces platform trust roots for this connection; certificate chain and
hostname checks remain enabled. The supported `tls.trust-store-type` is `PEM`.

Use `tls.keystore` for a PKCS#12/PFX client certificate with its private key.
The supported `tls.keystore-type` is `PKCS12`. For an encrypted file,
`tls.keystore-password-env` names an environment variable containing its password.
Passwords in URL parameters are rejected. Percent-encode file paths when placing
them in a connection string. Files are loaded for each connection, allowing a
new connection to use rotated certificates.

Applications constructing `TcpTransportConfiguration` directly may instead
provide `TlsClientCertificates` and `TlsKeyStorePasswordProvider` to integrate
with a secret store. Caller-supplied certificates and chain policies remain
caller-owned and must stay alive until the connection closes. File-loaded
certificates are released by the transport. A trust file cannot be combined
with `TlsChainPolicy`; a client key store cannot be combined with
`TlsClientCertificates`. Missing files, unusable passwords, empty trust files
and client certificates without private keys fail the connection.
The client PFX or programmatic collection must contain exactly one identity
with a private key and may include public intermediate CA certificates. The
transport supplies those intermediates explicitly during the TLS handshake;
it does not rely on a machine-wide intermediate cache or network downloads.

These options provide certificate-based mutual TLS. Java JKS stores and TLS-PSK
are not supported by this transport.

## Reads and file records

Reads combine tags within an address window with the same area, unit identifier
and byte order, including gaps between tags, matching the Java and Go optimizers.
The window starts at the first tag and defaults to 125 registers or 2,000 bits.
Use `max-registers-per-request` and `max-coils-per-request` to lower the merge
window for a device. Zero uses the default; values above the protocol ceiling
are clamped. These options control merging and do not split an individual tag.
Gap addresses must be readable by the device. Lower the window to avoid merging
across unsupported addresses. Bit results use each tag's actual bit offset.
Extended-register windows are additionally limited to 123 registers and split
at file boundaries.

Extended-register flat addresses map to file `address / 10000 + 1` and record
`address % 10000`. Selections crossing a file boundary are split into separate
requests. The last supported flat address is 655349999; a selection extending
beyond that address is rejected.

## Ping, subscriptions and identification

`ModbusConnectionBase.PingAsync` reads `ping-address`, which defaults to
`holding-register:1:INT` (see above). Choose an address supported by the device. Timeout,
cancellation and device errors are propagated to the caller.

Subscriptions use the shared polling subscription manager. Cyclic subscriptions
publish sampled results; change-of-state subscriptions publish changes after
their initial baseline. The default change-of-state sampling interval is
1,000 ms, configurable with `subscription-polling-interval-ms`. Only
plc4net has this option, so `modbus.options` does not declare it: plc4j polls
change-of-state subscriptions every 1,000 ms without an option for it, and
plc4go has no Modbus subscriptions. Changes between
samples can be missed. Closing the connection stops its subscriptions.

`ModbusTcpConnection.IdentifyAsync` reads basic device identification using
FC 43/14 and follows paginated replies. It returns raw bytes indexed by object
ID and rejects stale or duplicate objects and non-advancing pagination.
`ModbusTcpDriver.DiscoverAsync` accepts one connection string or an explicit
list of endpoints. The list overload probes sequentially and returns either
objects or an error for each endpoint. This is explicit endpoint probing,
not subnet scanning or broadcast discovery. Devices without FC 43/14 support
can still support ordinary reads and writes.

The regression suite uses fixed wire examples, test transports and local
TCP/UDP/TLS peers. Physical PLC, serial-adapter and gateway interoperability
still require hardware validation.
