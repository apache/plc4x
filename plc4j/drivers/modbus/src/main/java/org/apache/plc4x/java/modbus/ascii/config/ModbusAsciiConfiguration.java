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
package org.apache.plc4x.java.modbus.ascii.config;

import org.apache.plc4x.java.modbus.types.ModbusByteOrder;
import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Description;
import org.apache.plc4x.java.spi.config.annotations.Since;
import org.apache.plc4x.java.spi.config.annotations.defaults.BooleanDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.StringDefaultValue;

public class ModbusAsciiConfiguration implements Configuration {

    @ConfigurationParameter("request-timeout-ms")
    @IntDefaultValue(5_000)
    @Description("Default timeout for all types of requests. The timeout covers the full time from submission including queueing; queued requests whose remaining budget falls below a small dispatch margin (at most a quarter of the timeout, capped at 50 ms) fail fast instead of being sent.")
    private int requestTimeout;

    @ConfigurationParameter("default-unit-identifier")
    @IntDefaultValue(1)
    @Description("Unit-identifier or slave-id that identifies the target PLC (On RS485 multiple Modbus Devices can be listening). Defaults to 1.")
    private int defaultUnitIdentifier;

    @ConfigurationParameter("ping-address")
    @StringDefaultValue("4x00001:BOOL")
    @Description("Simple address, that the driver will use to check, if the connection to a given device is active (Defaults to reading holding-register 1).")
    private String pingAddress;

    @ConfigurationParameter("default-payload-byte-order")
    @StringDefaultValue("BIG_ENDIAN")
    @Description("Default encoding used for transporting register values (Defaults to BIG_ENDIAN).\n" +
        "Allowed values are: \n" +
        " - BIG_ENDIAN\n" +
        " - LITTLE_ENDIAN\n" +
        " - BIG_ENDIAN_BYTE_SWAP\n" +
        " - LITTLE_ENDIAN_BYTE_SWAP\n")
    @Since("0.13.0")
    private ModbusByteOrder defaultPayloadByteOrder;

    @ConfigurationParameter("max-coils-per-request")
    @IntDefaultValue(2000)
    @Description("Maximum number of coils addressable in one request (Defaults to 2000)")
    @Since("0.13.0")
    private int maxCoilsPerRequest;

    @ConfigurationParameter("max-registers-per-request")
    @IntDefaultValue(125)
    @Description("Maximum number of registers addressable in one request (Defaults to 125)")
    @Since("0.13.0")
    private int maxRegistersPerRequest;

    @ConfigurationParameter("single-coil-write")
    @BooleanDefaultValue(false)
    @Description("Write a single coil with function code 0x05 (write single coil) instead of 0x0F (write multiple coils), for devices that do not support 0x0F. A write of several coils still uses 0x0F (Defaults to false).")
    @Since("1.1.0")
    private boolean singleCoilWrite;

    public int getRequestTimeout() {
        return requestTimeout;
    }

    public void setRequestTimeout(int requestTimeout) {
        this.requestTimeout = requestTimeout;
    }

    public int getDefaultUnitIdentifier() {
        return defaultUnitIdentifier;
    }

    public void setDefaultUnitIdentifier(int defaultUnitIdentifier) {
        this.defaultUnitIdentifier = defaultUnitIdentifier;
    }

    public String getPingAddress() {
        return pingAddress;
    }

    public void setPingAddress(String pingAddress) {
        this.pingAddress = pingAddress;
    }

    public ModbusByteOrder getDefaultPayloadByteOrder() {
        return defaultPayloadByteOrder;
    }

    public void setDefaultPayloadByteOrder(ModbusByteOrder defaultPayloadByteOrder) {
        this.defaultPayloadByteOrder = defaultPayloadByteOrder;
    }

    public int getMaxCoilsPerRequest() {
        return maxCoilsPerRequest;
    }

    public void setMaxCoilsPerRequest(int maxCoilsPerRequest) {
        this.maxCoilsPerRequest = maxCoilsPerRequest;
    }

    public int getMaxRegistersPerRequest() {
        return maxRegistersPerRequest;
    }

    public void setMaxRegistersPerRequest(int maxRegistersPerRequest) {
        this.maxRegistersPerRequest = maxRegistersPerRequest;
    }

    public boolean isSingleCoilWrite() {
        return singleCoilWrite;
    }

    public void setSingleCoilWrite(boolean singleCoilWrite) {
        this.singleCoilWrite = singleCoilWrite;
    }

    @Override
    public String toString() {
        return "ModbusAsciiConfiguration{" +
            "requestTimeout=" + requestTimeout +
            ", unitIdentifier=" + defaultUnitIdentifier +
            ", pingAddress=" + pingAddress +
            ", defaultPayloadByteOrder=" + defaultPayloadByteOrder +
            ", maxCoilsPerRequest=" + maxCoilsPerRequest +
            ", maxRegistersPerRequest=" + maxRegistersPerRequest +
            ", singleCoilWrite=" + singleCoilWrite +
            '}';
    }

}
