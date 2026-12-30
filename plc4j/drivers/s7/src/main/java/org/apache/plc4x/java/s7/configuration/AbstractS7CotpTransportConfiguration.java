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

package org.apache.plc4x.java.s7.configuration;

import org.apache.plc4x.java.s7.readwrite.DeviceGroup;
import org.apache.plc4x.java.s7.utils.S7TsapIdEncoder;
import org.apache.plc4x.java.transport.cotp.config.CotpTransportConfiguration;

/**
 * What the S7 driver's COTP transport configuration does beyond its options: it derives the COTP local and remote
 * TSAPs from the S7 rack, slot and device group. The options themselves are declared in {@code s7.options} and
 * generated into {@link S7CotpTransportConfiguration}, which extends this class (option
 * {@code transportConfigurationBases} of the generator). The {@code local-tsap}/{@code remote-tsap} parameters
 * inherited from {@link CotpTransportConfiguration} take precedence when set explicitly to a non-zero value.
 *
 * <p>The TSAP is always a derived value - it is never stored. {@link #getLocalTsap()} and {@link #getRemoteTsap()}
 * compute it on demand from the rack/slot/device-group parameters (or return the explicit override). This avoids any
 * drift between the TSAP and the rack/slot inputs it is derived from, which is important because the SPI
 * configuration parser injects field values directly via reflection and never invokes setters.</p>
 */
public abstract class AbstractS7CotpTransportConfiguration extends CotpTransportConfiguration {

    public static final int ISO_ON_TCP_PORT = 102;

    public abstract int getLocalRack();

    public abstract int getLocalSlot();

    public abstract DeviceGroup getLocalDeviceGroup();

    public abstract int getRemoteRack();

    public abstract int getRemoteSlot();

    public abstract DeviceGroup getRemoteDeviceGroup();

    @Override
    public int getLocalTsap() {
        return localTsap != 0
            ? localTsap
            : S7TsapIdEncoder.encodeS7TsapId(getLocalDeviceGroup(), getLocalRack(), getLocalSlot()) & 0xFFFF;
    }

    @Override
    public int getRemoteTsap() {
        return remoteTsap != 0
            ? remoteTsap
            : S7TsapIdEncoder.encodeS7TsapId(getRemoteDeviceGroup(), getRemoteRack(), getRemoteSlot()) & 0xFFFF;
    }

}
