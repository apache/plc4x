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
using System.Collections;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Extensions.Logging;
using org.apache.plc4net.api.metadata;
using org.apache.plc4net.api.value;
using org.apache.plc4net.drivers.s7.readwrite.model;
using org.apache.plc4net.exceptions;
using org.apache.plc4net.messages;
using org.apache.plc4net.model;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.drivers.functions;
using org.apache.plc4net.spi.drivers.messages;
using org.apache.plc4net.spi.drivers.messages.items;
using org.apache.plc4net.spi.drivers.options;
using org.apache.plc4net.spi.drivers.subscriptions;
using org.apache.plc4net.spi.generation;
using org.apache.plc4net.spi.model.values;
using org.apache.plc4net.spi.transports;
using org.apache.plc4net.transports.cotp;
using org.apache.plc4net.types;

namespace org.apache.plc4net.drivers.s7
{
    /// <summary>
    /// An S7 connection: S7comm over the ISO-on-TCP session that the COTP transport sets up.
    /// </summary>
    /// <remarks>
    /// <para>
    /// Messages are encoded and decoded by types generated from <c>s7.mspec</c>.
    /// A read or write of several tags is cut
    /// into jobs that each fit the PDU length the CPU granted, and the jobs go out one after the
    /// other: the connection keeps one request outstanding.
    /// </para>
    /// <para>
    /// Connection string parameters, with the names of plc4j and plc4go, which read the rack, slot,
    /// device group and TSAP under the COTP transport's prefix: <c>cotp.remote-rack</c> and
    /// <c>cotp.remote-slot</c> (0 and 0), <c>cotp.local-rack</c> and <c>cotp.local-slot</c> (1 and 1),
    /// <c>cotp.remote-device-group</c> and <c>cotp.local-device-group</c> (<c>PG_OR_PC</c>, <c>OS</c> or
    /// <c>OTHERS</c>; <c>PG_OR_PC</c> and <c>OTHERS</c>; plc4j only), <c>cotp.remote-tsap</c> and
    /// <c>cotp.local-tsap</c> (hexadecimal, replacing what the rack, slot and device group give; plc4j only),
    /// <c>pdu-size</c> (1024), <c>max-amq-caller</c> and <c>max-amq-callee</c> (8), <c>read-timeout-ms</c>
    /// (10000, plc4j only), and, read only by plc4net, <c>subscription-polling-interval-ms</c> (1000) and
    /// <c>ping-address</c> (%M0:BYTE).
    /// </para>
    /// </remarks>
    public sealed class S7Connection : ConnectionBase, PlcReader, PlcWriter
    {
        private static readonly DefaultPlcConnectionMetadata Metadata = new DefaultPlcConnectionMetadata
        {
            CanRead = true,
            CanWrite = true,
            CanSubscribe = true
        };

        private const int InitialPollIntervalMs = 2;
        private const int MaximumPollIntervalMs = 20;
        private const int DefaultReadTimeoutMs = 10000;
        private const int DefaultPduSize = 1024;
        private const int DefaultMaxAmq = 8;

        // The PDU length plc4j and plc4go ask a LOGO for when pdu-size is the default.
        private const int LogoPduSize = 480;

        // The smallest PDU length S7 CPUs negotiate (S7-200, LOGO and the smallest S7-300), plc4j's MIN_PDU_SIZE.
        private const int MinimumPduSize = 240;

        // The device groups of plc4j's DeviceGroup: PG_OR_PC = 0x01, OS = 0x02, OTHERS = 0x03.
        private const int DefaultLocalDeviceGroup = 0x03;
        private const int DefaultRemoteDeviceGroup = 0x01;

        // What a job costs besides its items: the ten header bytes and the two of the parameter
        // (function code, item count); an acknowledgement has two more header bytes. An S7-ANY
        // item in the request is twelve bytes, a data item four bytes plus its data, which is
        // padded to an even length unless it is the final item.
        private const int JobSize = 12;
        private const int AckSize = 14;
        private const int AddressItemSize = 12;
        private const int DataItemHeaderSize = 4;

        private readonly int _remoteRack;
        private readonly int _remoteSlot;
        private readonly int _localRack;
        private readonly int _localSlot;
        private readonly int _remoteDeviceGroup;
        private readonly int _localDeviceGroup;
        private readonly int _remoteTsap;
        private readonly int _localTsap;
        private readonly int _requestedPduSize;
        private readonly ControllerType _controllerType;
        private readonly int _maxAmqCaller;
        private readonly int _maxAmqCallee;
        private readonly int _readTimeoutMs;
        private readonly S7Tag _pingTag;

        // The CPU takes one job at a time from this connection; the gate keeps two callers from
        // interleaving their jobs on the wire.
        private readonly SemaphoreSlim _exchangeGate = new SemaphoreSlim(1, 1);
        private readonly S7MessageCodec _codec;
        private readonly PollingSubscriptionManager _subscriptions;
        private readonly ConcurrentDictionary<byte, S7CyclicSubscription> _nativeSubscriptions = new();
        private readonly Dictionary<byte, S7PayloadUserDataItemCyclicServicesPush> _earlyCyclicPushes = new();
        private readonly object _earlyCyclicLock = new();
        private readonly object _nativeLifecycleLock = new();
        private readonly SemaphoreSlim _alarmLifecycleGate = new SemaphoreSlim(1, 1);
        private readonly CancellationTokenSource _nativeStop = new();
        private Task? _nativePump;
        private S7AlarmSubscription? _alarmSubscription;
        private int _pendingCyclicSubscriptions;
        private int _closed;
        private int _disposed;
        private int _nativePumpStopped;

        // Set by an async transport's read thread. The exchange loop owns clearing it.
        private TaskCompletionSource<bool>? _dataArrival;
        private int _tpduReference;
        private ushort _expectedTpduReference;
        private bool _expectedUserData;
        private S7Response? _response;

        public S7Connection(ConnectionString connectionString, ITransportInstance transport)
            : base(connectionString, transport)
        {
            // Record configuration only. The COTP handshake and Setup Communication happen in
            // OnConnect, which the driver invokes after construction: no I/O here.
            _remoteRack = NumberParameter(connectionString, "cotp.remote-rack", 0, int.MinValue, int.MaxValue);
            _remoteSlot = NumberParameter(connectionString, "cotp.remote-slot", 0, int.MinValue, int.MaxValue);
            _localRack = NumberParameter(connectionString, "cotp.local-rack", 1, int.MinValue, int.MaxValue);
            _localSlot = NumberParameter(connectionString, "cotp.local-slot", 1, int.MinValue, int.MaxValue);
            _remoteDeviceGroup = DeviceGroupParameter(connectionString, "cotp.remote-device-group", DefaultRemoteDeviceGroup);
            _localDeviceGroup = DeviceGroupParameter(connectionString, "cotp.local-device-group", DefaultLocalDeviceGroup);
            _remoteTsap = TsapParameter(connectionString, "cotp.remote-tsap");
            _localTsap = TsapParameter(connectionString, "cotp.local-tsap");
            _requestedPduSize = NumberParameter(connectionString, "pdu-size", DefaultPduSize, 0, ushort.MaxValue);
            _controllerType = ControllerTypeParameter(connectionString, "controller-type");
            // A LOGO only works with a small PDU: plc4j and plc4go ask it for 480 bytes when pdu-size is the default
            // length (also when it was written out).
            if (_controllerType == ControllerType.LOGO && _requestedPduSize == DefaultPduSize)
            {
                _requestedPduSize = LogoPduSize;
            }
            _maxAmqCaller = NumberParameter(connectionString, "max-amq-caller", DefaultMaxAmq, 0, ushort.MaxValue);
            _maxAmqCallee = NumberParameter(connectionString, "max-amq-callee", DefaultMaxAmq, 0, ushort.MaxValue);
            _readTimeoutMs = NumberParameter(connectionString, "read-timeout-ms", DefaultReadTimeoutMs, 1, int.MaxValue);
            _pingTag = S7Tag.Parse(connectionString.GetParameter("ping-address") ?? "%M0:BYTE");

            // Until Setup Communication is answered, the codec takes messages up to the requested PDU length, and
            // at least up to the smallest one a CPU grants: a pdu-size of 0 (or below what the answer to Setup
            // Communication takes) would drop that answer.
            _codec = new S7MessageCodec(transport, OnMessage, Math.Max(_requestedPduSize, MinimumPduSize));
            var subscriptionInterval = NumberParameter(connectionString,
                "subscription-polling-interval-ms", 1000, 1, int.MaxValue);
            _subscriptions = new PollingSubscriptionManager(this, Parse,
                TimeSpan.FromMilliseconds(subscriptionInterval),
                ex => Logger.LogWarning(ex, "S7 polling subscription failed"));
        }

        /// <summary>The PDU length the CPU granted in Setup Communication, in bytes; 0 before that.</summary>
        public int NegotiatedPduLength { get; private set; }

        // ── Connection string ──────────────────────────────────

        /// <summary>
        /// Reads a whole-number parameter. A value that is present but not a number, or out of
        /// range, is an error rather than a silent default: a mistyped slot would address the
        /// wrong CPU.
        /// </summary>
        private static readonly System.Text.RegularExpressions.Regex SignedDigits =
            new(@"\A[+-]?[0-9]+\z", System.Text.RegularExpressions.RegexOptions.CultureInvariant);

        private static readonly System.Text.RegularExpressions.Regex UnsignedDigits =
            new(@"\A[0-9]+\z", System.Text.RegularExpressions.RegexOptions.CultureInvariant);

        private static int NumberParameter(
            ConnectionString connectionString, string name, int defaultValue, int min, int max)
        {
            var raw = connectionString.GetParameter(name);
            if (raw == null)
            {
                return defaultValue;
            }
            // As plc4go parses them: strconv.ParseInt for rack and slot (a sign is allowed), ParseUint for the rest;
            // neither takes blanks.
            var digits = name.StartsWith("cotp.", StringComparison.Ordinal) ? SignedDigits : UnsignedDigits;
            if (!digits.IsMatch(raw)
                || !int.TryParse(raw, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out var value))
            {
                throw new PlcConnectionException($"{name} must be a whole number, but was '{raw}'.");
            }
            if (value < min || value > max)
            {
                throw new PlcConnectionException($"{name} must be between {min} and {max}, but was {value}.");
            }
            return value;
        }

        /// <summary>
        /// A device group, written as plc4j and plc4go write it: <c>PG_OR_PC</c>, <c>OS</c> or <c>OTHERS</c>, in
        /// that case.
        /// </summary>
        private static int DeviceGroupParameter(ConnectionString connectionString, string name, int defaultValue)
        {
            var raw = connectionString.GetParameter(name);
            if (raw == null)
            {
                return defaultValue;
            }
            return OptionParsers.ParseEnum(name, raw, "PG_OR_PC", "OS", "OTHERS") switch
            {
                "PG_OR_PC" => 0x01,
                "OS" => 0x02,
                _ => 0x03
            };
        }

        /// <summary>The controller type, written as plc4j and plc4go write it; <c>ANY</c> when it is not set.</summary>
        private static ControllerType ControllerTypeParameter(ConnectionString connectionString, string name)
        {
            var raw = connectionString.GetParameter(name);
            if (raw == null)
            {
                return ControllerType.ANY;
            }
            return OptionParsers.ParseEnum(name, raw, "ANY", "S7_200", "S7_300", "S7_400", "S7_1200", "S7_1500", "LOGO")
                switch
                {
                    "S7_200" => ControllerType.S7_200,
                    "S7_300" => ControllerType.S7_300,
                    "S7_400" => ControllerType.S7_400,
                    "S7_1200" => ControllerType.S7_1200,
                    "S7_1500" => ControllerType.S7_1500,
                    "LOGO" => ControllerType.LOGO,
                    _ => ControllerType.ANY
                };
        }

        /// <summary>
        /// Whether the controller speaks the S7 UserData services (block list, alarms, cyclic subscriptions). As in
        /// plc4go and plc4j, a controller type set to S7_200 or LOGO says it does not. plc4net does not identify the
        /// controller, so with ANY it assumes the services are there and leaves the answer to the CPU.
        /// </summary>
        internal static bool HasUserDataServices(ControllerType controllerType)
            => controllerType != ControllerType.S7_200 && controllerType != ControllerType.LOGO;

        private void RequireUserDataServices()
        {
            if (!HasUserDataServices(_controllerType))
            {
                throw new S7DriverException(
                    $"The S7 UserData services (block list, alarms, cyclic subscriptions) are not available on a {_controllerType} (controller-type).");
            }
        }

        /// <summary>A TSAP, written in hexadecimal (<c>0x0300</c>); 0 when the parameter is absent.</summary>
        private static int TsapParameter(ConnectionString connectionString, string name)
        {
            var raw = connectionString.GetParameter(name);
            if (raw == null)
            {
                return 0;
            }
            var hex = raw.StartsWith("0x", StringComparison.OrdinalIgnoreCase) ? raw.Substring(2) : raw;
            if (!int.TryParse(hex, NumberStyles.HexNumber, CultureInfo.InvariantCulture, out var value)
                || value < 0 || value > 0xFFFF)
            {
                throw new PlcConnectionException($"{name} must be a hexadecimal TSAP such as 0x0300, but was '{raw}'.");
            }
            return value;
        }

        /// <summary>
        /// The TSAP of plc4j's S7TsapIdEncoder and plc4go's encodeS7TsapId: the device group in the high byte, the
        /// rack in the high nibble of the low byte and the slot in the low nibble. As there, a rack or slot that
        /// does not fit its four bits is not refused: the bits of a larger rack reach the device group's byte, and
        /// only the low 16 bits are sent.
        /// </summary>
        internal static int EncodeTsap(int deviceGroup, int rack, int slot)
            => (deviceGroup << 8) | (rack << 4) | (slot & 0x0F);

        // ── Connect ────────────────────────────────────────────

        protected override void OnConnect()
        {
            // S7 needs the COTP session: its handshake is part of the protocol, and nothing
            // works without it.
            if (!(TransportInstance is CotpTransportInstance cotp))
            {
                throw new PlcConnectionException(
                    "The S7 driver requires the 'cotp' transport, but got '" +
                    TransportInstance.GetType().Name + "'.");
            }

            // An explicit TSAP replaces the one that the rack, slot and device group give.
            var localTsap = _localTsap != 0 ? _localTsap : EncodeTsap(_localDeviceGroup, _localRack, _localSlot);
            var remoteTsap = _remoteTsap != 0 ? _remoteTsap : EncodeTsap(_remoteDeviceGroup, _remoteRack, _remoteSlot);

            cotp.Open(
                localTsapHi: (byte)((localTsap >> 8) & 0xFF),
                localTsapLo: (byte)(localTsap & 0xFF),
                remoteTsapHi: (byte)((remoteTsap >> 8) & 0xFF),
                remoteTsapLo: (byte)(remoteTsap & 0xFF));

            if (TransportInstance is IAsyncTransportInstance asyncTransport)
            {
                // The callback only releases the exchange loop; parsing remains on that loop,
                // never on the transport's read thread.
                asyncTransport.RegisterDataListener(OnDataArrival);
                asyncTransport.RegisterDisconnectListener(ex => Logger.LogWarning(ex, "The S7 transport disconnected"));
            }

            // A CPU ignores Read Var and Write Var until Setup Communication has run.
            PerformSetupCommunication();
        }

        private void PerformSetupCommunication()
        {
            var reference = NextTpduReference();
            var request = new S7MessageRequest(
                reference,
                new S7ParameterSetupCommunication(
                    (ushort)_maxAmqCaller, (ushort)_maxAmqCallee, (ushort)_requestedPduSize),
                null);

            S7Response response;
            try
            {
                response = ExchangeAsync(request, reference, CancellationToken.None).GetAwaiter().GetResult();
            }
            catch (TimeoutException ex)
            {
                throw new PlcConnectionException(
                    "No answer to S7 Setup Communication: the CPU may not permit PUT/GET access, " +
                    "or the rack, slot or TSAP is wrong.", ex);
            }
            catch (S7DriverException ex)
            {
                throw new PlcConnectionException(ex.Message, ex);
            }

            if (response.HasError)
            {
                throw new PlcConnectionException(
                    $"S7 Setup Communication was refused: error 0x{response.ErrorClass:X2}{response.ErrorCode:X2}"
                    + DescribeHeaderError(response.ErrorClass, response.ErrorCode) + ".");
            }
            if (!(response.Parameter is S7ParameterSetupCommunication setup))
            {
                throw new PlcConnectionException("The answer to S7 Setup Communication carried no setup parameter.");
            }

            // A pdu-size of 0 asks for no limit of this side, as in plc4j: the CPU's length is taken.
            if (setup.PduLength == 0 || (_requestedPduSize > 0 && setup.PduLength > _requestedPduSize))
            {
                throw new PlcConnectionException(
                    $"S7 Setup Communication returned an invalid PDU length {setup.PduLength}; " +
                    $"the requested maximum was {_requestedPduSize}.");
            }

            NegotiatedPduLength = setup.PduLength;
            _codec.MaximumMessageSize = NegotiatedPduLength;
            Logger.LogInformation("S7 Setup Communication done, PDU length {PduLength} bytes", NegotiatedPduLength);
        }

        public override IPlcConnectionMetadata PlcConnectionMetadata => Metadata;

        public override IPlcTag Parse(string tagQuery) => S7Tag.Parse(tagQuery);

        public override IPlcReadRequestBuilder? ReadRequestBuilder
            => new DefaultPlcReadRequestBuilder(this, Parse);

        public override IPlcWriteRequestBuilder? WriteRequestBuilder
            => new DefaultPlcWriteRequestBuilder(this, Parse);

        public override IPlcSubscriptionRequestBuilder? SubscriptionRequestBuilder
            => _subscriptions.SubscriptionRequestBuilder;

        public override IPlcUnsubscriptionRequestBuilder? UnsubscriptionRequestBuilder
            => _subscriptions.UnsubscriptionRequestBuilder;

        /// <summary>Checks responsiveness with one S7 Read Var request.</summary>
        public async Task PingAsync(CancellationToken cancellationToken = default)
        {
            var tags = new Dictionary<string, PlcTagItem<IPlcTag>>
            {
                ["ping"] = new DefaultPlcTagItem<IPlcTag>("ping", _pingTag)
            };
            var response = (DefaultPlcReadResponse)await Read(
                new DefaultPlcReadRequest(this, tags), cancellationToken).ConfigureAwait(false);
            if (response.GetResponseCode("ping") != PlcResponseCode.Ok)
                throw new S7DriverException($"S7 ping failed: {response.GetResponseCode("ping")}.");
        }

        /// <summary>Lists block numbers using the S7 UserData block-functions service.</summary>
        public async Task<IReadOnlyList<int>> ListBlocksOfTypeAsync(
            string blockType, CancellationToken cancellationToken = default)
        {
            RequireUserDataServices();
            var code = blockType?.ToUpperInvariant() switch
            {
                "OB" => 0x3038,
                "DB" => 0x3041,
                "SDB" => 0x3042,
                "FC" => 0x3043,
                "SFC" => 0x3044,
                "FB" => 0x3045,
                "SFB" => 0x3046,
                _ => throw new ArgumentException("Unknown S7 block type.", nameof(blockType))
            };
            var reference = NextTpduReference();
            var parameter = new S7ParameterUserData(new List<S7ParameterUserDataItem>
            {
                new S7ParameterUserDataItemCPUFunctions(0x11, 0x04, 0x03, 0x02, 0,
                    null, null, null)
            });
            var payload = new S7PayloadUserData(new List<S7PayloadUserDataItem>
            {
                new S7PayloadUserDataItemCpuFunctionListBlocksOfTypeRequest(
                    DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING, 2, (ushort)code)
            });
            var request = new S7MessageUserData(reference, parameter, payload);
            if (request.GetLengthInBytes() > PduLength)
                throw new S7DriverException("The S7 block-list request exceeds the negotiated PDU.");
            var response = await ExchangeAsync(request, reference, cancellationToken).ConfigureAwait(false);
            if (response.HasError)
                throw new S7DriverException("The S7 block-list request was refused.");
            if (response.UserData?.Parameter is not S7ParameterUserData responseParameter ||
                response.UserData.Payload is not S7PayloadUserData responsePayload ||
                responseParameter.Items.Count != 1 || responsePayload.Items.Count != 1 ||
                responseParameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 0x08 || function.CpuFunctionGroup != 0x03 ||
                function.CpuSubfunction != 0x02 || function.ErrorCode.GetValueOrDefault() != 0 ||
                responsePayload.Items[0] is not S7PayloadUserDataItemCpuFunctionListBlocksOfTypeResponse blocks ||
                blocks.ReturnCode != DataTransportErrorCode.OK ||
                blocks.TransportSize != DataTransportSize.OCTET_STRING ||
                blocks.DataLength != blocks.Items.Length || blocks.Items.Length % 4 != 0)
                throw new S7DriverException("The S7 block-list response is malformed or reports an error.");
            var numbers = new List<int>(blocks.Items.Length / 4);
            for (var i = 0; i < blocks.Items.Length; i += 4)
                numbers.Add((blocks.Items[i] << 8) | blocks.Items[i + 1]);
            return numbers;
        }

        public Task<IReadOnlyList<int>> ListDataBlocksAsync(CancellationToken cancellationToken = default)
            => ListBlocksOfTypeAsync("DB", cancellationToken);

        /// <summary>Queries the PLC's buffered ALARM_S or ALARM_8 messages.</summary>
        public async Task<byte[]> QueryBufferedAlarmsAsync(
            QueryType queryType, CancellationToken cancellationToken = default)
        {
            RequireUserDataServices();
            if (queryType != QueryType.ALARM_S && queryType != QueryType.ALARM_8)
                throw new ArgumentOutOfRangeException(nameof(queryType));
            var reference = NextTpduReference();
            var request = new S7MessageUserData(reference,
                new S7ParameterUserData(new List<S7ParameterUserDataItem>
                {
                    new S7ParameterUserDataItemCPUFunctions(0x11, 0x04, 0x04, 0x13, 0,
                        null, null, null)
                }),
                new S7PayloadUserData(new List<S7PayloadUserDataItem>
                {
                    new S7PayloadUserDataItemCpuFunctionAlarmQueryRequest(
                        DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING, 12,
                        SyntaxIdType.ALARM_QUERYREQSET, queryType,
                        queryType == QueryType.ALARM_8 ? AlarmType.ALARM_8 : AlarmType.ALARM_S)
                }));
            var response = await ExchangeAsync(request, reference, cancellationToken).ConfigureAwait(false);
            if (response.HasError || response.UserData?.Parameter is not S7ParameterUserData parameter ||
                response.UserData.Payload is not S7PayloadUserData payload ||
                parameter.Items.Count != 1 || payload.Items.Count != 1 ||
                parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 8 || function.CpuFunctionGroup != 4 ||
                function.CpuSubfunction != 0x13 || function.ErrorCode.GetValueOrDefault() != 0 ||
                payload.Items[0] is not S7PayloadUserDataItemCpuFunctionAlarmQueryResponse alarms ||
                alarms.ReturnCode != DataTransportErrorCode.OK ||
                alarms.TransportSize != DataTransportSize.OCTET_STRING ||
                alarms.DataLength != alarms.Items.Length)
                throw new S7DriverException("The S7 alarm-query response was refused or malformed.");
            return alarms.Items;
        }

        /// <summary>
        /// Subscribes to the PLC's ALARM_S/SQ or ALARM_8 indication stream. Cancellation prevents
        /// the request from being sent; after it is sent, the acknowledgement is drained so the
        /// client does not lose track of a subscription the PLC may have created.
        /// </summary>
        public async Task<S7AlarmSubscription> SubscribeAlarmsAsync(
            bool alarm8 = false, CancellationToken cancellationToken = default)
        {
            RequireUserDataServices();
            await _alarmLifecycleGate.WaitAsync(cancellationToken).ConfigureAwait(false);
            try
            {
                if (Volatile.Read(ref _closed) != 0)
                    throw new S7DriverException("The S7 connection is closed.");
                if (Volatile.Read(ref _alarmSubscription) != null)
                    throw new InvalidOperationException("This S7 connection already has an alarm subscription.");
                // Register before the exchange: the acknowledgement and first indication may
                // arrive in the same transport read and be decoded in one pass.
                var subscription = new S7AlarmSubscription(this, alarm8);
                Volatile.Write(ref _alarmSubscription, subscription);
                var plcAccepted = false;
                try
                {
                    var response = await SendAlarmSubscriptionAsync(alarm8, false, cancellationToken,
                        drainAfterSendOnCancellation: true)
                        .ConfigureAwait(false);
                    ValidateAlarmSubscriptionResponse(response);
                    plcAccepted = true;
                    if (Volatile.Read(ref _closed) != 0)
                        throw new S7DriverException("The S7 connection is closed.");
                    lock (_nativeLifecycleLock)
                    {
                        if (_closed != 0 || _nativePumpStopped != 0 || !TransportInstance.IsOpen)
                            throw new S7DriverException("The S7 connection closed during alarm subscription.");
                        _nativePump ??= Task.Run(RunNativePumpAsync);
                    }
                    return subscription;
                }
                catch
                {
                    Interlocked.CompareExchange(ref _alarmSubscription, null, subscription);
                    subscription.Complete();
                    if (plcAccepted && TransportInstance.IsOpen && Volatile.Read(ref _closed) == 0)
                    {
                        try
                        {
                            var abort = await SendAlarmSubscriptionAsync(alarm8, true, CancellationToken.None)
                                .ConfigureAwait(false);
                            ValidateAlarmSubscriptionResponse(abort);
                        }
                        catch (Exception cleanupException)
                        {
                            Logger.LogWarning(cleanupException,
                                "S7 alarm subscription cleanup failed after setup failed");
                        }
                    }
                    throw;
                }
            }
            finally { _alarmLifecycleGate.Release(); }
        }

        internal async Task UnsubscribeAlarmsAsync(S7AlarmSubscription subscription)
        {
            await _alarmLifecycleGate.WaitAsync().ConfigureAwait(false);
            try
            {
                if (!ReferenceEquals(Volatile.Read(ref _alarmSubscription), subscription))
                    return;
                try
                {
                    if (TransportInstance.IsOpen)
                    {
                        var response = await SendAlarmSubscriptionAsync(subscription.Alarm8, true,
                            CancellationToken.None).ConfigureAwait(false);
                        ValidateAlarmSubscriptionResponse(response);
                    }
                    Interlocked.CompareExchange(ref _alarmSubscription, null, subscription);
                }
                catch
                {
                    if (!TransportInstance.IsOpen || Volatile.Read(ref _closed) != 0)
                        Interlocked.CompareExchange(ref _alarmSubscription, null, subscription);
                    throw;
                }
            }
            finally { _alarmLifecycleGate.Release(); }
        }

        private async Task<S7Response> SendAlarmSubscriptionAsync(
            bool alarm8, bool abort, CancellationToken cancellationToken,
            bool drainAfterSendOnCancellation = false)
        {
            var reference = NextTpduReference();
            var state = alarm8
                ? abort ? AlarmStateType.ALARM_ABORT : AlarmStateType.ALARM_INITIATE
                : abort ? AlarmStateType.ALARM_S_ABORT : AlarmStateType.ALARM_S_INITIATE;
            var request = new S7MessageUserData(reference,
                new S7ParameterUserData(new List<S7ParameterUserDataItem>
                {
                    new S7ParameterUserDataItemCPUFunctions(0x11, 0x04, 0x04, 0x02, 0,
                        null, null, null)
                }),
                new S7PayloadUserData(new List<S7PayloadUserDataItem>
                {
                    new S7PayloadUserDataItemCpuFunctionMsgSubscriptionRequest(
                        DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING, 12,
                        0x80, "HmiRtm  ", state, 0)
                }));
            return await ExchangeAsync(request, reference, cancellationToken,
                drainAfterSendOnCancellation).ConfigureAwait(false);
        }

        private static void ValidateAlarmSubscriptionResponse(S7Response response)
        {
            if (response.HasError || response.UserData?.Parameter is not S7ParameterUserData parameter ||
                response.UserData.Payload is not S7PayloadUserData payload ||
                parameter.Items.Count != 1 || payload.Items.Count != 1 ||
                parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 8 || function.CpuFunctionGroup != 4 ||
                function.CpuSubfunction != 2 || function.ErrorCode.GetValueOrDefault() != 0 ||
                payload.Items[0].ReturnCode != DataTransportErrorCode.OK ||
                payload.Items[0] is not S7PayloadUserDataItemCpuFunctionMsgSubscriptionResponse &&
                payload.Items[0] is not S7PayloadUserDataItemCpuFunctionMsgSubscriptionAlarmResponse
                    { Result: 0 or 2 })
                throw new S7DriverException("The S7 alarm-subscription response was refused or malformed.");
        }

        /// <summary>
        /// Requests PLC-driven cyclic pushes for one fixed-size S7 tag. Cancellation prevents the
        /// request from being sent; after it is sent, the acknowledgement is drained so a created
        /// PLC subscription can be tracked and disposed by the caller.
        /// </summary>
        public async Task<S7CyclicSubscription> SubscribeCyclicAsync(
            string address, TimeSpan interval, CancellationToken cancellationToken = default)
        {
            RequireUserDataServices();
            var tag = S7Tag.Parse(address);
            if (tag.IsVariableString || tag.SizeInBytes > PduLength - AckSize - DataItemHeaderSize)
                throw new ArgumentException("A cyclic tag must have a fixed size that fits one PDU.", nameof(address));
            var (timeBase, factor) = CyclicInterval(interval);
            var itemAddress = ToAddress(tag);
            var item = new CycServiceItemAnyType(0x0A, 0x10, itemAddress.TransportSize,
                itemAddress.NumberOfElements, itemAddress.DbNumber, itemAddress.Area,
                (uint)((itemAddress.ByteAddress << 3) | itemAddress.BitAddress));
            var reference = NextTpduReference();
            var request = new S7MessageUserData(reference,
                new S7ParameterUserData(new List<S7ParameterUserDataItem>
                {
                    new S7ParameterUserDataItemCPUFunctions(0x11, 0x04, 0x02, 0x01, 0,
                        null, null, null)
                }),
                new S7PayloadUserData(new List<S7PayloadUserDataItem>
                {
                    new S7PayloadUserDataItemCyclicServicesSubscribeRequest(
                        DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING, 16,
                        1, timeBase, factor, new List<CycServiceItemType> { item })
                }));
            if (request.GetLengthInBytes() > PduLength)
                throw new S7DriverException("The S7 cyclic-subscribe request exceeds the negotiated PDU.");
            lock (_nativeLifecycleLock)
            {
                if (_closed != 0 || !TransportInstance.IsOpen)
                    throw new S7DriverException("The S7 connection is closed.");
                Interlocked.Increment(ref _pendingCyclicSubscriptions);
            }
            try
            {
                var response = await ExchangeAsync(request, reference, cancellationToken,
                    drainAfterSendOnCancellation: true).ConfigureAwait(false);
                if (response.HasError || response.UserData?.Parameter is not S7ParameterUserData parameter ||
                    response.UserData.Payload is not S7PayloadUserData payload ||
                    parameter.Items.Count != 1 || payload.Items.Count != 1 ||
                    parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                    function.CpuFunctionType != 8 || function.CpuFunctionGroup != 2 ||
                    function.CpuSubfunction != 1 || function.ErrorCode.GetValueOrDefault() != 0 ||
                    payload.Items[0].ReturnCode != DataTransportErrorCode.OK ||
                    payload.Items[0] is not (S7PayloadUserDataItemCyclicServicesSubscribeResponse or
                        S7PayloadUserDataItemCyclicServicesSubscribeEmptyResponse))
                    throw new S7DriverException("The S7 cyclic-subscribe response was refused or malformed.");
                IPlcValue? initialValue = null;
                if (payload.Items[0] is S7PayloadUserDataItemCyclicServicesSubscribeResponse initial)
                {
                    if (initial.Items.Count != 1 || initial.Items[0].ReturnCode != DataTransportErrorCode.OK)
                        throw new S7DriverException("The S7 cyclic-subscribe initial value is missing or invalid.");
                    initialValue = ParseValue(tag, initial.Items[0].Data.ToArray());
                }
                var subscription = new S7CyclicSubscription(this, function.SequenceNumber, tag);
                lock (_earlyCyclicLock)
                {
                    if (Volatile.Read(ref _closed) != 0)
                        throw new S7DriverException("The S7 connection is closed.");
                    if (!TransportInstance.IsOpen)
                        throw new S7DriverException("The S7 transport disconnected during cyclic subscription.");
                    if (!_nativeSubscriptions.TryAdd(subscription.JobId, subscription))
                        throw new S7DriverException("The PLC reused an active S7 cyclic job ID.");
                    if (initialValue != null)
                        subscription.Publish(initialValue);
                    if (_earlyCyclicPushes.Remove(subscription.JobId, out var early))
                        PublishCyclicValue(subscription, early);
                }
                lock (_nativeLifecycleLock)
                {
                    if (_closed != 0 || _nativePumpStopped != 0 || !TransportInstance.IsOpen)
                    {
                        _nativeSubscriptions.TryRemove(subscription.JobId, out _);
                        subscription.Complete();
                        throw new S7DriverException("The S7 connection closed during cyclic subscription.");
                    }
                    _nativePump ??= Task.Run(RunNativePumpAsync);
                }
                return subscription;
            }
            finally
            {
                lock (_earlyCyclicLock)
                {
                    if (Interlocked.Decrement(ref _pendingCyclicSubscriptions) == 0)
                        _earlyCyclicPushes.Clear();
                }
            }
        }

        private static (TimeBase Base, byte Factor) CyclicInterval(TimeSpan interval)
        {
            var ticks = interval.Ticks;
            if (ticks < TimeSpan.TicksPerMillisecond * 100 ||
                ticks > TimeSpan.TicksPerSecond * 2550 ||
                ticks % (TimeSpan.TicksPerMillisecond * 100) != 0)
                throw new ArgumentOutOfRangeException(nameof(interval),
                    "An S7 cyclic interval must be an exact multiple of 100 ms between 100 ms and 2550 s.");
            if (ticks % (TimeSpan.TicksPerSecond * 10) == 0)
                return (TimeBase.B10SEC, checked((byte)(ticks / (TimeSpan.TicksPerSecond * 10))));
            if (ticks % TimeSpan.TicksPerSecond == 0 && ticks <= TimeSpan.TicksPerSecond * 255)
                return (TimeBase.B1SEC, checked((byte)(ticks / TimeSpan.TicksPerSecond)));
            if (ticks <= TimeSpan.TicksPerMillisecond * 25500)
                return (TimeBase.B01SEC, checked((byte)(ticks / (TimeSpan.TicksPerMillisecond * 100))));
            throw new ArgumentOutOfRangeException(nameof(interval), "The S7 interval cannot be encoded exactly.");
        }

        internal async Task UnsubscribeNativeAsync(S7CyclicSubscription subscription)
        {
            if (!_nativeSubscriptions.TryGetValue(subscription.JobId, out var active) ||
                !ReferenceEquals(active, subscription))
                return;
            if (!TransportInstance.IsOpen)
            {
                RemoveNativeSubscription(subscription);
                return;
            }
            var reference = NextTpduReference();
            var request = new S7MessageUserData(reference,
                new S7ParameterUserData(new List<S7ParameterUserDataItem>
                {
                    new S7ParameterUserDataItemCPUFunctions(0x11, 0x04, 0x02, 0x04, 0,
                        null, null, null)
                }),
                new S7PayloadUserData(new List<S7PayloadUserDataItem>
                {
                    new S7PayloadUserDataItemCyclicServicesUnsubscribeRequest(
                        DataTransportErrorCode.OK, DataTransportSize.OCTET_STRING, 2, 5,
                        subscription.JobId)
                }));
            var response = await ExchangeAsync(request, reference, CancellationToken.None).ConfigureAwait(false);
            if (response.HasError || response.UserData?.Parameter is not S7ParameterUserData parameter ||
                response.UserData.Payload is not S7PayloadUserData payload ||
                parameter.Items.Count != 1 || payload.Items.Count != 1 ||
                parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 8 || function.CpuFunctionGroup != 2 ||
                function.CpuSubfunction != 4 || function.ErrorCode.GetValueOrDefault() != 0 ||
                payload.Items[0] is not S7PayloadUserDataItemCyclicServicesUnsubscribeResponse result ||
                result.ReturnCode != DataTransportErrorCode.OK)
                throw new S7DriverException("The S7 cyclic-unsubscribe response was refused or malformed.");
            RemoveNativeSubscription(subscription);
        }

        private void RemoveNativeSubscription(S7CyclicSubscription subscription)
            => ((ICollection<KeyValuePair<byte, S7CyclicSubscription>>)_nativeSubscriptions)
                .Remove(new KeyValuePair<byte, S7CyclicSubscription>(subscription.JobId, subscription));

        public override void Close()
        {
            lock (_nativeLifecycleLock)
            {
                if (Interlocked.Exchange(ref _closed, 1) != 0)
                    return;
                _nativeStop.Cancel();
            }
            Interlocked.Exchange(ref _alarmSubscription, null)?.Complete();
            lock (_earlyCyclicLock)
            {
                foreach (var subscription in _nativeSubscriptions.Values)
                    subscription.Complete();
                _nativeSubscriptions.Clear();
                _earlyCyclicPushes.Clear();
            }
            _subscriptions.DisposeAsync().AsTask().GetAwaiter().GetResult();
            base.Close();
        }

        // ── Exchange ───────────────────────────────────────────

        /// <summary>The parts of an acknowledgement that the driver acts on.</summary>
        private sealed class S7Response
        {
            public S7Response(byte errorClass, byte errorCode, S7Parameter? parameter, S7Payload? payload,
                S7MessageUserData? userData = null)
            {
                ErrorClass = errorClass;
                ErrorCode = errorCode;
                Parameter = parameter;
                Payload = payload;
                UserData = userData;
            }

            public byte ErrorClass { get; }
            public byte ErrorCode { get; }
            public S7Parameter? Parameter { get; }
            public S7Payload? Payload { get; }
            public S7MessageUserData? UserData { get; }

            /// <summary>The CPU refused the whole job: the error class and code of the header.</summary>
            public bool HasError => ErrorClass != 0x00 || ErrorCode != 0x00;
        }

        private ushort NextTpduReference() => (ushort)(Interlocked.Increment(ref _tpduReference) & 0xFFFF);

        private void OnDataArrival() => Volatile.Read(ref _dataArrival)?.TrySetResult(true);

        private void OnMessage(S7Message message)
        {
            if (message is S7MessageUserData pushMessage && TryPublishNativePush(pushMessage))
                return;
            if (message is S7MessageUserData alarmMessage && TryPublishNativeAlarm(alarmMessage))
                return;
            ushort reference;
            S7Response response;
            switch (message)
            {
                // A CPU answers a job with an acknowledgement with data, or - when it refuses the
                // job before it looks at the items - with a bare acknowledgement. Both carry the
                // error class and code first.
                case S7MessageResponseData data:
                    reference = data.TpduReference;
                    response = new S7Response(data.ErrorClass, data.ErrorCode, data.Parameter, data.Payload);
                    break;
                case S7MessageResponse ack:
                    reference = ack.TpduReference;
                    response = new S7Response(ack.ErrorClass, ack.ErrorCode, ack.Parameter, ack.Payload);
                    break;
                case S7MessageUserData userData:
                    reference = userData.TpduReference;
                    response = new S7Response(0, 0, userData.Parameter, userData.Payload, userData);
                    break;
                default:
                    Logger.LogDebug("S7: ignored a {Type}, which no job of ours is waiting for", message.GetType().Name);
                    return;
            }

            // The answer to an earlier job that timed out arrives late, with that job's reference.
            if (reference != _expectedTpduReference)
            {
                Logger.LogDebug(
                    "S7: discarded a stale answer (TPDU reference {Got}, waiting for {Want})",
                    reference, _expectedTpduReference);
                return;
            }
            if (_expectedUserData
                ? message is not S7MessageUserData && !response.HasError
                : message is S7MessageUserData)
            {
                Logger.LogDebug("S7: ignored an unexpected response type for TPDU reference {Reference}", reference);
                return;
            }
            _response = response;
        }

        private bool TryPublishNativePush(S7MessageUserData message)
        {
            if (message.Parameter is not S7ParameterUserData parameter ||
                parameter.Items.Count != 1 ||
                parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 0 || function.CpuFunctionGroup != 2 ||
                function.CpuSubfunction != 1 ||
                message.Payload is not S7PayloadUserData payload ||
                payload.Items.Count != 1 ||
                payload.Items[0] is not S7PayloadUserDataItemCyclicServicesPush push)
                return false;
            if (push.ReturnCode == DataTransportErrorCode.OK && push.Items.Count == 1 &&
                push.Items[0].ReturnCode == DataTransportErrorCode.OK)
            {
                lock (_earlyCyclicLock)
                {
                    if (_nativeSubscriptions.TryGetValue(function.SequenceNumber, out var subscription))
                        PublishCyclicValue(subscription, push);
                    else if (Volatile.Read(ref _pendingCyclicSubscriptions) > 0)
                        _earlyCyclicPushes[function.SequenceNumber] = push;
                }
            }
            return true;
        }

        private void PublishCyclicValue(S7CyclicSubscription subscription,
            S7PayloadUserDataItemCyclicServicesPush push)
        {
            try
            {
                subscription.Publish(ParseValue(subscription.Tag, push.Items[0].Data.ToArray()));
            }
            catch (Exception ex) when (ex is S7DriverException || ex is ParseException)
            {
                Logger.LogWarning(ex, "S7 cyclic push for job {JobId} is malformed", subscription.JobId);
            }
        }

        private bool TryPublishNativeAlarm(S7MessageUserData message)
        {
            if (message.Parameter is not S7ParameterUserData parameter ||
                parameter.Items.Count != 1 ||
                parameter.Items[0] is not S7ParameterUserDataItemCPUFunctions function ||
                function.CpuFunctionType != 0 || function.CpuFunctionGroup != 4 ||
                message.Payload is not S7PayloadUserData payload || payload.Items.Count != 1)
                return false;
            var item = payload.Items[0];
            if (item is not (S7PayloadAlarmS or S7PayloadAlarmSQ or S7PayloadAlarmSC or
                S7PayloadAlarm8 or S7PayloadNotify or S7PayloadNotify8 or S7PayloadAlarmAckInd))
                return false;
            if (item.ReturnCode == DataTransportErrorCode.OK)
                Volatile.Read(ref _alarmSubscription)?.Publish(item);
            return true;
        }

        private async Task RunNativePumpAsync()
        {
            var disconnected = false;
            try
            {
                while (!_nativeStop.IsCancellationRequested)
                {
                    if (!TransportInstance.IsOpen)
                    {
                        disconnected = true;
                        break;
                    }
                    await _exchangeGate.WaitAsync(_nativeStop.Token).ConfigureAwait(false);
                    try
                    {
                        _codec.ProcessIncomingData();
                    }
                    catch (MessageCodecException ex) when (!TransportInstance.IsOpen ||
                        ex.InnerException is TransportException)
                    {
                        disconnected = true;
                        break;
                    }
                    catch (MessageCodecException ex)
                    {
                        Logger.LogWarning(ex, "S7 cyclic push could not be parsed");
                        DiscardBufferedBytes();
                    }
                    finally { _exchangeGate.Release(); }
                    await Task.Delay(20, _nativeStop.Token).ConfigureAwait(false);
                }
            }
            catch (OperationCanceledException) when (_nativeStop.IsCancellationRequested) { }
            finally
            {
                if (disconnected)
                {
                    lock (_nativeLifecycleLock)
                    {
                        _nativePumpStopped = 1;
                        Interlocked.Exchange(ref _alarmSubscription, null)?.Complete();
                        lock (_earlyCyclicLock)
                        {
                            foreach (var subscription in _nativeSubscriptions.Values)
                                subscription.Complete();
                            _nativeSubscriptions.Clear();
                            _earlyCyclicPushes.Clear();
                        }
                    }
                }
            }
        }

        /// <summary>
        /// Sends a job and returns the acknowledgement that carries its TPDU reference. Throws
        /// <see cref="TimeoutException"/> when none arrives within the read timeout.
        /// </summary>
        private async Task<S7Response> ExchangeAsync(
            S7Message request, ushort reference, CancellationToken cancellationToken,
            bool drainAfterSendOnCancellation = false)
        {
            await _exchangeGate.WaitAsync(cancellationToken).ConfigureAwait(false);
            try
            {
                cancellationToken.ThrowIfCancellationRequested();
                _expectedTpduReference = reference;
                _expectedUserData = request is S7MessageUserData;
                _response = null;

                _codec.Send(request);
                var deadline = Environment.TickCount64 + _readTimeoutMs;
                var pollIntervalMs = InitialPollIntervalMs;

                while (true)
                {
                    _codec.ProcessIncomingData();
                    if (_response != null)
                    {
                        return _response;
                    }

                    if (!TransportInstance.IsOpen)
                    {
                        throw new S7DriverException("The S7 connection was closed.");
                    }
                    var remainingMs = deadline - Environment.TickCount64;
                    if (remainingMs <= 0)
                    {
                        throw new TimeoutException(
                            $"No S7 answer to TPDU reference {reference} within {_readTimeoutMs} ms.");
                    }
                    var delayMs = (int)Math.Min(pollIntervalMs, remainingMs);
                    var dataArrival = TransportInstance is IAsyncTransportInstance
                        ? new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously)
                        : null;
                    if (dataArrival != null)
                    {
                        Volatile.Write(ref _dataArrival, dataArrival);
                        // Do not miss bytes that arrived between ProcessIncomingData and listener setup.
                        if (TransportInstance.GetNumBytesAvailable() > 0)
                        {
                            Interlocked.CompareExchange(ref _dataArrival, null, dataArrival);
                            continue;
                        }
                    }

                    try
                    {
                        var waitCancellation = drainAfterSendOnCancellation
                            ? CancellationToken.None : cancellationToken;
                        if (dataArrival == null)
                        {
                            await Task.Delay(delayMs, waitCancellation).ConfigureAwait(false);
                        }
                        else
                        {
                            await Task.WhenAny(dataArrival.Task, Task.Delay(delayMs, waitCancellation))
                                .ConfigureAwait(false);
                            if (!drainAfterSendOnCancellation)
                                cancellationToken.ThrowIfCancellationRequested();
                        }
                    }
                    finally
                    {
                        if (dataArrival != null)
                        {
                            Interlocked.CompareExchange(ref _dataArrival, null, dataArrival);
                        }
                    }
                    pollIntervalMs = Math.Min(pollIntervalMs * 2, MaximumPollIntervalMs);
                }
            }
            catch (MessageCodecException ex)
            {
                DiscardBufferedBytes();
                throw new S7DriverException($"S7 exchange failed: {ex.Message}", ex);
            }
            catch (TimeoutException)
            {
                // Whatever is half-received now would be misread as the start of the next answer.
                DiscardBufferedBytes();
                throw;
            }
            finally
            {
                _response = null;
                _exchangeGate.Release();
            }
        }

        private void DiscardBufferedBytes()
        {
            try
            {
                var available = TransportInstance.GetNumBytesAvailable();
                if (available > 0)
                {
                    TransportInstance.Read(available);
                }
            }
            catch (TransportException)
            {
                // The transport is gone; there is nothing left to discard, and this must not hide
                // the failure that led here.
            }
        }

        protected override void Dispose(bool disposing)
        {
            if (!disposing || Interlocked.Exchange(ref _disposed, 1) != 0)
                return;
            _nativeStop.Cancel();
            _nativePump?.GetAwaiter().GetResult();
            if (TransportInstance is IAsyncTransportInstance asyncTransport)
            {
                asyncTransport.RemoveDataListener();
                asyncTransport.RemoveDisconnectListener();
            }
            base.Dispose(disposing);
            _exchangeGate.Dispose();
            _nativeStop.Dispose();
        }

        // ── Jobs ───────────────────────────────────────────────

        /// <summary>
        /// Cuts a list of tags into jobs that each fit one PDU, as lists of indexes into
        /// <paramref name="tags"/>: the request has to fit, and so does the answer. A write needs
        /// room for the data in the request, a read for the data in the answer.
        /// </summary>
        internal static List<List<int>> PlanJobs(IReadOnlyList<S7Tag> tags, bool write, int pduLength)
        {
            var jobs = new List<List<int>>();
            var job = new List<int>();
            var requestSize = JobSize;
            var answerSize = AckSize;

            for (var i = 0; i < tags.Count; i++)
            {
                // The generated model pads an odd-sized item only when a following item makes it
                // non-final. The prospective item therefore adds padding for the current last
                // item, while it is itself counted without padding until another item follows.
                var previousPadding = job.Count > 0 && tags[job[job.Count - 1]].SizeInBytes % 2 != 0 ? 1 : 0;
                var data = DataItemHeaderSize + tags[i].SizeInBytes;
                var requestItem = write ? AddressItemSize + data + previousPadding : AddressItemSize;
                var answerItem = write ? 1 : data + previousPadding;

                if (JobSize + (write ? AddressItemSize + data : AddressItemSize) > pduLength
                    || AckSize + (write ? 1 : data) > pduLength)
                {
                    throw new S7DriverException(
                        $"The S7 {tags[i]} item cannot fit in the negotiated PDU of {pduLength} bytes.");
                }

                if (job.Count > 0
                    && (requestSize + requestItem > pduLength
                        || answerSize + answerItem > pduLength))
                {
                    jobs.Add(job);
                    job = new List<int>();
                    requestSize = JobSize;
                    answerSize = AckSize;

                    // The item starts a new job, so it cannot pad an item from the old job.
                    previousPadding = 0;
                    requestItem = write ? AddressItemSize + data : AddressItemSize;
                    answerItem = write ? 1 : data;
                }

                job.Add(i);
                requestSize += requestItem;
                answerSize += answerItem;
            }

            if (job.Count > 0)
            {
                jobs.Add(job);
            }
            return jobs;
        }

        private int PduLength => NegotiatedPduLength > 0 ? NegotiatedPduLength : _requestedPduSize;

        /// <summary>The S7-ANY address of one tag.</summary>
        internal static S7AddressAny ToAddress(S7Tag tag)
        {
            if (tag.IsCounter)
                return new S7AddressAny(TransportSize.COUNTER, tag.Quantity,
                    (ushort)tag.DbNumber, tag.Area, (ushort)tag.ByteOffset, tag.BitOffset);
            // Fixed strings are addressed by their complete byte representation, including
            // the length header, using CHAR transport elements.
            var isString = tag.DataType == TransportSize.STRING || tag.DataType == TransportSize.WSTRING;
            var isBoolArray = tag.DataType == TransportSize.BOOL && tag.ExplicitRange;
            var rawBytes = !isString && !isBoolArray && tag.DataType.GetCode() == 0;
            return new S7AddressAny(
                isString ? TransportSize.CHAR : isBoolArray || rawBytes ? TransportSize.BYTE : tag.DataType,
                isString || isBoolArray || rawBytes ? checked((ushort)tag.SizeInBytes) : tag.Quantity,
                (ushort)tag.DbNumber,
                tag.Area,
                (ushort)tag.ByteOffset,
                isBoolArray ? (byte)0 : tag.BitOffset);
        }

        // ── PlcReader ──────────────────────────────────────────

        public async Task<IPlcReadResponse> Read(
            DefaultPlcReadRequest request, CancellationToken cancellationToken = default)
        {
            var results = new Dictionary<string, PlcResponseItem<IPlcValue>>();
            var work = new List<(string Name, S7Tag Tag)>();
            var split = new List<(string Name, S7Tag Tag)>();
            var strings = new List<(string Name, S7Tag Tag)>();

            foreach (var name in request.TagNames)
            {
                if (request.GetTagByName(name) is S7Tag tag)
                {
                    if (tag.IsVariableString ||
                        (tag.StringLength.HasValue && !tag.ExplicitRange &&
                         tag.SizeInBytes > PduLength - AckSize - DataItemHeaderSize))
                        strings.Add((name, tag));
                    else if (tag.ExplicitRange && tag.SizeInBytes > PduLength - AckSize - DataItemHeaderSize)
                        split.Add((name, tag));
                    else
                        work.Add((name, tag));
                }
                else
                {
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(PlcResponseCode.InvalidAddress);
                }
            }

            foreach (var job in PlanJobs(work.Select(w => w.Tag).ToList(), false, PduLength))
            {
                cancellationToken.ThrowIfCancellationRequested();

                var items = job.Select(i => work[i]).ToList();
                try
                {
                    await ReadJobAsync(items, results, cancellationToken).ConfigureAwait(false);
                }
                catch (OperationCanceledException)
                {
                    throw; // Cancellation is the caller's decision, not a per-tag error.
                }
                catch (Exception ex)
                {
                    Logger.LogWarning(ex, "S7 read of {Count} tag(s) failed", items.Count);
                    var code = MapException(ex);
                    foreach (var (name, _) in items)
                    {
                        results[name] = new DefaultPlcTagErrorItem<IPlcValue>(code);
                    }
                }
            }

            foreach (var (name, tag) in split)
            {
                try
                {
                    results[name] = await ReadArrayChunksAsync(tag, cancellationToken).ConfigureAwait(false);
                }
                catch (OperationCanceledException) { throw; }
                catch (Exception ex)
                {
                    Logger.LogWarning(ex, "S7 array read of {TagName} failed", name);
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(MapException(ex));
                }
            }

            foreach (var (name, tag) in strings)
            {
                try
                {
                    var resolved = tag;
                    if (tag.IsVariableString)
                    {
                        var (fixedTag, code) = await ResolveVariableStringAsync(tag, cancellationToken)
                            .ConfigureAwait(false);
                        if (fixedTag == null)
                        {
                            results[name] = new DefaultPlcTagErrorItem<IPlcValue>(code);
                            continue;
                        }
                        resolved = fixedTag;
                    }
                    results[name] = await ReadStringAsync(resolved, cancellationToken).ConfigureAwait(false);
                }
                catch (OperationCanceledException) { throw; }
                catch (Exception ex)
                {
                    Logger.LogWarning(ex, "S7 string read of {TagName} failed", name);
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(MapException(ex));
                }
            }

            return new DefaultPlcReadResponse(request, results);
        }

        private async Task<DefaultPlcReadResponse> ReadSingleAsync(S7Tag tag, CancellationToken cancellationToken)
        {
            var fields = new Dictionary<string, PlcTagItem<IPlcTag>>
            {
                ["value"] = new DefaultPlcTagItem<IPlcTag>("value", tag)
            };
            return (DefaultPlcReadResponse)await Read(
                new DefaultPlcReadRequest(this, fields), cancellationToken).ConfigureAwait(false);
        }

        private async Task<(S7Tag? Tag, PlcResponseCode Code)> ResolveVariableStringAsync(
            S7Tag tag, CancellationToken cancellationToken)
        {
            var headerLength = tag.SizeInBytes;
            var headerTag = new S7Tag(tag.Area, tag.DbNumber, tag.ByteOffset, 0,
                TransportSize.BYTE, null, (ushort)headerLength, true);
            var response = await ReadSingleAsync(headerTag, cancellationToken).ConfigureAwait(false);
            var code = response.GetResponseCode("value");
            if (code != PlcResponseCode.Ok)
                return (null, code);
            var bytes = response.GetValue("value")!.GetList().Select(item => item.GetByte()).ToArray();
            var maximum = tag.DataType == TransportSize.WSTRING
                ? (bytes[0] << 8) | bytes[1] : bytes[0];
            var current = tag.DataType == TransportSize.WSTRING
                ? (bytes[2] << 8) | bytes[3] : bytes[1];
            var limit = tag.DataType == TransportSize.WSTRING ? 16382 : 254;
            if (maximum < 1 || maximum > limit || current > maximum ||
                (long)tag.ByteOffset + (maximum + 2) * (headerLength / 2) > S7Tag.MaxByteOffset + 1L)
                return (null, PlcResponseCode.InternalError);
            return (new S7Tag(tag.Area, tag.DbNumber, tag.ByteOffset, 0,
                tag.DataType, maximum), PlcResponseCode.Ok);
        }

        private async Task<PlcResponseItem<IPlcValue>> ReadStringAsync(
            S7Tag tag, CancellationToken cancellationToken)
        {
            if (tag.SizeInBytes <= PduLength - AckSize - DataItemHeaderSize)
            {
                var response = await ReadSingleAsync(tag, cancellationToken).ConfigureAwait(false);
                var code = response.GetResponseCode("value");
                return code == PlcResponseCode.Ok
                    ? new DefaultPlcResponseItem<IPlcValue>(code, response.GetValue("value")!)
                    : new DefaultPlcTagErrorItem<IPlcValue>(code);
            }
            var bytesTag = new S7Tag(tag.Area, tag.DbNumber, tag.ByteOffset, 0,
                TransportSize.BYTE, null, checked((ushort)tag.SizeInBytes), true);
            var bytesResponse = await ReadSingleAsync(bytesTag, cancellationToken).ConfigureAwait(false);
            var result = bytesResponse.GetResponseCode("value");
            if (result != PlcResponseCode.Ok)
                return new DefaultPlcTagErrorItem<IPlcValue>(result);
            var bytes = bytesResponse.GetValue("value")!.GetList().Select(item => item.GetByte()).ToArray();
            return new DefaultPlcResponseItem<IPlcValue>(PlcResponseCode.Ok, ParseValue(tag, bytes));
        }

        private async Task<PlcResponseItem<IPlcValue>> ReadArrayChunksAsync(
            S7Tag tag, CancellationToken cancellationToken)
        {
            var capacity = PduLength - AckSize - DataItemHeaderSize;
            var values = new List<IPlcValue>(tag.Quantity);
            if (tag.StringLength.HasValue && tag.SizeInBytes / tag.Quantity > capacity)
            {
                var elementSize = tag.SizeInBytes / tag.Quantity;
                for (var i = 0; i < tag.Quantity; i++)
                {
                    var element = new S7Tag(tag.Area, tag.DbNumber,
                        tag.ByteOffset + i * elementSize, 0, tag.DataType, tag.StringLength);
                    var result = await ReadStringAsync(element, cancellationToken).ConfigureAwait(false);
                    if (result.Code != PlcResponseCode.Ok)
                        return result;
                    values.Add(result.Value!);
                }
                return new DefaultPlcResponseItem<IPlcValue>(PlcResponseCode.Ok, new PlcList(values));
            }
            for (var offset = 0; offset < tag.Quantity;)
            {
                var count = ChunkCount(tag, offset, capacity);
                var chunk = ChunkTag(tag, offset, count);
                var fields = new Dictionary<string, PlcTagItem<IPlcTag>>
                {
                    ["chunk"] = new DefaultPlcTagItem<IPlcTag>("chunk", chunk)
                };
                var response = (DefaultPlcReadResponse)await Read(
                    new DefaultPlcReadRequest(this, fields), cancellationToken).ConfigureAwait(false);
                var code = response.GetResponseCode("chunk");
                if (code != PlcResponseCode.Ok)
                    return new DefaultPlcTagErrorItem<IPlcValue>(code);
                values.AddRange(response.GetValue("chunk")!.GetList());
                offset += count;
            }
            return new DefaultPlcResponseItem<IPlcValue>(PlcResponseCode.Ok, new PlcList(values));
        }

        private static int ChunkCount(S7Tag tag, int offset, int capacity)
        {
            var available = tag.DataType == TransportSize.BOOL
                ? capacity * 8 - (tag.BitOffset + offset) % 8
                : capacity / (tag.SizeInBytes / tag.Quantity);
            if (available < 1)
                throw new S7DriverException($"An S7 {tag.DataType} item cannot fit in the negotiated PDU.");
            return Math.Min(tag.Quantity - offset, available);
        }

        private static S7Tag ChunkTag(S7Tag tag, int offset, int count)
        {
            if (tag.IsCounter)
                return tag.CounterSlice(offset, count);
            var bit = tag.BitOffset + offset;
            return new S7Tag(tag.Area, tag.DbNumber,
                tag.ByteOffset + (tag.DataType == TransportSize.BOOL
                    ? bit / 8 : offset * (tag.SizeInBytes / tag.Quantity)),
                tag.DataType == TransportSize.BOOL ? (byte)(bit % 8) : (byte)0,
                tag.DataType, tag.StringLength, checked((ushort)count), true);
        }

        private async Task ReadJobAsync(
            List<(string Name, S7Tag Tag)> items,
            Dictionary<string, PlcResponseItem<IPlcValue>> results,
            CancellationToken cancellationToken)
        {
            var reference = NextTpduReference();
            var request = new S7MessageRequest(
                reference,
                new S7ParameterReadVarRequest(items
                    .Select(i => (S7VarRequestParameterItem)new S7VarRequestParameterItemAddress(ToAddress(i.Tag)))
                    .ToList()),
                null);

            var response = await ExchangeAsync(request, reference, cancellationToken).ConfigureAwait(false);

            if (response.HasError)
            {
                LogRefusal("read", response);
                var refused = MapHeaderError(response.ErrorClass, response.ErrorCode);
                foreach (var (name, _) in items)
                {
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(refused);
                }
                return;
            }

            if (!(response.Payload is S7PayloadReadVarResponse payload))
            {
                throw new S7DriverException(
                    $"The answer to a read carries {response.Payload?.GetType().Name ?? "no payload"}.");
            }

            for (var i = 0; i < items.Count; i++)
            {
                var (name, tag) = items[i];
                if (i >= payload.Items.Count)
                {
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(PlcResponseCode.InternalError);
                    continue;
                }

                var item = payload.Items[i];
                if (item.ReturnCode != DataTransportErrorCode.OK)
                {
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(MapReturnCode(item.ReturnCode));
                    continue;
                }

                try
                {
                    results[name] = new DefaultPlcResponseItem<IPlcValue>(PlcResponseCode.Ok, ParseValue(tag, item.Data));
                }
                catch (Exception ex) when (ex is S7DriverException || ex is ParseException)
                {
                    Logger.LogWarning(ex, "S7 read of tag '{TagName}' returned a value that cannot be read", name);
                    results[name] = new DefaultPlcTagErrorItem<IPlcValue>(PlcResponseCode.InternalError);
                }
            }
        }

        /// <summary>
        /// Decodes the first element of an item's data with the generated <c>DataItem</c>; a CPU
        /// may answer with more than the one element that was asked for.
        /// </summary>
        private static IPlcValue ParseValue(S7Tag tag, byte[] data)
        {
            if (data.Length < tag.SizeInBytes)
            {
                throw new S7DriverException(
                    $"The S7 answer carries {data.Length} byte(s) for {tag}; a {tag.DataType} takes {tag.SizeInBytes}.");
            }
            if (tag.IsCounter)
            {
                var counterValues = new List<IPlcValue>(tag.Quantity);
                for (var i = 0; i < tag.Quantity; i++)
                    counterValues.Add(new PlcWORD((ushort)((data[i * 2] << 8) | data[i * 2 + 1])));
                return tag.ExplicitRange ? new PlcList(counterValues) : counterValues[0];
            }
            if (!tag.ExplicitRange)
                return ParseElement(tag, new ReadBuffer(data));

            var values = new List<IPlcValue>(tag.Quantity);
            if (tag.DataType == TransportSize.BOOL)
            {
                for (var i = 0; i < tag.Quantity; i++)
                {
                    var bit = tag.BitOffset + i;
                    values.Add(new PlcBOOL((data[bit / 8] & (1 << (bit % 8))) != 0));
                }
                return new PlcList(values);
            }
            var elementSize = tag.SizeInBytes / tag.Quantity;
            for (var i = 0; i < tag.Quantity; i++)
                values.Add(ParseElement(tag, new ReadBuffer(data, i * elementSize, elementSize)));
            return new PlcList(values);
        }

        private static IPlcValue ParseElement(S7Tag tag, ReadBuffer buffer)
        {
            var value = DataItem.StaticParse(buffer, tag.DataType.GetDataProtocolId(),
                ControllerType.ANY, tag.StringLength ?? 0);
            // The shared S7 model currently maps IEC61131_WCHAR to CHAR. Keep the
            // public PLC4Net value type consistent with the requested tag.
            return tag.DataType == TransportSize.WCHAR
                ? new PlcWCHAR(value.GetString()[0])
                : value;
        }

        // ── PlcWriter ──────────────────────────────────────────

        public async Task<IPlcWriteResponse> Write(
            DefaultPlcWriteRequest request, CancellationToken cancellationToken = default)
        {
            var codes = new Dictionary<string, PlcResponseCode>();
            var work = new List<(string Name, S7Tag Tag, byte[] Data)>();

            foreach (var name in request.TagNames)
            {
                var value = request.GetValue(name);
                if (!(request.GetTagByName(name) is S7Tag tag))
                {
                    codes[name] = PlcResponseCode.InvalidAddress;
                    continue;
                }
                if (value == null)
                {
                    codes[name] = PlcResponseCode.InvalidDatatype;
                    continue;
                }

                // Encoded before anything is sent: a value that does not fit the tag's type never
                // reaches the CPU.
                try
                {
                    if (tag.IsVariableString)
                    {
                        var (fixedTag, code) = await ResolveVariableStringAsync(tag, cancellationToken)
                            .ConfigureAwait(false);
                        if (fixedTag == null)
                        {
                            codes[name] = code;
                            continue;
                        }
                        tag = fixedTag;
                    }
                    if (tag.DataType == TransportSize.BOOL && tag.ExplicitRange)
                    {
                        // Write each selected bit with BIT transport so adjacent bits survive.
                        // Prepare every item before adding any of them to the outgoing work.
                        var values = ArrayItems(value, tag.Quantity);
                        var pieces = new List<(string Name, S7Tag Tag, byte[] Data)>(values.Length);
                        for (var i = 0; i < values.Length; i++)
                        {
                            var bit = tag.BitOffset + i;
                            var scalar = new S7Tag(tag.Area, tag.DbNumber,
                                tag.ByteOffset + bit / 8, (byte)(bit % 8), TransportSize.BOOL);
                            pieces.Add((name, scalar, EncodeValue(scalar, values[i])));
                        }
                        work.AddRange(pieces);
                    }
                    else
                    {
                        var data = EncodeValue(tag, value);
                        var capacity = PduLength - JobSize - AddressItemSize - DataItemHeaderSize;
                        if (capacity < 1)
                            throw new S7DriverException("The negotiated S7 PDU cannot hold a write item.");
                        if (tag.StringLength.HasValue && !tag.ExplicitRange && data.Length > capacity)
                        {
                            // The string layout is a contiguous byte range. Preserve the
                            // complete header and padding while splitting the wire writes.
                            var bytesTag = new S7Tag(tag.Area, tag.DbNumber, tag.ByteOffset, 0,
                                TransportSize.BYTE, null, checked((ushort)data.Length), true);
                            for (var offset = 0; offset < data.Length;)
                            {
                                var count = ChunkCount(bytesTag, offset, capacity);
                                var part = new byte[count];
                                Array.Copy(data, offset, part, 0, count);
                                work.Add((name, ChunkTag(bytesTag, offset, count), part));
                                offset += count;
                            }
                            continue;
                        }
                        if (tag.ExplicitRange && data.Length > capacity)
                        {
                            var elementSize = tag.SizeInBytes / tag.Quantity;
                            if (tag.StringLength.HasValue && elementSize > capacity)
                            {
                                for (var offset = 0; offset < data.Length;)
                                {
                                    var count = Math.Min(capacity, data.Length - offset);
                                    var part = new byte[count];
                                    Array.Copy(data, offset, part, 0, count);
                                    var chunk = new S7Tag(tag.Area, tag.DbNumber,
                                        tag.ByteOffset + offset, 0, TransportSize.BYTE,
                                        null, checked((ushort)count), true);
                                    work.Add((name, chunk, part));
                                    offset += count;
                                }
                                continue;
                            }
                            for (var offset = 0; offset < tag.Quantity;)
                            {
                                var count = ChunkCount(tag, offset, capacity);
                                var size = count * elementSize;
                                var part = new byte[size];
                                Array.Copy(data, offset * elementSize, part, 0, size);
                                work.Add((name, ChunkTag(tag, offset, count), part));
                                offset += count;
                            }
                        }
                        else
                            work.Add((name, tag, data));
                    }
                }
                catch (Exception ex) when (ex is FormatException || ex is InvalidCastException || ex is OverflowException)
                {
                    Logger.LogWarning(ex, "S7 write of tag '{TagName}': the value does not fit {Type}", name, tag.DataType);
                    codes[name] = PlcResponseCode.InvalidDatatype;
                }
            }

            foreach (var job in PlanJobs(work.Select(w => w.Tag).ToList(), true, PduLength))
            {
                cancellationToken.ThrowIfCancellationRequested();

                var items = job.Select(i => work[i]).ToList();
                try
                {
                    await WriteJobAsync(items, codes, cancellationToken).ConfigureAwait(false);
                }
                catch (OperationCanceledException)
                {
                    throw; // Cancellation is the caller's decision, not a per-tag error.
                }
                catch (Exception ex)
                {
                    Logger.LogWarning(ex, "S7 write of {Count} tag(s) failed", items.Count);
                    var code = MapException(ex);
                    foreach (var (name, _, _) in items)
                    {
                        RecordCode(codes, name, code);
                    }
                }
            }

            return new DefaultPlcWriteResponse(request, codes);
        }

        private async Task WriteJobAsync(
            List<(string Name, S7Tag Tag, byte[] Data)> items,
            Dictionary<string, PlcResponseCode> codes,
            CancellationToken cancellationToken)
        {
            var reference = NextTpduReference();
            var request = new S7MessageRequest(
                reference,
                new S7ParameterWriteVarRequest(items
                    .Select(i => (S7VarRequestParameterItem)new S7VarRequestParameterItemAddress(ToAddress(i.Tag)))
                    .ToList()),
                new S7PayloadWriteVarRequest(items
                    .Select(i => new S7VarPayloadDataItem(
                        DataTransportErrorCode.OK, i.Tag.DataType.GetDataTransportSize(), i.Data))
                    .ToList()));

            var response = await ExchangeAsync(request, reference, cancellationToken).ConfigureAwait(false);

            if (response.HasError)
            {
                LogRefusal("write", response);
                var refused = MapHeaderError(response.ErrorClass, response.ErrorCode);
                foreach (var (name, _, _) in items)
                {
                    RecordCode(codes, name, refused);
                }
                return;
            }

            if (!(response.Payload is S7PayloadWriteVarResponse payload))
            {
                throw new S7DriverException(
                    $"The answer to a write carries {response.Payload?.GetType().Name ?? "no payload"}.");
            }

            for (var i = 0; i < items.Count; i++)
            {
                var code = i >= payload.Items.Count
                    ? PlcResponseCode.InternalError
                    : payload.Items[i].ReturnCode == DataTransportErrorCode.OK
                        ? PlcResponseCode.Ok
                        : MapReturnCode(payload.Items[i].ReturnCode);
                RecordCode(codes, items[i].Name, code);
            }
        }

        private static void RecordCode(Dictionary<string, PlcResponseCode> codes, string name, PlcResponseCode code)
        {
            if (!codes.TryGetValue(name, out var previous) || previous == PlcResponseCode.Ok)
                codes[name] = code;
        }

        /// <summary>
        /// Encodes a value for a tag with the generated <c>DataItem</c>, so the value has to fit
        /// the tag's data type: an <c>INT</c> tag takes -32768..32767, a <c>BYTE</c> tag 0..255.
        /// </summary>
        /// <exception cref="OverflowException">The value does not fit the data type.</exception>
        /// <exception cref="FormatException">The value is not a whole number where one is needed.</exception>
        /// <exception cref="InvalidCastException">The value is not of a kind the data type takes.</exception>
        internal static byte[] EncodeValue(S7Tag tag, object value)
        {
            if (tag.IsCounter)
            {
                var values = tag.ExplicitRange ? ArrayItems(value, tag.Quantity) : new[] { value };
                var data = new byte[values.Length * 2];
                for (var i = 0; i < values.Length; i++)
                {
                    var word = checked((ushort)ToInteger(values[i]));
                    data[i * 2] = (byte)(word >> 8);
                    data[i * 2 + 1] = (byte)word;
                }
                return data;
            }
            if (tag.ExplicitRange)
            {
                var values = ArrayItems(value, tag.Quantity);
                var scalar = new S7Tag(tag.Area, tag.DbNumber, tag.ByteOffset,
                    tag.BitOffset, tag.DataType, tag.StringLength);
                var bytes = new List<byte>(tag.SizeInBytes);
                foreach (var item in values)
                    bytes.AddRange(EncodeValue(scalar, item));
                return bytes.ToArray();
            }
            IPlcValue plcValue;
            switch (tag.DataType)
            {
                case TransportSize.BOOL:
                    plcValue = new PlcBOOL(ToBoolean(value));
                    break;
                case TransportSize.REAL:
                    plcValue = new PlcREAL(ToSingle(value));
                    break;
                case TransportSize.LREAL:
                    plcValue = new PlcLREAL(ToDouble(value));
                    break;
                case TransportSize.BYTE:
                    plcValue = new PlcBYTE(checked((byte)ToInteger(value)));
                    break;
                case TransportSize.SINT:
                    plcValue = new PlcSINT(checked((sbyte)ToInteger(value)));
                    break;
                case TransportSize.USINT:
                    plcValue = new PlcUSINT(checked((byte)ToInteger(value)));
                    break;
                case TransportSize.WORD:
                    plcValue = new PlcWORD(checked((ushort)ToInteger(value)));
                    break;
                case TransportSize.INT:
                    plcValue = new PlcINT(checked((short)ToInteger(value)));
                    break;
                case TransportSize.UINT:
                    plcValue = new PlcUINT(checked((ushort)ToInteger(value)));
                    break;
                case TransportSize.DWORD:
                    plcValue = new PlcDWORD(checked((uint)ToInteger(value)));
                    break;
                case TransportSize.LWORD:
                    plcValue = new PlcLWORD(ToUnsigned(value));
                    break;
                case TransportSize.DINT:
                    plcValue = new PlcDINT(checked((int)ToInteger(value)));
                    break;
                case TransportSize.UDINT:
                    plcValue = new PlcUDINT(checked((uint)ToInteger(value)));
                    break;
                case TransportSize.LINT:
                    plcValue = new PlcLINT(ToInteger(value));
                    break;
                case TransportSize.ULINT:
                    plcValue = new PlcULINT(ToUnsigned(value));
                    break;
                case TransportSize.STRING:
                    plcValue = new PlcSTRING(ToStringValue(value));
                    break;
                case TransportSize.WSTRING:
                    plcValue = new PlcWSTRING(ToStringValue(value));
                    break;
                case TransportSize.S5TIME:
                case TransportSize.TIME:
                case TransportSize.LTIME:
                case TransportSize.DATE:
                case TransportSize.TIME_OF_DAY:
                case TransportSize.TOD:
                case TransportSize.LTIME_OF_DAY:
                case TransportSize.LTOD:
                case TransportSize.DT:
                case TransportSize.DATE_AND_LTIME:
                case TransportSize.LDT:
                case TransportSize.DTL:
                    plcValue = ToTemporalValue(tag.DataType, value);
                    break;
                case TransportSize.CHAR:
                case TransportSize.WCHAR:
                    var character = value is char ch ? ch.ToString() : ToStringValue(value);
                    if (character.Length != 1 || char.IsSurrogate(character[0]) ||
                        (tag.DataType == TransportSize.CHAR &&
                         System.Text.Encoding.UTF8.GetByteCount(character) != 1))
                        throw new InvalidCastException("An S7 CHAR needs one UTF-8 byte; WCHAR needs one UTF-16 code unit.");
                    plcValue = tag.DataType == TransportSize.WCHAR
                        ? new PlcWCHAR(character[0])
                        : new PlcCHAR(character[0]);
                    break;
                default:
                    throw new S7DriverException($"A tag cannot be written as {tag.DataType}.");
            }

            var buffer = new WriteBuffer();
            DataItem.StaticSerialize(
                buffer,
                plcValue,
                tag.DataType.GetDataProtocolId(),
                ControllerType.ANY,
                tag.StringLength ?? 0);
            return buffer.GetBytes();
        }

        private static object[] ArrayItems(object value, ushort quantity)
        {
            var values = value is IPlcValue plc && plc.IsList()
                ? plc.GetList().Cast<object>().ToArray()
                : value is IEnumerable sequence && value is not string
                    ? sequence.Cast<object>().ToArray()
                    : new[] { value };
            if (values.Length != quantity)
                throw new InvalidCastException($"The S7 array needs {quantity} values, but got {values.Length}.");
            return values;
        }

        private static IPlcValue ToTemporalValue(TransportSize type, object value)
        {
            switch (type)
            {
                case TransportSize.S5TIME:
                case TransportSize.TIME:
                    var time = value as PlcTIME ?? (value is TimeSpan duration ? new PlcTIME(duration) : null);
                    if (time != null)
                    {
                        var span = time.GetDuration();
                        var milliseconds = span.TotalMilliseconds;
                        if (span.Ticks % TimeSpan.TicksPerMillisecond != 0 || milliseconds < 0 ||
                            milliseconds > (type == TransportSize.S5TIME ? 9_990_000 : uint.MaxValue))
                            throw new InvalidCastException($"An S7 {type} duration is outside its millisecond range.");
                        if (type == TransportSize.S5TIME)
                        {
                            var resolution = milliseconds <= 9_990 ? 10 :
                                milliseconds <= 99_900 ? 100 : milliseconds <= 999_000 ? 1_000 : 10_000;
                            if (milliseconds % resolution != 0)
                                throw new InvalidCastException("An S7 S5TIME duration is not representable exactly.");
                        }
                        return time;
                    }
                    break;
                case TransportSize.LTIME:
                    if (value is PlcLTIME longTime) return longTime;
                    if (value is ulong nanoseconds) return new PlcLTIME(nanoseconds);
                    break;
                case TransportSize.DATE:
                    var date = value as PlcDATE ?? (value is DateOnly day ? new PlcDATE(day) : null);
                    if (date != null)
                    {
                        var days = date.GetDate().DayNumber - new DateOnly(1990, 1, 1).DayNumber;
                        if (days < 0 || days > ushort.MaxValue)
                            throw new InvalidCastException("An S7 DATE must fit the Siemens 16-bit day range.");
                        return date;
                    }
                    break;
                case TransportSize.TIME_OF_DAY:
                case TransportSize.TOD:
                    if (value is PlcTIME_OF_DAY timeOfDay) return timeOfDay;
                    if (value is TimeOnly clock) return new PlcTIME_OF_DAY(clock);
                    break;
                case TransportSize.LTIME_OF_DAY:
                case TransportSize.LTOD:
                    if (value is PlcLTIME_OF_DAY longTimeOfDay) return longTimeOfDay;
                    if (value is ulong nanosecondsSinceMidnight)
                    {
                        if (nanosecondsSinceMidnight >= 86_400_000_000_000UL)
                            throw new InvalidCastException("An S7 LTIME_OF_DAY must be within one day.");
                        return new PlcLTIME_OF_DAY(nanosecondsSinceMidnight);
                    }
                    break;
                case TransportSize.DT:
                    var dateTime = value as PlcDATE_AND_TIME ??
                        (value is DateTime dateAndTime ? new PlcDATE_AND_TIME(dateAndTime) : null);
                    if (dateTime != null)
                    {
                        var instant = dateTime.GetDateTime();
                        if (instant.Year < 1990 || instant.Year > 2089 ||
                            instant.Ticks % TimeSpan.TicksPerMillisecond != 0)
                            throw new InvalidCastException("An S7 DATE_AND_TIME needs a representable year and millisecond.");
                        return dateTime;
                    }
                    break;
                case TransportSize.DATE_AND_LTIME:
                case TransportSize.LDT:
                case TransportSize.DTL:
                    var longDateTime = value as PlcDATE_AND_LTIME ??
                        (value is DateTime longDateAndTime ? new PlcDATE_AND_LTIME(longDateAndTime, 0) : null);
                    if (longDateTime != null)
                    {
                        if (type != TransportSize.DTL)
                        {
                            var seconds = (longDateTime.GetDateTime().Ticks - DateTime.UnixEpoch.Ticks) /
                                TimeSpan.TicksPerSecond;
                            if (longDateTime.GetDateTime().Ticks < DateTime.UnixEpoch.Ticks ||
                                (decimal)seconds * 1_000_000_000 +
                                longDateTime.GetNanosecondsOfSecond() > ulong.MaxValue)
                                throw new InvalidCastException("An S7 DATE_AND_LTIME must fit the 64-bit Unix nanosecond range.");
                        }
                        return longDateTime;
                    }
                    break;
            }
            throw new InvalidCastException($"An S7 {type} requires a matching temporal value.");
        }

        private static string ToStringValue(object value)
        {
            switch (value)
            {
                case string text:
                    return text;
                case IPlcValue plc:
                    return plc.GetString();
                default:
                    throw new InvalidCastException("An S7 STRING requires a string value.");
            }
        }

        private static bool ToBoolean(object value)
        {
            switch (value)
            {
                case bool b:
                    return b;
                case IPlcValue plc:
                    return plc.GetBool();
                default:
                    return Convert.ToBoolean(value, CultureInfo.InvariantCulture);
            }
        }

        private static long ToInteger(object value)
        {
            switch (value)
            {
                case bool _:
                    throw new InvalidCastException("A boolean cannot be written to a number.");
                case IPlcValue plc:
                    return plc.GetLong();
                case float f:
                    return WholeNumber(f);
                case double d:
                    return WholeNumber(d);
                case decimal m when m == decimal.Truncate(m):
                    return checked((long)m);
                case decimal _:
                    throw new FormatException("An integer must be whole.");
                case ulong u:
                    return checked((long)u);
                case string s:
                    return long.Parse(s, NumberStyles.Integer, CultureInfo.InvariantCulture);
                default:
                    return Convert.ToInt64(value, CultureInfo.InvariantCulture);
            }
        }

        private static long WholeNumber(double value)
        {
            if (double.IsNaN(value) || double.IsInfinity(value) || value != Math.Floor(value))
            {
                throw new FormatException($"{value.ToString(CultureInfo.InvariantCulture)} is not a whole number.");
            }
            return checked((long)value);
        }

        private static ulong ToUnsigned(object value)
        {
            switch (value)
            {
                case bool _:
                    throw new InvalidCastException("A boolean cannot be written to an unsigned number.");
                case IPlcValue plc:
                    return plc.GetUlong();
                case float f:
                    return checked((ulong)WholeNumber(f));
                case double d:
                    return checked((ulong)WholeNumber(d));
                case decimal m when m == decimal.Truncate(m):
                    return checked((ulong)m);
                case decimal _:
                    throw new FormatException("An unsigned number must be whole.");
                case string s:
                    return ulong.Parse(s, NumberStyles.Integer, CultureInfo.InvariantCulture);
                default:
                    return Convert.ToUInt64(value, CultureInfo.InvariantCulture);
            }
        }

        private static double ToDouble(object value)
        {
            switch (value)
            {
                case bool _:
                    throw new InvalidCastException("A boolean cannot be written to an LREAL.");
                case IPlcValue plc:
                    return plc.GetDouble();
                case string s:
                    return double.Parse(s, NumberStyles.Float, CultureInfo.InvariantCulture);
                default:
                    return Convert.ToDouble(value, CultureInfo.InvariantCulture);
            }
        }

        private static float ToSingle(object value)
        {
            switch (value)
            {
                case bool _:
                    throw new InvalidCastException("A boolean cannot be written to a REAL.");
                case float f:
                    return f;
                case IPlcValue plc:
                    return plc.GetFloat();
                case string s:
                    return float.Parse(s, NumberStyles.Float, CultureInfo.InvariantCulture);
                default:
                    var number = Convert.ToDouble(value, CultureInfo.InvariantCulture);
                    var single = (float)number;
                    if (float.IsInfinity(single) && !double.IsInfinity(number))
                    {
                        throw new OverflowException($"{number.ToString(CultureInfo.InvariantCulture)} does not fit a REAL.");
                    }
                    return single;
            }
        }

        // ── Response codes ─────────────────────────────────────

        private void LogRefusal(string what, S7Response response)
            => Logger.LogWarning(
                "The S7 CPU refused the {What}: error 0x{ErrorClass:X2}{ErrorCode:X2}{Hint}",
                what, response.ErrorClass, response.ErrorCode,
                DescribeHeaderError(response.ErrorClass, response.ErrorCode));

        /// <summary>
        /// Maps the error class and code of a refused job to a response code. Class 0x81 code 0x04
        /// is a CPU that refuses PUT/GET access; an S7-300 says so with 0x83 0x04; class 0x85 is
        /// an access error.
        /// </summary>
        internal static PlcResponseCode MapHeaderError(byte errorClass, byte errorCode)
        {
            if ((errorClass == 0x81 || errorClass == 0x83) && errorCode == 0x04)
            {
                return PlcResponseCode.AccessDenied;
            }
            if (errorClass == 0x85)
            {
                return PlcResponseCode.AccessDenied;
            }
            return PlcResponseCode.InternalError;
        }

        /// <summary>A hint for the errors that a CPU which is not set up for S7 access most often gives.</summary>
        private static string DescribeHeaderError(byte errorClass, byte errorCode)
        {
            if ((errorClass == 0x81 || errorClass == 0x83) && errorCode == 0x04)
            {
                return " (the CPU refused access: tick \"Permit access with PUT/GET communication " +
                       "from remote partner\" in the CPU's protection settings, compile and download the " +
                       "hardware configuration, and untick \"Optimized block access\" for the data block)";
            }
            if (errorClass == 0x85)
            {
                return " (access error: the address is out of range or the block does not exist)";
            }
            return string.Empty;
        }

        /// <summary>Maps the return code of one item to a response code.</summary>
        internal static PlcResponseCode MapReturnCode(DataTransportErrorCode code)
        {
            switch (code)
            {
                case DataTransportErrorCode.ACCESS_DENIED:
                    return PlcResponseCode.AccessDenied;
                case DataTransportErrorCode.INVALID_ADDRESS:
                    return PlcResponseCode.InvalidAddress;
                case DataTransportErrorCode.DATA_TYPE_NOT_SUPPORTED:
                    return PlcResponseCode.InvalidDatatype;
                case DataTransportErrorCode.NOT_FOUND:
                    return PlcResponseCode.NotFound;
                default:
                    return PlcResponseCode.InternalError;
            }
        }

        /// <summary>Maps a failed exchange to a response code.</summary>
        internal static PlcResponseCode MapException(Exception exception)
        {
            switch (exception)
            {
                case TimeoutException _:
                    return PlcResponseCode.RequestTimeout;
                case FormatException _:
                case InvalidCastException _:
                case OverflowException _:
                    return PlcResponseCode.InvalidDatatype;
                default:
                    return PlcResponseCode.InternalError;
            }
        }
    }
}
