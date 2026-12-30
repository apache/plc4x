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

import java.io.File;

/**
 * What {@link KnxNetIpConfiguration}, generated from knxnetip.options, keeps of the hand-written class it replaced:
 * the accessors of the ETS project file under their old names.
 */
public abstract class KnxNetIpConfigurationBase {

    /**
     * @return knxproj-file-path
     */
    public abstract File getKnxprojFilePath();

    public abstract void setKnxprojFilePath(File knxprojFilePath);

    /**
     * @return knxproj-file-path
     * @deprecated the getter generated from knxnetip.options is {@link #getKnxprojFilePath()}
     */
    @Deprecated
    public File getKnxprojFile() {
        return getKnxprojFilePath();
    }

    /**
     * @deprecated the setter generated from knxnetip.options is {@link #setKnxprojFilePath(File)}
     */
    @Deprecated
    public void setKnxprojFile(File knxprojFile) {
        setKnxprojFilePath(knxprojFile);
    }
}
