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
package org.apache.plc4x.java.cbus;

import org.apache.plc4x.java.cbus.configuration.CBusConfiguration;
import org.apache.plc4x.java.cbus.readwrite.CBusOptions;
import org.junit.jupiter.api.Test;

import static org.assertj.core.api.Assertions.assertThat;

class CBusConnectionTest {

    // srchk was accepted and then ignored: the codec always parsed without checksums.
    @Test
    void theCodecChecksMessagesWhenSrchkIsSet() {
        CBusConfiguration configuration = new CBusConfiguration();
        configuration.setSrchk(false);
        configuration.setSrchk(true);

        CBusOptions options = CBusConnection.codecOptions(configuration);

        assertThat(options.getSrchk()).isTrue();
        assertThat(options.getConnect()).isFalse();
        assertThat(options.getSmart()).isFalse();
        assertThat(options.getIdmon()).isFalse();
        assertThat(options.getExstat()).isFalse();
        assertThat(options.getMonitor()).isFalse();
        assertThat(options.getMonall()).isFalse();
        assertThat(options.getPun()).isFalse();
        assertThat(options.getPcn()).isFalse();
    }

    // srchk has one default in every language, true, as plc4go sets the PCI up.
    @Test
    void theCodecChecksMessagesByDefault() {
        assertThat(CBusConnection.codecOptions(new CBusConfiguration()).getSrchk()).isTrue();
    }

    @Test
    void theCodecParsesWithoutChecksumsWhenSrchkIsOff() {
        CBusConfiguration configuration = new CBusConfiguration();
        configuration.setSrchk(false);

        assertThat(CBusConnection.codecOptions(configuration).getSrchk()).isFalse();
    }
}
