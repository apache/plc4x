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
package org.apache.plc4x.java.knxnetip.tag;

import org.apache.plc4x.java.api.exceptions.PlcInvalidTagException;
import org.apache.plc4x.java.api.model.ArrayInfo;
import org.apache.plc4x.java.api.model.PlcTag;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.knxnetip.ets.model.GroupAddress;

import java.util.List;
import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

public class KnxNetIpTag implements PlcTag {

    private static final String WILDCARD = "*";
    /** Optional {@code :DPT<n>[.<sub>]} suffix used to override the wire datatype. */
    private static final String DPT_SUFFIX = "(?::(?<dpt>DPT\\d+(?:\\.\\d+)?))?";
    private static final Pattern KNX_GROUP_ADDRESS_1_LEVEL =
        Pattern.compile("^(?<mainGroup>(\\d{1,5}|\\*))" + DPT_SUFFIX + "$",
            Pattern.CASE_INSENSITIVE);
    private static final Pattern KNX_GROUP_ADDRESS_2_LEVEL =
        Pattern.compile("^(?<mainGroup>(\\d{1,2}|\\*))/(?<subGroup>(\\d{1,4}|\\*))" + DPT_SUFFIX + "$",
            Pattern.CASE_INSENSITIVE);
    private static final Pattern KNX_GROUP_ADDRESS_3_LEVEL =
        Pattern.compile("^(?<mainGroup>(\\d{1,2}|\\*))/(?<middleGroup>(\\d|\\*))/(?<subGroup>(\\d{1,3}|\\*))" + DPT_SUFFIX + "$",
            Pattern.CASE_INSENSITIVE);

    private final int levels;
    private final String mainGroup;
    private final String middleGroup;
    private final String subGroup;
    private final String dptId;

    public static boolean matches(String tagString) {
        return KNX_GROUP_ADDRESS_3_LEVEL.matcher(tagString).matches() ||
            KNX_GROUP_ADDRESS_2_LEVEL.matcher(tagString).matches() ||
            KNX_GROUP_ADDRESS_1_LEVEL.matcher(tagString).matches();
    }

    public static KnxNetIpTag of(String tagString) {
        // Order: try 3-level, then 2-level, then 1-level (most specific first so
        // that "1/2/3" doesn't accidentally match as a 1-level number).
        Matcher matcher = KNX_GROUP_ADDRESS_3_LEVEL.matcher(tagString);
        if (matcher.matches()) {
            return new KnxNetIpTag(3, matcher.group("mainGroup"),
                matcher.group("middleGroup"), matcher.group("subGroup"), matcher.group("dpt"));
        }
        matcher = KNX_GROUP_ADDRESS_2_LEVEL.matcher(tagString);
        if (matcher.matches()) {
            return new KnxNetIpTag(2, matcher.group("mainGroup"), null,
                matcher.group("subGroup"), matcher.group("dpt"));
        }
        matcher = KNX_GROUP_ADDRESS_1_LEVEL.matcher(tagString);
        if (matcher.matches()) {
            return new KnxNetIpTag(1, matcher.group("mainGroup"), null, null, matcher.group("dpt"));
        }
        throw new PlcInvalidTagException("Unable to parse address: " + tagString);
    }

    public KnxNetIpTag(int levels, String mainGroup, String middleGroup, String subGroup) {
        this(levels, mainGroup, middleGroup, subGroup, null);
    }

    public KnxNetIpTag(int levels, String mainGroup, String middleGroup, String subGroup, String dptId) {
        this.levels = levels;
        this.mainGroup = mainGroup;
        this.middleGroup = middleGroup;
        this.subGroup = subGroup;
        this.dptId = dptId == null ? null : dptId.toUpperCase(Locale.ROOT);
    }

    /**
     * Optional DPT identifier (e.g. {@code DPT1}, {@code DPT9.001}) supplied via
     * the {@code :DPT…} suffix. Used to drive the encoder when no ETS model
     * entry is available for the group address.
     */
    public String getDptId() {
        return dptId;
    }

    public int getLevels() {
        return levels;
    }

    public String getMainGroup() {
        return mainGroup;
    }

    public String getMiddleGroup() {
        return middleGroup;
    }

    public String getSubGroup() {
        return subGroup;
    }


    @Override
    public String getAddressString() {
        String address = mainGroup;
        if(middleGroup != null) {
            address += "/" + middleGroup;
        }
        if(subGroup != null) {
            address += "/" + subGroup;
        }
        return address;
    }

    @Override
    public PlcValueType getPlcValueType() {
        return PlcValueType.NULL;
    }

    @Override
    public List<ArrayInfo> getArrayInfo() {
        return PlcTag.super.getArrayInfo();
    }

    // As our fields can contain wildcards and complex matching logic,
    // do a check if a given GroupAddress is actually compatible with this field.
    public boolean matchesGroupAddress(GroupAddress groupAddress) {
        KnxNetIpTag otherAddress = KnxNetIpTag.of(groupAddress.getGroupAddress());
        // If the levels don't match the whole address can't match.
        if(otherAddress.getLevels() != getLevels()) {
            return false;
        }
        // NOTE: This case fallthrough is intentional :-)
        if(getLevels() == 3) {
            if (!WILDCARD.equals(getMiddleGroup()) && !getMiddleGroup().equals(otherAddress.getMiddleGroup())) {
                return false;
            }
        }
        if(getLevels() >= 2) {
            if (!WILDCARD.equals(getSubGroup()) && !getSubGroup().equals(otherAddress.getSubGroup())) {
                return false;
            }
        }
        return WILDCARD.equals(getMainGroup()) || getMainGroup().equals(otherAddress.getMainGroup());
    }

}
