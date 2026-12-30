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

namespace org.apache.plc4net.drivers.s7.readwrite.model
{
    public partial class AlarmMessageAckPushType : IMessage
    {
        public DateAndTime TimeStamp { get; }
        public byte FunctionId { get; }
        public byte NumberOfObjects { get; }
        public System.Collections.Generic.List<AlarmMessageAckObjectPushType> MessageObjects { get; }

        public AlarmMessageAckPushType(DateAndTime timeStamp, byte functionId, byte numberOfObjects, System.Collections.Generic.List<AlarmMessageAckObjectPushType> messageObjects)
        {
            TimeStamp = timeStamp;
            FunctionId = functionId;
            NumberOfObjects = numberOfObjects;
            MessageObjects = messageObjects;
        }

        public static AlarmMessageAckPushType StaticParse(ReadBuffer readBuffer)
        {
            var timeStamp = DateAndTime.StaticParse(readBuffer);
            var functionId = readBuffer.ReadByte("functionId", 8);
            var numberOfObjects = readBuffer.ReadByte("numberOfObjects", 8);
            var messageObjects = new System.Collections.Generic.List<AlarmMessageAckObjectPushType>();
            var _messageObjectsCnt = readBuffer.GetCount("messageObjects", (long) (numberOfObjects), 1);
            for (var _messageObjectsI = 0; _messageObjectsI < _messageObjectsCnt; _messageObjectsI++)
            {
                messageObjects.Add(AlarmMessageAckObjectPushType.StaticParse(readBuffer));
            }
            return new AlarmMessageAckPushType(timeStamp, functionId, numberOfObjects, messageObjects);
        }

        public void Serialize(WriteBuffer writeBuffer)
        {
            TimeStamp.Serialize(writeBuffer);
            writeBuffer.WriteByte("functionId", 8, FunctionId);
            writeBuffer.WriteByte("numberOfObjects", 8, NumberOfObjects);
            foreach (var _e in MessageObjects)
            {
                _e.Serialize(writeBuffer);
            }
        }

        public int GetLengthInBits()
        {
            var lengthInBits = 0;
            lengthInBits += TimeStamp.GetLengthInBits();
            lengthInBits += 8;
            lengthInBits += 8;
            lengthInBits += MessageObjects.Sum(_e => _e.GetLengthInBits());
            return lengthInBits;
        }

        public int GetLengthInBytes() => (GetLengthInBits() + 7) / 8;
    }
}
