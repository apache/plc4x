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

// Code generated from the mspec by plc4net-code-gen. DO NOT EDIT.

using System;
using System.Linq;
using org.apache.plc4net.spi.drivers;
using org.apache.plc4net.spi.generation;

namespace org.apache.plc4net.drivers.modbus.readwrite.model
{
    public partial class ModbusPDUWriteFileRecordResponse : ModbusPDU
    {
        public override bool ErrorFlag => false;
        public override byte FunctionFlag => (byte) (0x15);
        public override bool Response => true;

        public System.Collections.Generic.List<ModbusPDUWriteFileRecordResponseItem> Items { get; }

        public ModbusPDUWriteFileRecordResponse(System.Collections.Generic.List<ModbusPDUWriteFileRecordResponseItem> items)
        {
            Items = items;
        }

        public static new ModbusPDUWriteFileRecordResponse StaticParse(ReadBuffer readBuffer, bool response)
        {
            var byteCount = readBuffer.ReadByte("byteCount", 8);
            var items = new System.Collections.Generic.List<ModbusPDUWriteFileRecordResponseItem>();
            var _itemsEnd = readBuffer.GetEndPosOfLength("items", (long) (byteCount));
            while (readBuffer.GetPos() < _itemsEnd)
            {
                var _itemsBefore = readBuffer.GetPos();
                items.Add(ModbusPDUWriteFileRecordResponseItem.StaticParse(readBuffer));
                readBuffer.EnsureAdvanced(_itemsBefore, "items", items.Count - 1);
            }
            return new ModbusPDUWriteFileRecordResponse(items);
        }

        protected override void SerializeChild(WriteBuffer writeBuffer)
        {
            writeBuffer.WriteByte("byteCount", 8, (byte) (ModbusStaticHelper.ArraySizeInBytes(Items)));
            foreach (var _e in Items)
            {
                _e.Serialize(writeBuffer);
            }
        }

        protected override int GetLengthInBitsChild()
        {
            var lengthInBits = 0;
            lengthInBits += 8;
            lengthInBits += Items.Sum(_e => _e.GetLengthInBits());
            return lengthInBits;
        }

    }
}
