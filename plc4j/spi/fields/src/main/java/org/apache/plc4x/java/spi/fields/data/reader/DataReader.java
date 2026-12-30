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

public interface DataReader<T> extends /*ByteOrderAware, */PositionAware, ContextReader {

    T read(WithOption... options) throws BufferException;

    ReadBuffer getReadBuffer();

    /**
     * The fewest bits one successful {@link #read} takes from the input, as far as this reader can
     * promise it. An array reader uses it to see that a count read from the wire cannot fit in what
     * is left of the message before it reads a single element.
     *
     * @return a lower bound of the bits a read consumes; 0 when a read may consume nothing or the
     * reader cannot tell (a complex type whose fields may all be absent, say)
     */
    default int getMinimumReadLengthInBits() {
        return 0;
    }

}
