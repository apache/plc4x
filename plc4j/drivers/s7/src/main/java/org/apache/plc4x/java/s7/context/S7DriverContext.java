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

/**
 * Per-connection mutable S7 protocol state. Replaces the SPI1 driver context that the
 * old {@code s7light} stack used; now plain POJO held by {@code S7CotpConnection}.
 */
public class S7DriverContext {

    private int pduSize = 1024;
    private int maxAmqCaller = 8;
    private int maxAmqCallee = 8;
    private ControllerType controllerType = ControllerType.ANY;
    private int readTimeout = 10000;

    /**
     * Whether the device responded successfully to the SZL probe at connect time. Drives
     * the per-device {@code isBrowseSupported} / {@code isSubscribeSupported} metadata
     * flags — and, by extension, whether the connection wires up the S7Comm UserData
     * services on first use. LOGO and other low-end devices that don't speak SZL get
     * {@code false} here and only ever see plain Read/Write var traffic.
     */
    private boolean userDataServicesSupported = false;
    private String articleNumber = "";

    /** The TPDU sizes COTP knows, smallest first. */
    private static final int[] TPDU_SIZES = {128, 256, 512, 1024, 2048, 4096, 8192};

    /**
     * What the S7 setup communication asks for less than the COTP TPDU size, so that an S7 PDU of
     * the size the PLC grants fits into one TPDU with its COTP header.
     */
    static final int TPDU_OVERHEAD = 16;

    /**
     * The COTP TPDU size the driver asks for when {@code cotp.tpdu-size} is not given: the smallest
     * of 128 to 8192 bytes that holds the given {@code pdu-size} (as plc4go does), 8192 for a
     * larger one.
     */
    public static int tpduSizeFor(int pduSize) {
        for (int tpduSize : TPDU_SIZES) {
            if (tpduSize >= pduSize) {
                return tpduSize;
            }
        }
        return TPDU_SIZES[TPDU_SIZES.length - 1];
    }

    /**
     * The {@code pdu-size} the driver works from: the configured one, except that a LOGO left at
     * the default of 1024 gets 480, as the Siemens LOGO only supports a small PDU size.
     */
    public static int effectivePduSize(S7Configuration configuration) {
        int pduSize = configuration.getPduSize();
        if (configuration.getControllerType() == ControllerType.LOGO && pduSize == 1024) {
            pduSize = 480;
        }
        return pduSize;
    }

    /**
     * Applies the configuration as for a connection whose {@code cotp.tpdu-size} is not given.
     */
    public void applyConfiguration(S7Configuration configuration) {
        applyConfiguration(configuration, false);
    }

    /**
     * @param tpduSizeGiven whether {@code cotp.tpdu-size} is given in the connection string. If it
     *                      is, the setup communication asks for {@code pdu-size} as it is; if not,
     *                      the COTP TPDU size is derived from {@code pdu-size} ({@link #tpduSizeFor})
     *                      and the setup asks for that TPDU size minus 16 bytes, as plc4go does.
     */
    public void applyConfiguration(S7Configuration configuration, boolean tpduSizeGiven) {
        this.maxAmqCaller = configuration.getMaxAmqCaller();
        this.maxAmqCallee = configuration.getMaxAmqCallee();
        this.readTimeout = configuration.getReadTimeout();
        this.controllerType = configuration.getControllerType() == null
            ? ControllerType.ANY : configuration.getControllerType();
        int configuredPduSize = effectivePduSize(configuration);
        // The PDU size is theoretically not bound by the COTP TPDU size, but the driver sends every
        // S7 message in one TPDU, so it asks for the largest PDU that fits into the TPDU it asks for.
        this.pduSize = tpduSizeGiven ? configuredPduSize : tpduSizeFor(configuredPduSize) - TPDU_OVERHEAD;
    }

    public int getPduSize() { return pduSize; }
    public void setPduSize(int v) { this.pduSize = v; }

    public int getMaxAmqCaller() { return maxAmqCaller; }
    public void setMaxAmqCaller(int v) { this.maxAmqCaller = v; }

    public int getMaxAmqCallee() { return maxAmqCallee; }
    public void setMaxAmqCallee(int v) { this.maxAmqCallee = v; }

    public ControllerType getControllerType() { return controllerType; }
    public void setControllerType(ControllerType v) { this.controllerType = v; }

    public int getReadTimeout() { return readTimeout; }
    public void setReadTimeout(int v) { this.readTimeout = v; }

    public boolean isUserDataServicesSupported() { return userDataServicesSupported; }
    public void setUserDataServicesSupported(boolean v) { this.userDataServicesSupported = v; }

    public String getArticleNumber() { return articleNumber; }
    public void setArticleNumber(String v) { this.articleNumber = v == null ? "" : v; }
}
