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
package org.apache.plc4x.java.ads.configuration;

import org.apache.commons.lang3.ArrayUtils;
import org.apache.plc4x.java.ads.readwrite.AmsNetId;
import org.apache.plc4x.java.spi.config.ConfigurationParameterConverter;

import java.util.regex.Pattern;
import java.util.stream.Stream;

/**
 * What {@link AdsConfiguration}, which is generated from ads.options, has beside its options: the parsing of an AMS
 * net id, which the specification declares as a string, and the accessors the hand-written class had under other
 * names. Static members are reached through {@code AdsConfiguration} as before ({@code AdsConfiguration.amsNetIdOf},
 * {@code AdsConfiguration.AmsNetIdConverter}).
 */
public abstract class AdsConfigurationBase {

    public static final Pattern AMS_NET_ID_PATTERN =
        Pattern.compile("\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}\\.\\d{1,3}");

    /**
     * @return request-timeout-ms, in milliseconds
     */
    public abstract int getRequestTimeout();

    public abstract void setRequestTimeout(int requestTimeout);

    /**
     * @return request-timeout-ms, in milliseconds
     * @deprecated the getter generated from ads.options is {@link #getRequestTimeout()}
     */
    @Deprecated
    public int getTimeoutRequest() {
        return getRequestTimeout();
    }

    /**
     * @deprecated the setter generated from ads.options is {@link #setRequestTimeout(int)}
     */
    @Deprecated
    public void setTimeoutRequest(int timeoutRequest) {
        setRequestTimeout(timeoutRequest);
    }

    public static class AmsNetIdConverter implements ConfigurationParameterConverter<AmsNetId> {

        @Override
        public Class<AmsNetId> getType() {
            return AmsNetId.class;
        }

        @Override
        public AmsNetId convert(String value) {
            return amsNetIdOf(value);
        }
    }

    public static AmsNetId amsNetIdOf(String address) {
        if (!AMS_NET_ID_PATTERN.matcher(address).matches()) {
            throw new IllegalArgumentException(address + " must match " + AMS_NET_ID_PATTERN);
        }
        String[] split = address.split("\\.");
        short[] shorts = ArrayUtils.toPrimitive(Stream.of(split).map(Integer::parseInt).map(Integer::shortValue).toArray(Short[]::new));
        // Each octet travels as a uint 8: a larger one was accepted here and failed when the first request was sent.
        for (short octet : shorts) {
            if (octet > 255) {
                throw new IllegalArgumentException(address + " is not an AMS net id: each of its six octets must be from 0 to 255");
            }
        }
        return new AmsNetId(shorts[0], shorts[1], shorts[2], shorts[3], shorts[4], shorts[5]);
    }

}
