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
package org.apache.plc4x.java.knxnetip.configuration;

import org.apache.plc4x.java.knxnetip.readwrite.KnxLayer;
import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.config.annotations.ConfigurationParameter;
import org.apache.plc4x.java.spi.config.annotations.Secret;
import org.apache.plc4x.java.spi.config.annotations.Description;
import org.apache.plc4x.java.spi.config.annotations.Since;
import org.apache.plc4x.java.spi.config.annotations.defaults.BooleanDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.IntDefaultValue;
import org.apache.plc4x.java.spi.config.annotations.defaults.StringDefaultValue;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;

import java.io.File;

public class KnxNetIpConfiguration implements Configuration {

    @ConfigurationParameter("knxproj-file-path")
    @Description("Path to the `knxproj` file. The default KNXnet/IP protocol doesn't provide all the information needed to be able to fully decode the messages.")
    public File knxprojFile;

    @Secret
    @ConfigurationParameter("knxproj-password")
    @Description("Optional password needed to read the knxproj file.")
    public String knxprojPassword;

    @ConfigurationParameter("group-address-num-levels")
    @IntDefaultValue(3)
    @Description("""
        KNX Addresses can be encoded in multiple ways. Which encoding is used, is too not provided by the protocol itself so it has to be provided externally:
        
        - 3 Levels: {main-group (5 bit)}/{middle-group (3 bit)}/{sub-group (8 bit)}
        - 2 Levels: {main-group (5 bit)}/{sub-group (11 bit)}
        - 1 Level: {sub-group (16 bit)}
        
        The default is 3 levels. If the `knxproj-file-path` this information is provided by the file.""")
    public int groupAddressNumLevels = 3;

    @ConfigurationParameter("connection-type")
    @StringDefaultValue("LINK_LAYER")
    @Description("""
        Type of connection used to communicate. Possible values are:
        
        - 'LINK_LAYER' (default): The client becomes a participant of the KNX bus and gets it's own individual KNX address.
        - 'RAW': The client gets unmanaged access to the bus (be careful with this)
        - 'BUSMONITOR': The client operates as a busmonitor where he can't actively participate on the bus. Only one 'BUSMONITOR' connection is allowed at the same time on a KNXnet/IP gateway.""")
    public String connectionType = "LINK_LAYER";

    @ConfigurationParameter("request-timeout-ms")
    @IntDefaultValue(10_000)
    @Description("Maximum time (in milliseconds) to wait for a reply during the KNXnet/IP search, connect and tunnelling exchanges.")
    public int requestTimeout = 10_000;

    @ConfigurationParameter("nat-mode")
    @BooleanDefaultValue(false)
    @Description("Use the NAT mode of KNXnet/IP: the requests name 0.0.0.0:0 as the client's endpoint, so the gateway answers to the address and port they came from instead of the client's local address. Needed when a NAT router sits between the client and the gateway.")
    @Since("1.1.0")
    public boolean natMode;

    public File getKnxprojFile() {
        return knxprojFile;
    }

    public void setKnxprojFile(File knxprojFile) {
        this.knxprojFile = knxprojFile;
    }

    public String getKnxprojPassword() {
        return knxprojPassword;
    }

    public void setKnxprojPassword(String knxprojPassword) {
        this.knxprojPassword = knxprojPassword;
    }

    public int getGroupAddressNumLevels() {
        return groupAddressNumLevels;
    }

    public void setGroupAddressNumLevels(int groupAddressNumLevels) {
        this.groupAddressNumLevels = groupAddressNumLevels;
    }

    public String getConnectionType() {
        return connectionType;
    }

    public void setConnectionType(String connectionType) {
        try {
            KnxLayer.valueOf("TUNNEL_" + connectionType.toUpperCase());
        } catch (IllegalArgumentException e) {
            throw new ConfigurationException("Value provided for connection-type invalid.");
        }
        this.connectionType = connectionType.toUpperCase();
    }

    public int getRequestTimeout() {
        return requestTimeout;
    }

    public void setRequestTimeout(int requestTimeout) {
        this.requestTimeout = requestTimeout;
    }

    public boolean isNatMode() {
        return natMode;
    }

    public void setNatMode(boolean natMode) {
        this.natMode = natMode;
    }

    @Override
    public String toString() {
        return "KnxNetIpConfiguration{" +
            "knxprojFile=" + knxprojFile +
            ", groupAddressNumLevels=" + groupAddressNumLevels +
            ", connectionType='" + connectionType + '\'' +
            ", natMode=" + natMode +
            '}';
    }

}
