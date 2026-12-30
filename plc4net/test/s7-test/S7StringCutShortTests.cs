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

using org.apache.plc4net.drivers.s7.readwrite.model;
using org.apache.plc4net.spi.generation;
using Xunit;

namespace org.apache.plc4net.drivers.s7.test
{
    /// <summary>
    /// An S7 STRING says how many characters it holds (current length). Data that ends before those
    /// characters do holds a shortened string: parsing it is an error, not a shorter value.
    /// </summary>
    public class S7StringCutShortTests
    {
        [Fact]
        public void StringEndingBeforeItsCurrentLengthIsAnError()
        {
            // max length 10, current length 5, only two characters follow
            var io = new ReadBuffer(new byte[] { 10, 5, (byte)'a', (byte)'b' });
            Assert.Throws<ParseException>(() => S7StaticHelper.ParseS7String(io, 10, "UTF8"));
        }

        [Fact]
        public void StringWithoutItsPaddingIsRead()
        {
            // max length 10, current length 2, the padding after the characters is missing
            var io = new ReadBuffer(new byte[] { 10, 2, (byte)'a', (byte)'b' });
            Assert.Equal("ab", S7StaticHelper.ParseS7String(io, 10, "UTF8"));
        }
    }
}
