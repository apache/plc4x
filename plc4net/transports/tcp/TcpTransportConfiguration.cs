//
// Licensed to the Apache Software Foundation (ASF) under one
// or more contributor license agreements.  See the NOTICE file
// distributed with this work for additional information
// regarding copyright ownership.  The ASF licenses this file
// to you under the Apache License, Version 2.0 (the
// "License"); you may not use this file except in compliance
// with the License.  You may obtain a copy of the License at
//
//      https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.
//

using System.Threading;
using org.apache.plc4net.spi.transports;

namespace org.apache.plc4net.transports.tcp
{
    /// <summary>
    /// Settings for the TCP transport, set by the options <c>&lt;transport&gt;.connect-timeout-ms</c>,
    /// <c>.no-delay</c>, <c>.keep-alive</c>, <c>.send-buffer-size</c>, <c>.receive-buffer-size</c>,
    /// <c>.local-address</c> and <c>.local-port</c>, the names of plc4j's TcpTransportConfiguration. The
    /// connect timeout defaults to plc4go's 1000 ms. Keep-alive is on and the send buffer is the system's,
    /// as plc4go's sockets have them; plc4j defaults keep-alive to false and the send buffer to 81920.
    /// </summary>
    public class TcpTransportConfiguration : ITransportConfiguration
    {
        /// <summary>Port used when the connection string does not name one.</summary>
        public int DefaultPort { get; set; } = -1;
        /// <summary>Enable TLS with normal platform certificate and hostname validation.</summary>
        public bool Tls { get; set; }
        public string? TlsTargetHost { get; set; }
        /// <summary>Optional explicit private CA trust policy; null uses platform trust.</summary>
        public System.Security.Cryptography.X509Certificates.X509ChainPolicy? TlsChainPolicy { get; set; }
        /// <summary>Caller-owned client identity and optional intermediate chain; exactly one private key is required.</summary>
        public System.Security.Cryptography.X509Certificates.X509CertificateCollection? TlsClientCertificates { get; set; }
        /// <summary>PEM bundle of explicitly trusted CA certificates, replacing platform roots.</summary>
        public string? TlsTrustStore { get; set; }
        /// <summary>PKCS#12/PFX client certificate and private key file.</summary>
        public string? TlsKeyStore { get; set; }
        /// <summary>Obtains the client key-store password without embedding it in the URL.</summary>
        public System.Func<string?>? TlsKeyStorePasswordProvider { get; set; }

        /// <summary>
        /// Time in milliseconds allowed for resolving the host name and, separately, for
        /// establishing the TCP connection. Zero or less means no timeout of our own; the
        /// operating system's limit still applies.
        /// </summary>
        public int ConnectTimeout { get; set; } = 1000;

        /// <summary><see cref="ConnectTimeout"/> in the form a <c>CancellationTokenSource</c> takes.</summary>
        internal int ConnectTimeoutMillis => ConnectTimeout > 0 ? ConnectTimeout : Timeout.Infinite;

        /// <summary>Disable Nagle's algorithm. On by default: PLC traffic is small and latency sensitive.</summary>
        public bool TcpNoDelay { get; set; } = true;

        public bool KeepAlive { get; set; } = true;

        /// <summary>Socket send buffer size; 0 leaves the OS default in place.</summary>
        public int SendBufferSize { get; set; }

        /// <summary>
        /// Size of the ring buffer between the read loop and the codec, and of the
        /// socket receive buffer.
        /// </summary>
        public int ReceiveBufferSize { get; set; } = 81920;

        /// <summary>Optional local address to bind to before connecting.</summary>
        public string? LocalAddress { get; set; }

        public int LocalPort { get; set; }
    }
}
