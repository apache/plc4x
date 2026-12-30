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
package org.apache.plc4x.java.transport.tls;

import org.apache.plc4x.java.spi.transports.api.exceptions.TransportException;
import org.apache.plc4x.java.transport.tls.config.TlsTransportConfiguration;
import org.apache.plc4x.java.utils.auditlog.api.AuditLog;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Test;

import javax.net.ssl.ExtendedSSLSession;
import javax.net.ssl.KeyManagerFactory;
import javax.net.ssl.SNIHostName;
import javax.net.ssl.SNIServerName;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLServerSocket;
import javax.net.ssl.SSLSocket;
import java.io.InputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.KeyStore;
import java.security.SecureRandom;
import java.util.List;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The server certificate is checked against the address exactly as the operator wrote it: an IP
 * address against the IP addresses the certificate lists, a host name against its DNS names. No
 * name is looked up on the way - in particular not the reverse-DNS name of an IP address, which
 * whoever answers for that address's reverse zone gets to choose.
 * <p>
 * What the tests expect does not depend on DNS: an IP address is given as a literal, and a host
 * name together with the loopback address it stands for, as if it had been resolved. (Where the
 * reverse lookup of 127.0.0.1 answers with a name, typically "localhost", the first test is the one
 * that failed while that name was checked instead of the address.)
 */
class TlsAddressAsConfiguredTest {

    private static final String PASSWORD = "changeit";
    private static final String HOST_NAME = "plc.example.test";
    private static final byte[] LOOPBACK = {127, 0, 0, 1};

    private static Path nameKeystore;
    private static Path addressKeystore;

    private SSLServerSocket serverSocket;
    private CompletableFuture<List<SNIServerName>> requestedServerNames;

    @BeforeAll
    static void createCertificates() throws Exception {
        nameKeystore = keystore("name", "dns:" + HOST_NAME);
        addressKeystore = keystore("address", "ip:127.0.0.1");
    }

    @AfterAll
    static void removeKeystores() throws Exception {
        Files.deleteIfExists(nameKeystore);
        Files.deleteIfExists(addressKeystore);
    }

    @AfterEach
    void tearDown() throws Exception {
        if (serverSocket != null) {
            serverSocket.close();
        }
    }

    @Test
    void anIpAddressIsCheckedAgainstTheCertificatesIpAddressesWithoutSni() throws Exception {
        int port = serve(addressKeystore);

        assertDoesNotThrow(() -> new TlsTransportInstance(
            new InetSocketAddress("127.0.0.1", port), trusting(addressKeystore), AuditLog.builder().build()).close());

        assertEquals(List.of(), requestedServerNames.get(10, TimeUnit.SECONDS),
            "an IP address is not a server name, and must not be sent as one");
    }

    @Test
    void anIpAddressIsNotCheckedAgainstAnyName() throws Exception {
        int port = serve(nameKeystore);

        assertThrows(TransportException.class, () -> new TlsTransportInstance(
            new InetSocketAddress("127.0.0.1", port), trusting(nameKeystore), AuditLog.builder().build()).close(),
            "a certificate naming no IP address must not be accepted for one");
    }

    @Test
    void aHostNameIsCheckedAsWrittenAndSentAsServerName() throws Exception {
        int port = serve(nameKeystore);

        assertDoesNotThrow(() -> new TlsTransportInstance(
            new InetSocketAddress(InetAddress.getByAddress(HOST_NAME, LOOPBACK), port),
            trusting(nameKeystore), AuditLog.builder().build()).close());

        List<SNIServerName> names = requestedServerNames.get(10, TimeUnit.SECONDS);
        assertEquals(List.of(new SNIHostName(HOST_NAME)), names);
    }

    @Test
    void aHostNameIsNotCheckedAgainstTheAddressItResolvedTo() throws Exception {
        int port = serve(addressKeystore);

        TransportException thrown = assertThrows(TransportException.class, () -> new TlsTransportInstance(
            new InetSocketAddress(InetAddress.getByAddress(HOST_NAME, LOOPBACK), port),
            trusting(addressKeystore), AuditLog.builder().build()).close());
        assertTrue(thrown.getMessage().contains(HOST_NAME), thrown.getMessage());
    }

    /** Accepts one connection and records the server names the client asked for. */
    private int serve(Path keystore) throws Exception {
        KeyStore keyStore = KeyStore.getInstance("PKCS12");
        try (InputStream is = Files.newInputStream(keystore)) {
            keyStore.load(is, PASSWORD.toCharArray());
        }
        KeyManagerFactory kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm());
        kmf.init(keyStore, PASSWORD.toCharArray());
        SSLContext context = SSLContext.getInstance("TLS");
        context.init(kmf.getKeyManagers(), null, new SecureRandom());
        serverSocket = (SSLServerSocket) context.getServerSocketFactory().createServerSocket();
        serverSocket.bind(new InetSocketAddress("127.0.0.1", 0));
        serverSocket.setSoTimeout(15000);
        requestedServerNames = CompletableFuture.supplyAsync(() -> {
            try (SSLSocket accepted = (SSLSocket) serverSocket.accept()) {
                accepted.startHandshake();
                return ((ExtendedSSLSession) accepted.getSession()).getRequestedServerNames();
            } catch (Exception e) {
                throw new IllegalStateException(e);
            }
        });
        return serverSocket.getLocalPort();
    }

    /** Trusts the certificate itself, so only the address it is checked against is in question. */
    private static TlsTransportConfiguration trusting(Path keystore) {
        TlsTransportConfiguration config = new TlsTransportConfiguration();
        config.connectTimeout = 10000;
        config.readTimeout = 10000;
        config.receiveBufferSize = 8192;
        config.sendBufferSize = 8192;
        config.verifySsl = true;
        config.ignoreCommonName = false;
        config.trustStoreFile = keystore.toString();
        config.trustStorePassword = PASSWORD;
        config.trustStoreType = "PKCS12";
        return config;
    }

    private static Path keystore(String name, String subjectAlternativeName) throws Exception {
        Path keystore = Files.createTempFile("tls-" + name + "-", ".p12");
        Files.deleteIfExists(keystore);
        // The common name matches nothing either, so only the alternative name can make it pass.
        Process process = new ProcessBuilder(
            System.getProperty("java.home") + "/bin/keytool",
            "-genkeypair", "-alias", name,
            "-keyalg", "RSA", "-keysize", "2048",
            "-validity", "1",
            "-storepass", PASSWORD, "-keypass", PASSWORD,
            "-storetype", "PKCS12",
            "-keystore", keystore.toString(),
            "-dname", "CN=nowhere.invalid,O=Test,L=Test,ST=Test,C=US",
            "-ext", "san=" + subjectAlternativeName)
            .redirectErrorStream(true)
            .start();
        try (InputStream is = process.getInputStream()) {
            is.readAllBytes();
        }
        if (process.waitFor() != 0) {
            throw new IllegalStateException("keytool failed");
        }
        return keystore;
    }
}
