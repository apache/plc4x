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
package org.apache.plc4x.java.bacnetip.configuration;

import java.io.File;

/**
 * What {@link BacNetIpConfiguration}, generated from bacnetip.options, keeps of the hand-written class it replaced:
 * the accessors of the EDE file and directory under their old names.
 */
public abstract class BacNetIpConfigurationBase {

    /**
     * @return ede-file-path
     */
    public abstract File getEdeFilePath();

    public abstract void setEdeFilePath(File edeFilePath);

    /**
     * @return ede-directory-path
     */
    public abstract File getEdeDirectoryPath();

    public abstract void setEdeDirectoryPath(File edeDirectoryPath);

    /**
     * @return ede-file-path
     * @deprecated the getter generated from bacnetip.options is {@link #getEdeFilePath()}
     */
    @Deprecated
    public File getEdeFile() {
        return getEdeFilePath();
    }

    /**
     * @deprecated the setter generated from bacnetip.options is {@link #setEdeFilePath(File)}
     */
    @Deprecated
    public void setEdeFile(File edeFile) {
        setEdeFilePath(edeFile);
    }

    /**
     * @return ede-directory-path
     * @deprecated the getter generated from bacnetip.options is {@link #getEdeDirectoryPath()}
     */
    @Deprecated
    public File getEdeDirectory() {
        return getEdeDirectoryPath();
    }

    /**
     * @deprecated the setter generated from bacnetip.options is {@link #setEdeDirectoryPath(File)}
     */
    @Deprecated
    public void setEdeDirectory(File edeDirectory) {
        setEdeDirectoryPath(edeDirectory);
    }
}
