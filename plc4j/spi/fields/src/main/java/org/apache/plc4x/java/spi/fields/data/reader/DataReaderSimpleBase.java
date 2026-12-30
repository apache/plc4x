/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.spi.fields.data.reader;

import org.apache.plc4x.java.spi.buffers.api.ReadBuffer;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.api.exceptions.BufferException;

public abstract class DataReaderSimpleBase<T> implements DataReader<T> {

    protected final ReadBuffer readBuffer;
    protected final int bitLength;

    public DataReaderSimpleBase(ReadBuffer readBuffer, int bitLength) {
        this.readBuffer = readBuffer;
        this.bitLength = bitLength;
    }

    @Override
    public int getPositionInBits() {
        return readBuffer.getPositionInBits();
    }

    @Override
    public void setPositionInBits(int positionInBits) {
        readBuffer.setPositionInBits(positionInBits);
    }

    @Override
    public void pushContext(WithOption... options) throws BufferException {
        readBuffer.pushContext(options);
    }

    @Override
    public void popContext(WithOption... options) throws BufferException {
        readBuffer.popContext(options);
    }

    @Override
    public ReadBuffer getReadBuffer() {
        return readBuffer;
    }

    /**
     * A simple value of at least one bit takes at least one bit from the input, whatever its
     * encoding. Not more is promised: a variable length encoding reads fewer bits than the field's
     * declared width.
     */
    @Override
    public int getMinimumReadLengthInBits() {
        return bitLength > 0 ? 1 : 0;
    }

}
