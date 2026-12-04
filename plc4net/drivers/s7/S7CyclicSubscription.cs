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
using System.Threading;
using System.Threading.Channels;
using System.Threading.Tasks;
using org.apache.plc4net.api.value;

namespace org.apache.plc4net.drivers.s7
{
    /// <summary>A PLC-driven S7 cyclic subscription to one tag.</summary>
    public sealed class S7CyclicSubscription : IAsyncDisposable
    {
        private readonly S7Connection _connection;
        private readonly Channel<IPlcValue> _values = Channel.CreateBounded<IPlcValue>(
            new BoundedChannelOptions(1) { SingleReader = false, SingleWriter = true,
                FullMode = BoundedChannelFullMode.DropOldest });
        private readonly SemaphoreSlim _disposeGate = new(1, 1);
        private bool _disposed;

        internal S7CyclicSubscription(S7Connection connection, byte jobId, S7Tag tag)
        {
            _connection = connection;
            JobId = jobId;
            Tag = tag;
        }

        public byte JobId { get; }
        public S7Tag Tag { get; }

        /// <summary>Reads the most recent PLC push; slow consumers skip older values.</summary>
        public IAsyncEnumerable<IPlcValue> ReadAllAsync(CancellationToken cancellationToken = default)
            => _values.Reader.ReadAllAsync(cancellationToken);

        internal void Publish(IPlcValue value) => _values.Writer.TryWrite(value);
        internal void Complete() => _values.Writer.TryComplete();

        public async ValueTask DisposeAsync()
        {
            await _disposeGate.WaitAsync().ConfigureAwait(false);
            try
            {
                if (_disposed)
                    return;
                await _connection.UnsubscribeNativeAsync(this).ConfigureAwait(false);
                _disposed = true;
                Complete();
            }
            finally { _disposeGate.Release(); }
        }
    }
}
