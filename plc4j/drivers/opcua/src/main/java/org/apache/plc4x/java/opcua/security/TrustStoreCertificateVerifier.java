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

import java.net.IDN;
import java.net.InetAddress;
import java.net.UnknownHostException;
import java.security.GeneralSecurityException;
import java.security.KeyStore;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.Arrays;
import java.util.Collection;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import javax.net.ssl.TrustManager;
import javax.net.ssl.TrustManagerFactory;
import javax.net.ssl.X509TrustManager;

public class TrustStoreCertificateVerifier implements CertificateVerifier {

    private static final int ALT_NAME_DNS = 2;
    private static final int ALT_NAME_IP = 7;

    private X509TrustManager trustManager;

    public TrustStoreCertificateVerifier(KeyStore trustStore) throws GeneralSecurityException {
        TrustManagerFactory trustManagerFactory = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        trustManagerFactory.init(trustStore);
        TrustManager[] managers = trustManagerFactory.getTrustManagers();
        for (TrustManager manager : managers) {
            if (manager instanceof X509TrustManager) {
                trustManager = (X509TrustManager) manager;
                break;
            }
        }

        if (trustManager == null) {
            throw new IllegalStateException("Could not initialize trust manager, underlying trust provider not found");
        }
    }

    @Override
    public void checkCertificateTrusted(X509Certificate certificate) throws CertificateException {
        checkCertificateTrusted(certificate, null);
    }

    @Override
    public void checkCertificateTrusted(X509Certificate certificate, String host) throws CertificateException {
        if (certificate == null) {
            throw new CertificateException("No certificate to check");
        }
        checkCertificateChainTrusted(Collections.singletonList(certificate), host);
    }

    @Override
    public void checkCertificateChainTrusted(List<X509Certificate> chain) throws CertificateException {
        checkCertificateChainTrusted(chain, null);
    }

    @Override
    public void checkCertificateChainTrusted(List<X509Certificate> chain, String host) throws CertificateException {
        if (chain == null || chain.isEmpty() || chain.get(0) == null) {
            throw new CertificateException("No certificate to check");
        }
        // checkServerTrusted, not checkClientTrusted: this certificate belongs to the server we
        // are talking to. The two differ in which extended key usage they accept, so asking the
        // client question of a server certificate accepts one marked for client authentication
        // only - and turns away one correctly marked for a server.
        trustManager.checkServerTrusted(chain.toArray(new X509Certificate[0]), "RSA");
        // Chain validation confirms the issuer, validity period and server EKU, not which server
        // the leaf certificate was issued for. Compare the connected host directly against the
        // leaf's subject alternative names (without falling back to the subject common name, as
        // the JDK's HTTPS HostnameChecker still does when no dNSName SAN is present).
        checkHostMatches(chain.get(0), host);
    }

    private static void checkHostMatches(X509Certificate certificate, String host) throws CertificateException {
        if (host == null || host.isBlank()) {
            throw new CertificateException("No host name to verify the server certificate against");
        }
        Collection<List<?>> alternativeNames = certificate.getSubjectAlternativeNames();
        if (alternativeNames == null || alternativeNames.isEmpty()) {
            throw new CertificateException(
                "Server certificate has no subject alternative names matching host '" + host + "'");
        }
        byte[] hostIp = parseIpAddress(host);
        if (hostIp != null) {
            for (List<?> entry : alternativeNames) {
                if (entry.size() >= 2 && Integer.valueOf(ALT_NAME_IP).equals(entry.get(0))
                    && entry.get(1) instanceof String sanIp) {
                    byte[] sanBytes = parseIpAddress(sanIp);
                    if (sanBytes != null && Arrays.equals(hostIp, sanBytes)) {
                        return;
                    }
                }
            }
            throw new CertificateException(
                "Server certificate does not name IP address '" + host + "' in its subject alternative names");
        }
        if (host.indexOf(':') >= 0 || host.indexOf('[') >= 0 || host.indexOf(']') >= 0) {
            throw new CertificateException("Host '" + host + "' is not a valid IP address or DNS name");
        }
        String normalizedHost = normalizeDnsName(host);
        if (normalizedHost == null || normalizedHost.indexOf('*') >= 0) {
            throw new CertificateException("Host '" + host + "' is not a valid DNS name");
        }
        for (List<?> entry : alternativeNames) {
            if (entry.size() >= 2 && Integer.valueOf(ALT_NAME_DNS).equals(entry.get(0))
                && entry.get(1) instanceof String sanDns) {
                if (matchesDnsPattern(normalizedHost, sanDns)) {
                    return;
                }
            }
        }
        throw new CertificateException(
            "Server certificate does not name host '" + host + "' in its subject alternative names");
    }

    private static boolean matchesDnsPattern(String normalizedHost, String rawPattern) {
        String pattern = normalizeDnsName(rawPattern);
        if (pattern == null) {
            return false;
        }
        int wildcard = pattern.indexOf('*');
        if (wildcard < 0) {
            return normalizedHost.equals(pattern);
        }
        // HTTPS wildcard rules (RFC 6125 / RFC 9525): '*' is accepted only as the entire left-most
        // label, with at least two labels following it (refusing '*.com'), and matches a single
        // non-empty label (so '*.example.com' matches 'plc.example.com', not 'a.b.example.com' or
        // 'example.com').
        if (wildcard != 0 || !pattern.startsWith("*.") || pattern.indexOf('*', 1) >= 0) {
            return false;
        }
        String suffix = pattern.substring(1); // ".example.com"
        if (suffix.indexOf('.', 1) < 0) {
            return false;
        }
        int firstDot = normalizedHost.indexOf('.');
        if (firstDot <= 0) {
            return false;
        }
        return normalizedHost.substring(firstDot).equals(suffix);
    }

    private static String normalizeDnsName(String name) {
        if (name == null || name.isEmpty()) {
            return null;
        }
        for (int i = 0; i < name.length(); i++) {
            if (Character.isWhitespace(name.charAt(i))) {
                return null;
            }
        }
        String trimmed = name.length() > 1 && name.endsWith(".")
            ? name.substring(0, name.length() - 1) : name;
        String ascii;
        try {
            ascii = IDN.toASCII(trimmed);
        } catch (IllegalArgumentException e) {
            return null;
        }
        String lower = ascii.toLowerCase(Locale.ROOT);
        if (lower.isEmpty() || lower.startsWith(".") || lower.endsWith(".") || lower.contains("..")) {
            return null;
        }
        return lower;
    }

    /**
     * Parses an IPv4 or IPv6 literal into its raw address bytes without performing any DNS lookup.
     * Returns {@code null} if {@code value} is not a valid IP address literal.
     */
    private static byte[] parseIpAddress(String value) {
        if (value == null || value.isEmpty()) {
            return null;
        }
        boolean bracketed = value.startsWith("[") && value.endsWith("]");
        String candidate = bracketed ? value.substring(1, value.length() - 1) : value;
        if (candidate.isEmpty()) {
            return null;
        }
        if (candidate.indexOf(':') >= 0) {
            int zone = candidate.indexOf('%');
            String withoutZone = zone >= 0 ? candidate.substring(0, zone) : candidate;
            if (withoutZone.isEmpty() || withoutZone.indexOf(':') < 0) {
                return null;
            }
            try {
                // Enclosing in brackets forces InetAddress to parse an IPv6 literal only, never DNS.
                return InetAddress.getByName("[" + withoutZone + "]").getAddress();
            } catch (UnknownHostException e) {
                return null;
            }
        }
        if (bracketed) {
            return null;
        }
        return parseIpv4Address(candidate);
    }

    private static byte[] parseIpv4Address(String candidate) {
        byte[] octets = new byte[4];
        int octetIndex = 0;
        int value = 0;
        int digits = 0;
        for (int i = 0; i < candidate.length(); i++) {
            char c = candidate.charAt(i);
            if (c == '.') {
                if (digits == 0 || octetIndex == 3) {
                    return null;
                }
                octets[octetIndex++] = (byte) value;
                value = 0;
                digits = 0;
            } else if (c >= '0' && c <= '9') {
                if (digits > 0 && value == 0) {
                    return null;
                }
                value = value * 10 + (c - '0');
                if (value > 255) {
                    return null;
                }
                digits++;
            } else {
                return null;
            }
        }
        if (digits == 0 || octetIndex != 3) {
            return null;
        }
        octets[3] = (byte) value;
        return octets;
    }

}
