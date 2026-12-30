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

using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Threading;
using System.Threading.Tasks;
using org.apache.plc4net.spi.transports;

namespace org.apache.plc4net.transports.tcp
{
    /// <summary>
    /// The "tcp" transport.
    /// </summary>
    public class TcpTransport : ICancellableTransport
    {
        private readonly int _defaultPort;
        private readonly Func<string, CancellationToken, Task<IPAddress[]>> _lookup;

        public TcpTransport() : this(-1)
        {
        }

        /// <param name="defaultPort">
        /// Port to use when the connection string omits one (e.g. 502 for Modbus,
        /// 102 for S7).
        /// </param>
        public TcpTransport(int defaultPort) : this(defaultPort, Dns.GetHostAddressesAsync)
        {
        }

        /// <param name="lookup">
        /// Resolves a host name. A seam, so a test can stand in for DNS and, for example,
        /// make a lookup that never answers.
        /// </param>
        internal TcpTransport(int defaultPort, Func<string, CancellationToken, Task<IPAddress[]>> lookup)
        {
            _defaultPort = defaultPort;
            _lookup = lookup;
        }

        public virtual string TransportCode => "tcp";

        private const string ConnectTimeoutOption = "connect-timeout-ms";
        private const string NoDelayOption = "no-delay";
        private const string KeepAliveOption = "keep-alive";
        private const string SendBufferSizeOption = "send-buffer-size";
        private const string ReceiveBufferSizeOption = "receive-buffer-size";
        private const string LocalAddressOption = "local-address";
        private const string LocalPortOption = "local-port";

        private static readonly string[] SocketOptions =
        {
            ConnectTimeoutOption, NoDelayOption, KeepAliveOption, SendBufferSizeOption, ReceiveBufferSizeOption,
            LocalAddressOption, LocalPortOption
        };

        // keystore-password and trust-store-password are read to be refused: a password does not belong in a
        // connection string, keystore-password-env names the variable that holds it.
        private static readonly string[] TlsOptions =
        {
            "trust-store", "trust-store-type", "keystore", "keystore-type", "keystore-password",
            "trust-store-password", "keystore-password-env"
        };

        /// <inheritdoc />
        public IReadOnlyCollection<string> OptionNames
            => SocketOptions.Concat(TransportCode == "tls" ? TlsOptions : Array.Empty<string>())
                .Select(option => TransportOptions.Name(TransportCode, option)).ToArray();

        public string TransportName => "TCP/IP Socket Transport";

        public ITransportConfiguration CreateConfiguration(IReadOnlyDictionary<string, string> parameters)
        {
            var configuration = new TcpTransportConfiguration { DefaultPort = _defaultPort, Tls = TransportCode == "tls" };
            if (parameters == null)
            {
                return configuration;
            }

            // Transport options carry the transport code as their prefix, as in plc4j and plc4go:
            // tcp.connect-timeout-ms, tls.trust-store, and cotp.connect-timeout-ms when COTP runs over this
            // transport. The names are plc4j's TcpTransportConfiguration and TlsTransportConfiguration ones;
            // plc4go's TCP transport has only connect-timeout-ms, with a default of 1000 ms (plc4j: 5000).
            var code = TransportCode;
            configuration.ConnectTimeout = TransportOptions.GetInt(parameters, code, ConnectTimeoutOption, configuration.ConnectTimeout, 0);
            configuration.TcpNoDelay = TransportOptions.GetBool(parameters, code, NoDelayOption, configuration.TcpNoDelay);
            configuration.KeepAlive = TransportOptions.GetBool(parameters, code, KeepAliveOption, configuration.KeepAlive);
            configuration.SendBufferSize = TransportOptions.GetInt(parameters, code, SendBufferSizeOption, configuration.SendBufferSize, 0);
            configuration.ReceiveBufferSize = TransportOptions.GetInt(parameters, code, ReceiveBufferSizeOption, configuration.ReceiveBufferSize, 1);
            configuration.LocalAddress = TransportOptions.Get(parameters, code, LocalAddressOption) ?? configuration.LocalAddress;
            configuration.LocalPort = TransportOptions.GetInt(parameters, code, LocalPortOption, configuration.LocalPort, 0, 65535);
            if (configuration.Tls)
            {
                configuration.TlsTrustStore = TransportOptions.Get(parameters, code, "trust-store");
                configuration.TlsKeyStore = TransportOptions.Get(parameters, code, "keystore");
                var trustType = TransportOptions.Get(parameters, code, "trust-store-type") ?? "PEM";
                var keyType = TransportOptions.Get(parameters, code, "keystore-type") ?? "PKCS12";
                if (!string.Equals(trustType, "PEM", StringComparison.OrdinalIgnoreCase)
                    || !string.Equals(keyType, "PKCS12", StringComparison.OrdinalIgnoreCase))
                    throw new TransportException("TLS supports PEM trust stores and PKCS12 client key stores.");
                if (TransportOptions.Get(parameters, code, "keystore-password") != null
                    || TransportOptions.Get(parameters, code, "trust-store-password") != null)
                    throw new TransportException("Use keystore-password-env or a password provider instead of URL passwords.");
                var passwordEnvironment = TransportOptions.Get(parameters, code, "keystore-password-env");
                if (passwordEnvironment != null)
                {
                    if (string.IsNullOrWhiteSpace(configuration.TlsKeyStore))
                        throw new TransportException("keystore-password-env requires a client keystore.");
                    configuration.TlsKeyStorePasswordProvider = () => Environment.GetEnvironmentVariable(passwordEnvironment)
                        ?? throw new TransportException("The client keystore password environment variable is not set.");
                }
            }

            if (configuration.DefaultPort != -1
                && (configuration.DefaultPort < 1 || configuration.DefaultPort > 65535))
            {
                throw new TransportException(
                    $"default-port must be between 1 and 65535, but was {configuration.DefaultPort}.");
            }

            return configuration;
        }

        public ITransportInstance CreateTransportInstance(
            string transportConfig, ITransportConfiguration configuration)
        {
            if (!(configuration is TcpTransportConfiguration tcpConfiguration))
            {
                throw new TransportException(
                    $"Expected a {nameof(TcpTransportConfiguration)} but got {configuration?.GetType().Name ?? "null"}.");
            }

            var (host, port, driverConfig) = ParseAddress(transportConfig, tcpConfiguration.DefaultPort);

            var endPoint = new IPEndPoint(ResolveHost(host, tcpConfiguration), port);

            var instance = new TcpTransportInstance(endPoint, tcpConfiguration, tlsTargetHost: host);
            instance.SetDriverConfig(driverConfig);
            return instance;
        }

        public async Task<ITransportInstance> CreateTransportInstanceAsync(
            string address, ITransportConfiguration configuration, CancellationToken cancellationToken)
        {
            var config = (TcpTransportConfiguration)configuration;
            var (host, port, driverConfig) = ParseAddress(address, config.DefaultPort);
            using var deadline = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
            deadline.CancelAfter(config.ConnectTimeoutMillis);
            var endpoint = new IPEndPoint(await ResolveHostAsync(host, deadline.Token).ConfigureAwait(false), port);
            var instance = await Task.Run(() => new TcpTransportInstance(endpoint, config, cancellationToken, host), cancellationToken)
                .ConfigureAwait(false);
            instance.SetDriverConfig(driverConfig);
            return instance;
        }

        /// <summary>
        /// Splits "host:port/driver-config" into its parts. The port may be omitted when
        /// the driver supplies a default. Bracketed IPv6 literals are supported.
        /// </summary>
        internal static (string Host, int Port, string DriverConfig) ParseAddress(string address, int defaultPort)
        {
            if (string.IsNullOrWhiteSpace(address))
            {
                throw new TransportException("Transport address must not be empty.");
            }

            var driverConfig = string.Empty;
            var slash = address.IndexOf('/');
            if (slash >= 0)
            {
                driverConfig = address.Substring(slash);
                address = address.Substring(0, slash);
            }

            string host;
            int port;

            if (address.StartsWith("[", StringComparison.Ordinal))
            {
                // IPv6 literal, e.g. [::1]:502
                var closing = address.IndexOf(']');
                if (closing < 0)
                {
                    throw new TransportException($"Malformed IPv6 address '{address}'.");
                }
                host = address.Substring(1, closing - 1);
                var rest = address.Substring(closing + 1);
                if (rest.Length > 0 && !rest.StartsWith(":", StringComparison.Ordinal))
                {
                    throw new TransportException(
                        $"Malformed address '{address}': unexpected '{rest}' after ']'.");
                }
                port = rest.StartsWith(":", StringComparison.Ordinal)
                    ? ParsePort(rest.Substring(1))
                    : RequireDefaultPort(defaultPort, address);
            }
            else
            {
                var parts = address.Split(':');
                if (parts.Length == 1)
                {
                    host = parts[0];
                    port = RequireDefaultPort(defaultPort, address);
                }
                else if (parts.Length == 2)
                {
                    host = parts[0];
                    port = ParsePort(parts[1]);
                }
                else
                {
                    throw new TransportException(
                        $"Malformed address '{address}'. Use host, host:port, or [ipv6]:port.");
                }
            }

            if (string.IsNullOrWhiteSpace(host))
            {
                throw new TransportException($"Address '{address}' has no host part.");
            }

            return (host, port, driverConfig);
        }

        private static int RequireDefaultPort(int defaultPort, string address)
        {
            if (defaultPort <= 0)
            {
                throw new TransportException(
                    $"Address '{address}' has no port and the driver declares no default port.");
            }
            return defaultPort;
        }

        private static int ParsePort(string raw)
        {
            if (!int.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out var port)
                || port <= 0 || port > 65535)
            {
                throw new TransportException($"'{raw}' is not a valid port number.");
            }
            return port;
        }

        /// <summary>
        /// Resolves a host name and waits for the answer, but no longer than the
        /// configured connect timeout. A literal address needs no lookup.
        /// </summary>
        /// <remarks>
        /// The SPI is synchronous, so this blocks its caller. The lookup itself is async
        /// and cancellable, and runs on the thread pool so that no synchronization context
        /// on the calling thread can be needed to complete it. Expiry cancels the lookup
        /// rather than leaving the caller waiting on a resolver that never answers.
        /// </remarks>
        private IPAddress ResolveHost(string host, TcpTransportConfiguration configuration)
        {
            if (IPAddress.TryParse(host, out var literal))
            {
                return literal;
            }

            CancellationTokenSource? deadline = null;
            try
            {
                deadline = new CancellationTokenSource(configuration.ConnectTimeoutMillis);
                var token = deadline.Token;
                return Task.Run(() => ResolveHostAsync(host, token), token).GetAwaiter().GetResult();
            }
            catch (OperationCanceledException) when (deadline?.IsCancellationRequested == true)
            {
                throw new TransportException(
                    $"Resolving host '{host}' timed out after {configuration.ConnectTimeout} ms.");
            }
            finally
            {
                deadline?.Dispose();
            }
        }

        internal async Task<IPAddress> ResolveHostAsync(string host, CancellationToken cancellationToken)
        {
            if (IPAddress.TryParse(host, out var literal))
            {
                return literal;
            }

            IPAddress[] resolved;
            try
            {
                resolved = await _lookup(host, cancellationToken).ConfigureAwait(false);
            }
            catch (OperationCanceledException)
            {
                throw;
            }
            catch (Exception e)
            {
                throw new TransportException($"Unable to resolve host '{host}'.", e);
            }

            if (resolved.Length == 0)
            {
                throw new TransportException($"Host '{host}' did not resolve to any address.");
            }
            // Prefer IPv4: a v6-first resolver result would build a v6 socket that
            // cannot reach a v4-only PLC.
            return resolved.FirstOrDefault(a => a.AddressFamily == AddressFamily.InterNetwork)
                   ?? resolved[0];
        }
    }
}
