/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package org.apache.plc4x.java.opcua.security;

import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.List;

public interface CertificateVerifier {

    void checkCertificateTrusted(X509Certificate certificate) throws CertificateException;

    /**
     * Checks a single server certificate for a connection to {@code host}.
     *
     * <p>The default delegates to {@link #checkCertificateTrusted(X509Certificate)}, which is right
     * for verifiers that do not check the host name (a pinned certificate, a permissive verifier,
     * or a rejecting verifier).</p>
     */
    default void checkCertificateTrusted(X509Certificate certificate, String host) throws CertificateException {
        checkCertificateTrusted(certificate);
    }

    /**
     * Checks a certificate together with the issuers the server sent alongside it.
     *
     * <p>A server certificate is often not signed by an anchor directly but through intermediates,
     * and those intermediates arrive in the same blob. Judging the leaf alone rejects a chain that
     * is perfectly trustworthy, which is the kind of failure that gets verification switched off.</p>
     *
     * <p>The default judges the leaf, which is all a verifier that pins one certificate can do
     * anyway.</p>
     */
    default void checkCertificateChainTrusted(List<X509Certificate> chain) throws CertificateException {
        if (chain == null || chain.isEmpty()) {
            throw new CertificateException("No certificate to check");
        }
        checkCertificateTrusted(chain.get(0));
    }

    /**
     * Checks a certificate chain together with the host the client connected to.
     */
    default void checkCertificateChainTrusted(List<X509Certificate> chain, String host) throws CertificateException {
        if (chain == null || chain.isEmpty()) {
            throw new CertificateException("No certificate to check");
        }
        checkCertificateTrusted(chain.get(0), host);
    }

}
