/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.iec608705104.configuration;

import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Description;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;

public class Iec608705014Configuration implements Configuration {

    @ConfigurationParameter("request-timeout-ms")
    @IntDefaultValue(4000)
    @Description("Maximum time (in milliseconds) to wait for the test-frame and start-data-transfer handshake replies during connection setup.")
    protected int requestTimeout;

    @ConfigurationParameter("ack-threshold")
    @IntDefaultValue(8)
    @Description("Acknowledgement window ('w' in IEC 60870-5-104): the number of I-format frames received before an S-format acknowledgement is sent. 1 to 32767.")
    protected int ackThreshold;

    public int getAckThreshold() {
        return ackThreshold;
    }

    public void setAckThreshold(int ackThreshold) {
        this.ackThreshold = ackThreshold;
    }

    public int getRequestTimeout() {
        return requestTimeout;
    }

    public void setRequestTimeout(int requestTimeout) {
        this.requestTimeout = requestTimeout;
    }

}
