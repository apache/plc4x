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
using org.apache.plc4net.drivers.s7.readwrite.model;

namespace org.apache.plc4net.drivers.s7
{
    /// <summary>PLC-driven alarm indications. Each item retains its generated S7 payload type.</summary>
    public sealed class S7AlarmSubscription : IAsyncDisposable
    {
        private readonly S7Connection _connection;
        private readonly Channel<S7PayloadUserDataItem> _items = Channel.CreateBounded<S7PayloadUserDataItem>(
            new BoundedChannelOptions(1024) { SingleReader = false, SingleWriter = true,
                FullMode = BoundedChannelFullMode.DropOldest });
        private readonly SemaphoreSlim _disposeGate = new(1, 1);
        private bool _disposed;

        internal S7AlarmSubscription(S7Connection connection, bool alarm8)
        {
            _connection = connection;
            Alarm8 = alarm8;
        }

        internal bool Alarm8 { get; }

        public IAsyncEnumerable<S7PayloadUserDataItem> ReadAllAsync(CancellationToken cancellationToken = default)
            => _items.Reader.ReadAllAsync(cancellationToken);

        internal void Publish(S7PayloadUserDataItem item) => _items.Writer.TryWrite(item);

        internal void Complete() => _items.Writer.TryComplete();

        public async ValueTask DisposeAsync()
        {
            await _disposeGate.WaitAsync().ConfigureAwait(false);
            try
            {
                if (_disposed)
                    return;
                await _connection.UnsubscribeAlarmsAsync(this).ConfigureAwait(false);
                _disposed = true;
                Complete();
            }
            finally { _disposeGate.Release(); }
        }
    }
}
