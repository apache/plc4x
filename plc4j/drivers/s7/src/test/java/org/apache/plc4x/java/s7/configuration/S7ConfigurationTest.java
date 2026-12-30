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

import org.apache.plc4x.java.s7.readwrite.ControllerType;
import org.apache.plc4x.java.s7.readwrite.DeviceGroup;
import org.junit.jupiter.api.Test;

import java.util.Arrays;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

class S7ConfigurationTest {

    @Test
    void defaultsMatchAnnotations() {
        S7Configuration cfg = new S7Configuration();
        assertEquals(1024, cfg.getPduSize());
        assertEquals(8, cfg.getMaxAmqCaller());
        assertEquals(8, cfg.getMaxAmqCallee());
        assertEquals(ControllerType.ANY, cfg.getControllerType());
        assertEquals(10000, cfg.getReadTimeout());
        assertEquals(4000, cfg.getHaHeartbeatInterval());
        assertEquals(2000, cfg.getHaFailoverTimeout());
    }

    @Test
    void allSettersRoundTrip() {
        S7Configuration cfg = new S7Configuration();
        cfg.setPduSize(480);
        cfg.setMaxAmqCaller(2);
        cfg.setMaxAmqCallee(2);
        cfg.setControllerType(ControllerType.S7_1200);
        cfg.setReadTimeout(5000);
        cfg.setHaHeartbeatInterval(8000);
        cfg.setHaFailoverTimeout(3000);

        assertEquals(480, cfg.getPduSize());
        assertEquals(2, cfg.getMaxAmqCaller());
        assertEquals(2, cfg.getMaxAmqCallee());
        assertEquals(ControllerType.S7_1200, cfg.getControllerType());
        assertEquals(5000, cfg.getReadTimeout());
        assertEquals(8000, cfg.getHaHeartbeatInterval());
        assertEquals(3000, cfg.getHaFailoverTimeout());
    }

    // ControllerType and DeviceGroup are generated from s7.mspec, the values of controller-type and the two device
    // groups come from s7.options: a value one has and the other lacks would be documented and refused, or accepted
    // and undocumented.
    @Test
    void theEnumsHaveExactlyTheValuesTheOptionsSpecificationAllows() {
        assertEquals(Arrays.stream(ControllerType.values()).map(Enum::name).toList(), S7Configuration.CONTROLLER_TYPE_VALUES);
        List<String> deviceGroups = Arrays.stream(DeviceGroup.values()).map(Enum::name).toList();
        assertEquals(deviceGroups, S7CotpTransportConfiguration.LOCAL_DEVICE_GROUP_VALUES);
        assertEquals(deviceGroups, S7CotpTransportConfiguration.REMOTE_DEVICE_GROUP_VALUES);
    }
}
