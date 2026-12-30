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

import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.List;
import java.util.Map.Entry;
import org.apache.plc4x.java.opcua.TestCertificateGenerator;
import org.bouncycastle.asn1.x509.GeneralName;
import org.junit.jupiter.api.Test;

import static org.assertj.core.api.Assertions.assertThatCode;
import static org.assertj.core.api.Assertions.assertThatThrownBy;

class CompositeCertificateVerifierTest {

    @Test
    void rejectsNullOrEmptyVerifierList() {
        assertThatThrownBy(() -> new CompositeCertificateVerifier(null))
            .isInstanceOf(NullPointerException.class);
        assertThatThrownBy(() -> new CompositeCertificateVerifier(List.of()))
            .isInstanceOf(IllegalArgumentException.class);
    }

    @Test
    void requiresEveryDelegateToAcceptAcrossAllOverloads() throws Exception {
        Entry<PrivateKey, X509Certificate> ca =
            TestCertificateGenerator.generateCa(2048, "CN=CA", 3600, null, null);
        X509Certificate pinned = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Server", 3600, ca.getKey(), ca.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com")).getValue();
        X509Certificate otherSameCa = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Other", 3600, ca.getKey(), ca.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com")).getValue();

        KeyStore trustStore = KeyStore.getInstance(KeyStore.getDefaultType());
        trustStore.load(null, null);
        trustStore.setCertificateEntry("ca", ca.getValue());

        CompositeCertificateVerifier pinAndTrust = new CompositeCertificateVerifier(List.of(
            new PinnedCertificateVerifier(pinned),
            new TrustStoreCertificateVerifier(trustStore)));

        assertThatCode(() -> pinAndTrust.checkCertificateTrusted(pinned, "plc.example.com"))
            .doesNotThrowAnyException();
        assertThatCode(() -> pinAndTrust.checkCertificateChainTrusted(List.of(pinned), "plc.example.com"))
            .doesNotThrowAnyException();

        assertThatThrownBy(() -> pinAndTrust.checkCertificateTrusted(otherSameCa, "plc.example.com"))
            .isInstanceOf(CertificateException.class);
        assertThatThrownBy(() -> pinAndTrust.checkCertificateChainTrusted(List.of(otherSameCa), "plc.example.com"))
            .isInstanceOf(CertificateException.class);
        assertThatThrownBy(() -> pinAndTrust.checkCertificateTrusted(pinned, "other.example.com"))
            .isInstanceOf(CertificateException.class);
        assertThatThrownBy(() -> pinAndTrust.checkCertificateChainTrusted(List.of(pinned), "other.example.com"))
            .isInstanceOf(CertificateException.class);
        assertThatThrownBy(() -> pinAndTrust.checkCertificateTrusted(pinned))
            .isInstanceOf(CertificateException.class);
        assertThatThrownBy(() -> pinAndTrust.checkCertificateChainTrusted(List.of(pinned)))
            .isInstanceOf(CertificateException.class);

        CompositeCertificateVerifier pinAndPermissive = new CompositeCertificateVerifier(List.of(
            new PinnedCertificateVerifier(pinned),
            new PermissiveCertificateVerifier()));
        assertThatCode(() -> pinAndPermissive.checkCertificateTrusted(pinned))
            .doesNotThrowAnyException();
        assertThatCode(() -> pinAndPermissive.checkCertificateChainTrusted(List.of(pinned)))
            .doesNotThrowAnyException();
    }

}
