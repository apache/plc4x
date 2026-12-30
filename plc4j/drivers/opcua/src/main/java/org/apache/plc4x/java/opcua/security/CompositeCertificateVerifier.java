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

package org.apache.plc4x.java.opcua.security;

import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.List;
import java.util.Objects;

/**
 * Certificate verifier that requires every delegate verifier to accept the server certificate.
 * Used when both {@code server-certificate-file} and {@code tls.trust-store} are configured so
 * the pinned certificate and the trust-store chain and host checks are both enforced.
 */
public class CompositeCertificateVerifier implements CertificateVerifier {

    private final List<CertificateVerifier> verifiers;

    public CompositeCertificateVerifier(List<CertificateVerifier> verifiers) {
        Objects.requireNonNull(verifiers, "verifiers must not be null");
        if (verifiers.isEmpty()) {
            throw new IllegalArgumentException("verifiers must not be empty");
        }
        this.verifiers = List.copyOf(verifiers);
    }

    @Override
    public void checkCertificateTrusted(X509Certificate certificate) throws CertificateException {
        for (CertificateVerifier verifier : verifiers) {
            verifier.checkCertificateTrusted(certificate);
        }
    }

    @Override
    public void checkCertificateTrusted(X509Certificate certificate, String host) throws CertificateException {
        for (CertificateVerifier verifier : verifiers) {
            verifier.checkCertificateTrusted(certificate, host);
        }
    }

    @Override
    public void checkCertificateChainTrusted(List<X509Certificate> chain) throws CertificateException {
        for (CertificateVerifier verifier : verifiers) {
            verifier.checkCertificateChainTrusted(chain);
        }
    }

    @Override
    public void checkCertificateChainTrusted(List<X509Certificate> chain, String host) throws CertificateException {
        for (CertificateVerifier verifier : verifiers) {
            verifier.checkCertificateChainTrusted(chain, host);
        }
    }

}
