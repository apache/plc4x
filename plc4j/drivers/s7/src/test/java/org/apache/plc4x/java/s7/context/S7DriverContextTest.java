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
package org.apache.plc4x.java.s7.context;

import org.apache.plc4x.java.s7.readwrite.ControllerType;
import org.apache.plc4x.java.s7.configuration.S7Configuration;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.apache.plc4x.java.spi.config.exceptions.ConfigurationException;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import static org.junit.jupiter.api.Assertions.*;

class S7DriverContextTest {

    @Test
    void defaultsAreSane() {
        S7DriverContext ctx = new S7DriverContext();
        assertEquals(1024, ctx.getPduSize());
        assertEquals(8, ctx.getMaxAmqCaller());
        assertEquals(8, ctx.getMaxAmqCallee());
        assertEquals(ControllerType.ANY, ctx.getControllerType());
        assertEquals(10000, ctx.getReadTimeout());
    }

    @Test
    void applyConfigurationCopiesValues() {
        S7DriverContext ctx = new S7DriverContext();
        S7Configuration cfg = new S7Configuration();
        cfg.setPduSize(960);
        cfg.setMaxAmqCaller(4);
        cfg.setMaxAmqCallee(4);
        cfg.setReadTimeout(5000);
        cfg.setControllerType(ControllerType.S7_1500);
        ctx.applyConfiguration(cfg);
        // Without cotp.tpdu-size: TPDU 1024 holds 960, and the setup asks for 1024 - 16.
        assertEquals(1008, ctx.getPduSize());
        assertEquals(4, ctx.getMaxAmqCaller());
        assertEquals(4, ctx.getMaxAmqCallee());
        assertEquals(5000, ctx.getReadTimeout());
        assertEquals(ControllerType.S7_1500, ctx.getControllerType());
    }

    @Test
    void logoForcesSmallerPdu() {
        S7DriverContext ctx = new S7DriverContext();
        S7Configuration cfg = new S7Configuration();
        cfg.setControllerType(ControllerType.LOGO);
        // Default pdu-size is 1024; a LOGO works from 480, so TPDU 512 and 512 - 16 are asked for.
        ctx.applyConfiguration(cfg);
        assertEquals(496, ctx.getPduSize());
        assertEquals(ControllerType.LOGO, ctx.getControllerType());
    }

    @Test
    void anExplicitTpduSizeKeepsThePduSizeAsConfigured() {
        S7Configuration cfg = new S7Configuration();
        cfg.setPduSize(960);
        S7DriverContext ctx = new S7DriverContext();
        ctx.applyConfiguration(cfg, true);
        assertEquals(960, ctx.getPduSize());

        S7Configuration logo = new S7Configuration();
        logo.setControllerType(ControllerType.LOGO);
        S7DriverContext logoCtx = new S7DriverContext();
        logoCtx.applyConfiguration(logo, true);
        assertEquals(480, logoCtx.getPduSize());
    }

    /**
     * The TPDU size is the smallest of 128 to 8192 bytes that holds pdu-size, as plc4go's
     * getNearestMatchingTpduSize; the setup then asks for it minus 16 bytes. Above 8192, where
     * plc4go finds no TPDU size at all, 8192 is taken.
     */
    @ParameterizedTest(name = "pdu-size {0} -> TPDU {1}, PDU {2}")
    @CsvSource({
        "-1, 128, 112",
        "0, 128, 112",
        "1, 128, 112",
        "112, 128, 112",
        "128, 128, 112",
        "129, 256, 240",
        "240, 256, 240",
        "256, 256, 240",
        "257, 512, 496",
        "480, 512, 496",
        "512, 512, 496",
        "513, 1024, 1008",
        "960, 1024, 1008",
        "1024, 1024, 1008",
        "1025, 2048, 2032",
        "1920, 2048, 2032",
        "2048, 2048, 2032",
        "2049, 4096, 4080",
        "4096, 4096, 4080",
        "4097, 8192, 8176",
        "8192, 8192, 8176",
        "8193, 8192, 8176",
        "65535, 8192, 8176",
    })
    void theTpduSizeIsDerivedFromThePduSize(int pduSize, int expectedTpduSize, int expectedPduSize) {
        assertEquals(expectedTpduSize, S7DriverContext.tpduSizeFor(pduSize));
        S7Configuration cfg = new S7Configuration();
        cfg.setPduSize(pduSize);
        S7DriverContext ctx = new S7DriverContext();
        ctx.applyConfiguration(cfg);
        assertEquals(expectedPduSize, ctx.getPduSize());
    }

    @Test
    void unknownControllerTypeRejectedAtConfigParseTime() {
        // Field is enum-typed: ConfigurationFactory rejects unknown values up front
        // rather than silently falling back to ANY (the old String-based behaviour).
        ConfigurationException thrown = assertThrows(ConfigurationException.class, () -> new ConfigurationFactory()
            .createConfiguration(S7Configuration.class, "controller-type=not-a-real-type"));
        assertEquals("Option 'controller-type' must be one of ANY, S7_200, S7_300, S7_400, S7_1200, S7_1500, LOGO,"
            + " but was 'not-a-real-type'", thrown.getMessage());
    }

    @Test
    void settersWork() {
        S7DriverContext ctx = new S7DriverContext();
        ctx.setPduSize(123);
        ctx.setMaxAmqCaller(2);
        ctx.setMaxAmqCallee(3);
        ctx.setReadTimeout(456);
        ctx.setControllerType(ControllerType.S7_300);
        assertEquals(123, ctx.getPduSize());
        assertEquals(2, ctx.getMaxAmqCaller());
        assertEquals(3, ctx.getMaxAmqCallee());
        assertEquals(456, ctx.getReadTimeout());
        assertEquals(ControllerType.S7_300, ctx.getControllerType());
    }
}
