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
package org.apache.plc4x.java.abeth;

import org.apache.plc4x.java.abeth.configuration.AbEthConfiguration;
import org.apache.plc4x.java.abeth.configuration.AbEthTransports;
import org.apache.plc4x.java.abeth.tag.AbEthTag;
import org.apache.plc4x.java.spi.config.Configuration;
import org.apache.plc4x.java.spi.drivers.ConnectionBase;
import org.apache.plc4x.java.spi.drivers.DriverBase;
import org.apache.plc4x.java.spi.transports.api.Transport;
import org.apache.plc4x.java.spi.transports.api.TransportInstance;
import org.apache.plc4x.java.spi.transports.api.config.TransportConfiguration;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;

import java.util.List;
import java.util.Optional;
import java.util.Set;

public class AbEthDriver extends DriverBase {

    /**
     * The port an AB-ETH interface listens on; ab-eth.options declares it as the default port of the tcp
     * transport, which the driver and its transport configuration take from the generated code.
     */
    public static final int AB_ETH_PORT = 2222;

    @Override
    public String getProtocolCode() {
        return "ab-eth";
    }

    @Override
    public String getProtocolName() {
        return "Allen Bradley ETH";
    }

    @Override
    protected Class<? extends Configuration> getConfigurationClass() {
        return AbEthConfiguration.class;
    }

    @Override
    protected Class<? extends TransportConfiguration> getTransportConfigurationClass(Transport<?> transport) {
        Class<? extends TransportConfiguration> configurationClass =
            AbEthTransports.configurationClass(transport.getTransportCode());
        return (configurationClass != null) ? configurationClass : super.getTransportConfigurationClass(transport);
    }

    @Override
    public Optional<String> getDefaultTransportCode() {
        return AbEthTransports.defaultTransportCode();
    }

    @Override
    public List<String> getSupportedTransportCodes() {
        return AbEthTransports.supportedTransportCodes();
    }

    @Override
    public Set<Integer> defaultPorts(String transportCode) {
        return AbEthTransports.defaultPorts(transportCode);
    }

    @Override
    protected boolean canRead() {
        return true;
    }

    @Override
    protected ConnectionBase<?> getConnection(Configuration configuration,
                                              TransportInstance<?> transportInstance,
                                              AuditLog auditLog) {
        return new AbEthConnection((AbEthConfiguration) configuration, transportInstance, auditLog);
    }

    @Override
    public AbEthTag prepareTag(String tagAddress) {
        return AbEthTag.of(tagAddress);
    }

}
