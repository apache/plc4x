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

import org.apache.plc4x.java.opcua.TestCertificateGenerator;
import org.bouncycastle.asn1.x509.GeneralName;
import org.junit.jupiter.api.Test;

import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map.Entry;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertThrows;

/**
 * The certificate being judged here belongs to the server we are talking to, and it usually arrives
 * with the issuers that vouch for it. Judging the leaf on its own turns away a chain that is
 * perfectly trustworthy, asking the client-side question of a server certificate answers about the
 * wrong extended key usage, and trusting any leaf signed by the CA accepts a certificate issued for
 * another server unless the leaf names the host the client connected to.
 */
class TrustStoreCertificateVerifierTest {

    private static KeyStore storeContaining(X509Certificate... anchors) throws Exception {
        KeyStore trustStore = KeyStore.getInstance(KeyStore.getDefaultType());
        trustStore.load(null, null);
        for (int i = 0; i < anchors.length; i++) {
            trustStore.setCertificateEntry("anchor" + i, anchors[i]);
        }
        return trustStore;
    }

    @Test
    void aCertificateSignedByTheAnchorIsTrusted() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com"));

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(
            Collections.singletonList(server.getValue()), "plc.example.com"));
        assertDoesNotThrow(() -> verifier.checkCertificateTrusted(
            server.getValue(), "PLC.EXAMPLE.COM"));
    }

    /**
     * The case the leaf-only check could not answer: the anchor signed an intermediate, and the
     * intermediate signed the server. Both arrive from the server, and both are needed.
     */
    @Test
    void aChainThroughAnIntermediateIsTrustedWhenTheIssuersAreGiven() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> intermediate = TestCertificateGenerator.generateCa(
            2048, "CN=Test Intermediate", 3600, root.getKey(), root.getValue());
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, intermediate.getKey(), intermediate.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com"));

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        List<X509Certificate> chain =
            Arrays.asList(server.getValue(), intermediate.getValue());
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(chain, "plc.example.com"),
            "a three-level chain the server presented in full must validate");
    }

    @Test
    void aCertificateFromSomewhereElseIsNotTrusted() throws Exception {
        Entry<PrivateKey, X509Certificate> ourRoot =
            TestCertificateGenerator.generateCa(2048, "CN=Our Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> theirRoot =
            TestCertificateGenerator.generateCa(2048, "CN=Somebody Else", 3600, null, null);
        Entry<PrivateKey, X509Certificate> theirServer = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Their Server", 3600, theirRoot.getKey(), theirRoot.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com"));

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(ourRoot.getValue()));

        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            Collections.singletonList(theirServer.getValue()), "plc.example.com"));
    }

    @Test
    void nothingToJudgeIsNotTheSameAsTrusted() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(Collections.emptyList(), "plc.example.com"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(null, "plc.example.com"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateTrusted(null, "plc.example.com"));
    }

    @Test
    void refusesACertificateWhoseAlternativeNamesDoNotContainTheHost() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> otherHost = TestCertificateGenerator.generateSignedBy(
            2048, "CN=other.example.com", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "other.example.com"));
        Entry<PrivateKey, X509Certificate> commonNameOnly = TestCertificateGenerator.generateSignedBy(
            2048, "CN=plc.example.com", 3600, root.getKey(), root.getValue());

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(otherHost.getValue()), "plc.example.com"));
        // Common Name is not used as a fallback when no matching SAN is present.
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(commonNameOnly.getValue()), "plc.example.com"));
        // Without a host to check against, the verifier fails closed.
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(otherHost.getValue())));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(otherHost.getValue()), ""));
    }

    @Test
    void acceptsACertificateNamingTheConnectedIpAddress() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.iPAddress, "192.0.2.10"),
            new GeneralName(GeneralName.iPAddress, "2001:db8::1"));
        Entry<PrivateKey, X509Certificate> dnsOnlyIp = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "192.0.2.10"));

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "192.0.2.10"));
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "2001:db8::1"));
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "[2001:db8::1]"));
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "2001:db8::1%eth0"));
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(
            List.of(server.getValue()), "2001:0db8:0000:0000:0000:0000:0000:0001"));

        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "192.0.2.11"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "2001:db8::2"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "[not:an:ip]"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "[192.0.2.10]"));
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(server.getValue()), "192.0.02.10"));
        // An IP host matches only an iPAddress SAN, not a dNSName SAN.
        assertThrows(CertificateException.class,
            () -> verifier.checkCertificateChainTrusted(List.of(dnsOnlyIp.getValue()), "192.0.2.10"));
    }

    @Test
    void appliesHttpsWildcardRulesToDnsNames() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> wildcard = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "*.example.com"));
        Entry<PrivateKey, X509Certificate> invalidWildcards = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "*.com"),
            new GeneralName(GeneralName.dNSName, "*"),
            new GeneralName(GeneralName.dNSName, "f*.example.com"),
            new GeneralName(GeneralName.dNSName, "plc.*.example.com"),
            new GeneralName(GeneralName.dNSName, "*.*.example.com"));

        TrustStoreCertificateVerifier verifier =
            new TrustStoreCertificateVerifier(storeContaining(root.getValue()));

        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(
            List.of(wildcard.getValue()), "plc.example.com"));
        assertDoesNotThrow(() -> verifier.checkCertificateChainTrusted(
            List.of(wildcard.getValue()), "PLC.example.com."));

        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(wildcard.getValue()), "a.b.example.com"));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(wildcard.getValue()), "example.com"));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(invalidWildcards.getValue()), "example.com"));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(invalidWildcards.getValue()), "foo.example.com"));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(invalidWildcards.getValue()), "plc.sub.example.com"));
        assertThrows(CertificateException.class, () -> verifier.checkCertificateChainTrusted(
            List.of(invalidWildcards.getValue()), "a.b.example.com"));
    }
}
