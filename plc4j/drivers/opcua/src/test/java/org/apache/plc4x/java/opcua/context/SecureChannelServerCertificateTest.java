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
package org.apache.plc4x.java.opcua.context;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.doAnswer;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.cert.Certificate;
import java.security.cert.X509Certificate;
import java.util.List;
import java.util.Map.Entry;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.atomic.AtomicReference;
import javax.crypto.Cipher;
import org.apache.plc4x.java.api.authentication.PlcAuthentication;
import org.apache.plc4x.java.api.authentication.PlcCertificateAuthentication;
import org.apache.plc4x.java.api.authentication.PlcUsernamePasswordAuthentication;
import org.apache.plc4x.java.api.exceptions.PlcRuntimeException;
import org.apache.plc4x.java.opcua.TestCertificateGenerator;
import org.apache.plc4x.java.opcua.config.OpcuaConfiguration;
import org.apache.plc4x.java.opcua.readwrite.ActivateSessionRequest;
import org.apache.plc4x.java.opcua.readwrite.ActivateSessionResponse;
import org.apache.plc4x.java.opcua.readwrite.AnonymousIdentityToken;
import org.apache.plc4x.java.opcua.readwrite.ApplicationDescription;
import org.apache.plc4x.java.opcua.readwrite.BinaryExtensionObjectWithMask;
import org.apache.plc4x.java.opcua.readwrite.CreateSessionResponse;
import org.apache.plc4x.java.opcua.readwrite.BinaryPayload;
import org.apache.plc4x.java.opcua.readwrite.ChunkType;
import org.apache.plc4x.java.opcua.readwrite.EndpointDescription;
import org.apache.plc4x.java.opcua.readwrite.GetEndpointsRequest;
import org.apache.plc4x.java.opcua.readwrite.GetEndpointsResponse;
import org.apache.plc4x.java.opcua.readwrite.OpcuaOpenResponse;
import org.apache.plc4x.java.opcua.readwrite.OpenChannelMessageResponse;
import org.apache.plc4x.java.opcua.readwrite.SequenceHeader;
import org.apache.plc4x.java.opcua.readwrite.MessageSecurityMode;
import org.apache.plc4x.java.opcua.readwrite.NodeId;
import org.apache.plc4x.java.opcua.readwrite.NodeIdTwoByte;
import org.apache.plc4x.java.opcua.readwrite.PascalByteString;
import org.apache.plc4x.java.opcua.readwrite.PascalString;
import org.apache.plc4x.java.opcua.readwrite.RequestHeader;
import org.apache.plc4x.java.opcua.readwrite.UserNameIdentityToken;
import org.apache.plc4x.java.opcua.readwrite.UserTokenPolicy;
import org.apache.plc4x.java.opcua.readwrite.UserTokenType;
import org.apache.plc4x.java.opcua.security.CertificateVerifier;
import org.apache.plc4x.java.opcua.security.PinnedCertificateVerifier;
import org.apache.plc4x.java.opcua.security.RejectingCertificateVerifier;
import org.apache.plc4x.java.opcua.security.SecurityPolicy;
import org.apache.plc4x.java.opcua.security.TrustStoreCertificateVerifier;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
import org.bouncycastle.asn1.x509.GeneralName;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.mockito.Mockito;

/**
 * The server certificate of the CreateSession response, and the session activation that follows
 * it (GH-2830). A server whose only endpoint has the security policy None may send no certificate
 * at all; that is fine as long as nothing on the way needs one, and a clear refusal where
 * something does.
 */
class SecureChannelServerCertificateTest {

    private static final char[] PASSWORD = "changeit".toCharArray();
    private static final PascalString NULL_STRING = new PascalString(null);
    /** What the parser produces for a certificate the server left out: length -1, no bytes. */
    private static final PascalByteString NO_CERTIFICATE = new PascalByteString(-1, new byte[0]);
    private static final byte[] SERVER_NONCE = "server-nonce-0123456789abcdef0123".getBytes();

    private Conversation conversation;
    private OpcuaDriverContext driverContext;
    private OpcuaConfiguration configuration;
    private final AtomicReference<X509Certificate> remoteCertificate = new AtomicReference<>();

    @BeforeEach
    void setUp() throws Exception {
        conversation = Mockito.mock(Conversation.class);
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.NONE);
        // The certificate the channel adopts is what the token code later reads back.
        doAnswer(invocation -> {
            remoteCertificate.set(invocation.getArgument(0));
            return null;
        }).when(conversation).setRemoteCertificate(any());
        when(conversation.getRemoteCertificate()).thenAnswer(invocation -> remoteCertificate.get());
        when(conversation.getRemoteNonce()).thenReturn(SERVER_NONCE);
        when(conversation.createRequestHeader()).thenReturn(new RequestHeader(
            new NodeId(new NodeIdTwoByte((short) 0)), 0L, 0L, 0L, NULL_STRING, 0L, null));
        // The real encryption and signing code, so a missing certificate meets what it would meet.
        when(conversation.encryptPassword(any(), any())).thenAnswer(invocation ->
            new EncryptionHandler(conversation, null)
                .encryptPassword(invocation.getArgument(0), invocation.getArgument(1)));
        when(conversation.createUserTokenSignature(any(), any())).thenAnswer(invocation ->
            new EncryptionHandler(conversation, invocation.getArgument(0))
                .createUserTokenSignature(invocation.getArgument(0), invocation.getArgument(1)));
        when(conversation.submit(any(ActivateSessionRequest.class), eq(ActivateSessionResponse.class)))
            .thenReturn(CompletableFuture.completedFuture(
                new ActivateSessionResponse(null, new PascalByteString(0, new byte[0]), List.of(), List.of())));

        driverContext = Mockito.mock(OpcuaDriverContext.class);
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://localhost:4840");
        when(driverContext.getHost()).thenReturn("localhost");
        when(driverContext.getPort()).thenReturn("4840");
        when(driverContext.getTransportEndpoint()).thenReturn("");
        configuration = new ConfigurationFactory()
            .createConfiguration(OpcuaConfiguration.class, "security-policy=NONE");
    }

    /**
     * The reported case: security-policy=NONE against a server that sends no certificate, logging
     * in anonymously. Nothing needs the certificate, so the session is activated.
     */
    @Test
    void activatesAnAnonymousSessionWithoutAServerCertificateOnAnUnprotectedChannel() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
            tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE)));

        ActivateSessionRequest request = sentActivateSessionRequest();
        assertInstanceOf(AnonymousIdentityToken.class,
            ((BinaryExtensionObjectWithMask) request.getUserIdentityToken()).getBody());
        assertNull(remoteCertificate.get(), "there is no server certificate to adopt");
    }

    /**
     * A password under a token policy of None travels as it is whatever the certificate, so its
     * absence changes nothing - provided the operator allowed that at all.
     */
    @Test
    void sendsAnUnprotectedPasswordWithoutAServerCertificateWhenExplicitlyAllowed() {
        configuration.setAllowInsecureCredentials(true);
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.NONE)));

        assertInstanceOf(UserNameIdentityToken.class,
            ((BinaryExtensionObjectWithMask) sentActivateSessionRequest().getUserIdentityToken()).getBody());
    }

    @Test
    void stillRefusesAnUnprotectedPasswordWithoutAServerCertificateUnlessAllowed() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.NONE))));

        assertTrue(thrown.getMessage().contains("allow-insecure-credentials"), thrown.getMessage());
        assertNothingSent();
    }

    /**
     * An endpoint offering a username token policy that encrypts and one that does not: without a
     * server certificate only the one that does not can be used, and with
     * allow-insecure-credentials it is. Preferring the encrypting one made the login fail for want
     * of a certificate, although the operator had allowed the other.
     */
    @Test
    void choosesTheUnencryptedTokenPolicyWithoutAServerCertificateWhenExplicitlyAllowed() {
        configuration.setAllowInsecureCredentials(true);
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.NONE)));

        UserNameIdentityToken token = sentUsernameToken();
        assertEquals("secret", new String(token.getPassword().getStringValue(), StandardCharsets.UTF_8));
        assertNull(token.getEncryptionAlgorithm().getStringValue());
    }

    /** Without the opt-in, the password is not sent either way. */
    @Test
    void stillRefusesBothTokenPoliciesWithoutAServerCertificateUnlessAllowed() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256),
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.NONE))));

        assertNothingSent();
    }

    /** With a certificate, the token policy that encrypts is still preferred. */
    @Test
    void stillPrefersTheEncryptingTokenPolicyWhenTheServerSendsACertificate() throws Exception {
        configuration.setAllowInsecureCredentials(true);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generate(2048, "CN=server", 3600);
        when(driverContext.getCertificateVerifier()).thenReturn(new PinnedCertificateVerifier(server.getValue()));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server.getValue()),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.NONE),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));

        assertEquals("secret", decryptedPassword(sentUsernameToken(), server.getKey()));
    }

    /**
     * A token policy that encrypts the password needs the server's key even on an unprotected
     * channel. Without a certificate the password is not sent at all - neither in the clear nor
     * "encrypted" to nothing.
     */
    @Test
    void refusesToSendAPasswordItCannotEncryptForWantOfAServerCertificate() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256))));

        assertTrue(thrown.getMessage().contains("no certificate to encrypt it to"), thrown.getMessage());
        assertNothingSent();
    }

    /**
     * The user token signature of an X509IdentityToken covers the server certificate (OPC UA Part
     * 4, 5.6.3). Without one, signing just the nonce would be a different proof than the one the
     * server checks, so the driver refuses instead.
     */
    @Test
    void refusesACertificateTokenWithoutAServerCertificateToSignOver() throws Exception {
        Entry<PrivateKey, X509Certificate> user = TestCertificateGenerator.generate(2048, "CN=operator", 3600);
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            certificateAuthentication(user));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
                tokenPolicy(UserTokenType.userTokenTypeCertificate, SecurityPolicy.Basic256Sha256))));

        assertTrue(thrown.getMessage().contains("no certificate to sign it over"), thrown.getMessage());
        assertNothingSent();
    }

    /**
     * Only an unprotected channel may go without: a protected one is authenticated by exactly this
     * certificate.
     */
    @Test
    void stillRequiresTheServerCertificateOnAProtectedChannel() throws Exception {
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.Basic256Sha256);
        CertificateKeyPair keyPair = Mockito.mock(CertificateKeyPair.class);
        when(keyPair.getEncodedCertificateChain()).thenReturn(new byte[]{1, 2, 3});
        when(driverContext.getCertificateKeyPair()).thenReturn(keyPair);
        when(driverContext.getThumbprint()).thenReturn(new PascalByteString(0, new byte[0]));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(NO_CERTIFICATE,
                tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE))));

        assertEquals("The peer sent no certificate where one was required", thrown.getMessage());
        assertNothingSent();
    }

    /**
     * A certificate the server does send is still adopted on an unprotected channel, since a user
     * token may be encrypted to it.
     */
    @Test
    void stillAdoptsACertificateTheServerSendsOnAnUnprotectedChannel() throws Exception {
        X509Certificate server = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.onConnectActivateSessionRequest(createSessionResponse(
            new PascalByteString(server.getEncoded().length, server.getEncoded()),
            tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE)));

        assertArrayEquals(server.getEncoded(), remoteCertificate.get().getEncoded());
    }

    /**
     * Bytes that are there but are no certificate are still an error, policy None or not.
     */
    @Test
    void stillRejectsAnUnreadableServerCertificateOnAnUnprotectedChannel() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(
                new PascalByteString(3, new byte[]{1, 2, 3}),
                tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE))));
        assertNothingSent();
    }

    /**
     * On an unprotected channel the certificate of the CreateSession response is unauthenticated:
     * anything on the path can replace it with its own. A password encrypted to a certificate
     * nobody vouched for would be readable by whoever holds its key, so it is not sent.
     */
    @Test
    void refusesToEncryptAPasswordToACertificateWithoutTrustAnchorOnAnUnprotectedChannel() throws Exception {
        when(driverContext.getCertificateVerifier()).thenReturn(new RejectingCertificateVerifier());
        X509Certificate server = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server),
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256))));

        assertTrue(thrown.getMessage().contains("not trusted"), thrown.getMessage());
        assertTrue(thrown.getMessage().contains("allow-insecure-credentials"), thrown.getMessage());
        verify(conversation, never()).encryptPassword(any(), any());
        assertNothingSent();
    }

    /** The same with a trust anchor that names a different certificate: the substituted one. */
    @Test
    void refusesToEncryptAPasswordToACertificateOtherThanTheTrustedOne() throws Exception {
        X509Certificate trusted = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        X509Certificate substitute = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        when(driverContext.getCertificateVerifier()).thenReturn(new PinnedCertificateVerifier(trusted));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(encoded(substitute),
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256))));

        verify(conversation, never()).encryptPassword(any(), any());
        assertNothingSent();
    }

    /** A certificate that passes the trust check gets the password, encrypted to its key. */
    @Test
    void encryptsThePasswordToATrustedCertificateOnAnUnprotectedChannel() throws Exception {
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generate(2048, "CN=server", 3600);
        when(driverContext.getCertificateVerifier()).thenReturn(new PinnedCertificateVerifier(server.getValue()));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server.getValue()),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));

        assertEquals("secret", decryptedPassword(sentUsernameToken(), server.getKey()));
    }

    /**
     * allow-insecure-credentials already lets a password travel with no protection at all; sent
     * encrypted to a certificate that is not trusted, it is no worse off, so the opt-in covers it.
     */
    @Test
    void encryptsThePasswordToAnUntrustedCertificateWhenInsecureCredentialsAreAllowed() throws Exception {
        configuration.setAllowInsecureCredentials(true);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generate(2048, "CN=server", 3600);
        when(driverContext.getCertificateVerifier()).thenReturn(new RejectingCertificateVerifier());
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server.getValue()),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));

        assertEquals("secret", decryptedPassword(sentUsernameToken(), server.getKey()));
    }

    /** The user token signature covers the server certificate; an unchecked one is refused too. */
    @Test
    void refusesToSignACertificateTokenOverAnUntrustedCertificateOnAnUnprotectedChannel() throws Exception {
        when(driverContext.getCertificateVerifier()).thenReturn(new RejectingCertificateVerifier());
        X509Certificate server = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        Entry<PrivateKey, X509Certificate> user = TestCertificateGenerator.generate(2048, "CN=operator", 3600);
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            certificateAuthentication(user));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server),
                tokenPolicy(UserTokenType.userTokenTypeCertificate, SecurityPolicy.Basic256Sha256))));

        assertTrue(thrown.getMessage().contains("not trusted"), thrown.getMessage());
        verify(conversation, never()).createUserTokenSignature(any(), any());
        assertNothingSent();
    }

    /** Anonymous access uses no certificate, so none is checked, trust anchor or not. */
    @Test
    void anonymousAccessChecksNoCertificateOnAnUnprotectedChannel() throws Exception {
        CertificateVerifier verifier = Mockito.mock(CertificateVerifier.class);
        when(driverContext.getCertificateVerifier()).thenReturn(verifier);
        X509Certificate server = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server),
            tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.Basic256Sha256)));

        assertInstanceOf(AnonymousIdentityToken.class,
            ((BinaryExtensionObjectWithMask) sentActivateSessionRequest().getUserIdentityToken()).getBody());
        Mockito.verifyNoInteractions(verifier);
    }

    /** A protected channel checks the certificate once, before adopting it, as it did before. */
    @Test
    void aProtectedChannelChecksTheCertificateOnceAsBefore() throws Exception {
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.Basic256Sha256);
        CertificateKeyPair keyPair = Mockito.mock(CertificateKeyPair.class);
        when(keyPair.getEncodedCertificateChain()).thenReturn(new byte[]{1, 2, 3});
        when(driverContext.getCertificateKeyPair()).thenReturn(keyPair);
        when(driverContext.getThumbprint()).thenReturn(new PascalByteString(0, new byte[0]));
        CertificateVerifier verifier = Mockito.mock(CertificateVerifier.class);
        when(driverContext.getCertificateVerifier()).thenReturn(verifier);
        X509Certificate server = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        // The channel was opened to this certificate, as it is to server-certificate-file.
        remoteCertificate.set(server);
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(server),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));

        verify(verifier, Mockito.times(1)).checkCertificateChainTrusted(List.of(server), "localhost");
        sentActivateSessionRequest();
    }

    /**
     * On a protected channel the session belongs to the server the channel was opened to: the
     * CreateSession response has to carry that same certificate (OPC UA Part 4, CreateSession). A
     * different one - even one the trust store would accept - is refused before it replaces what a
     * password is encrypted to.
     */
    @Test
    void refusesASessionCertificateOtherThanTheChannelsOnAProtectedChannel() throws Exception {
        X509Certificate channelCertificate = protectedChannelTo();
        CertificateVerifier verifier = Mockito.mock(CertificateVerifier.class);
        when(driverContext.getCertificateVerifier()).thenReturn(verifier);
        X509Certificate other = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(encoded(other),
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256))));

        assertTrue(thrown.getMessage().contains("not the one the secure channel was opened to"), thrown.getMessage());
        assertEquals(channelCertificate, remoteCertificate.get(), "the channel keeps its certificate");
        verify(conversation, never()).encryptPassword(any(), any());
        assertNothingSent();
    }

    /** The endpoint the session is for may not name a certificate other than the channel's. */
    @Test
    void refusesAnEndpointNamingAnotherCertificateOnAProtectedChannel() throws Exception {
        X509Certificate channelCertificate = protectedChannelTo();
        when(driverContext.getCertificateVerifier()).thenReturn(Mockito.mock(CertificateVerifier.class));
        X509Certificate other = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.onConnectActivateSessionRequest(createSessionResponse(encoded(channelCertificate), encoded(other),
                tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE))));

        assertTrue(thrown.getMessage().contains("the endpoint opc.tcp://localhost:4840"), thrown.getMessage());
        assertNothingSent();
    }

    /** An endpoint that names no certificate says nothing either way. */
    @Test
    void acceptsAnEndpointNamingNoCertificateOnAProtectedChannel() throws Exception {
        X509Certificate channelCertificate = protectedChannelTo();
        when(driverContext.getCertificateVerifier()).thenReturn(Mockito.mock(CertificateVerifier.class));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.onConnectActivateSessionRequest(createSessionResponse(encoded(channelCertificate), NO_CERTIFICATE,
            tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE)));

        sentActivateSessionRequest();
    }

    /** The OpenSecureChannel response names the certificate it was signed with: the channel's. */
    @Test
    void acceptsAnOpenResponseFromTheChannelsCertificate() throws Exception {
        X509Certificate channelCertificate = protectedChannelTo();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.checkOpenResponseCertificate(openResponse(encoded(channelCertificate)));
    }

    @Test
    void refusesAnOpenResponseFromAnotherCertificateOnAProtectedChannel() throws Exception {
        protectedChannelTo();
        X509Certificate other = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        PlcRuntimeException thrown = assertThrows(PlcRuntimeException.class, () ->
            channel.checkOpenResponseCertificate(openResponse(encoded(other))));

        assertTrue(thrown.getMessage().contains("open-secure-channel response"), thrown.getMessage());
    }

    @Test
    void refusesAnOpenResponseWithoutCertificateOnAProtectedChannel() throws Exception {
        protectedChannelTo();
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        assertThrows(PlcRuntimeException.class, () -> channel.checkOpenResponseCertificate(openResponse(NO_CERTIFICATE)));
    }

    /** An unprotected channel has no certificate to compare with, and its response carries none. */
    @Test
    void checksNoOpenResponseCertificateOnAnUnprotectedChannel() {
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        channel.checkOpenResponseCertificate(openResponse(NO_CERTIFICATE));
    }

    /**
     * Discovery on a protected channel (server-certificate-file set) picks an endpoint; one naming
     * a certificate other than the channel's is refused there already.
     */
    @Test
    void discoveryRefusesAnEndpointNamingAnotherCertificateOnAProtectedChannel() throws Exception {
        protectedChannelTo();
        X509Certificate other = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        when(conversation.submit(any(GetEndpointsRequest.class), eq(GetEndpointsResponse.class)))
            .thenReturn(CompletableFuture.completedFuture(new GetEndpointsResponse(null,
                createSessionResponse(encoded(other), tokenPolicy(UserTokenType.userTokenTypeAnonymous,
                    SecurityPolicy.NONE)).getServerEndpoints())));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        CompletionException thrown = assertThrows(CompletionException.class,
            () -> channel.onDiscoverGetEndpointsRequest().join());

        assertInstanceOf(PlcRuntimeException.class, thrown.getCause());
        assertTrue(thrown.getCause().getMessage().contains("not the one the secure channel was opened to"),
            thrown.getCause().getMessage());
    }

    @Test
    void discoveryAcceptsTheEndpointOfTheChannelsCertificate() throws Exception {
        X509Certificate channelCertificate = protectedChannelTo();
        when(conversation.submit(any(GetEndpointsRequest.class), eq(GetEndpointsResponse.class)))
            .thenReturn(CompletableFuture.completedFuture(new GetEndpointsResponse(null,
                createSessionResponse(encoded(channelCertificate), tokenPolicy(UserTokenType.userTokenTypeAnonymous,
                    SecurityPolicy.NONE)).getServerEndpoints())));
        SecureChannel channel = new SecureChannel(conversation, driverContext, configuration, null);

        assertEquals("opc.tcp://localhost:4840",
            channel.onDiscoverGetEndpointsRequest().join().getEndpointUrl().getStringValue());
    }

    /** Host name and application URI: compared, and only logged (see warnAboutCertificateIdentity). */
    @Test
    void findsNoIdentityMismatchForACertificateNamingTheHostAndTheApplicationUri() {
        X509Certificate certificate = TestCertificateGenerator.generateWithAlternativeNames(2048, "CN=server", 3600,
            new GeneralName(GeneralName.dNSName, "PLC.example"),
            new GeneralName(GeneralName.iPAddress, "10.0.0.5"),
            new GeneralName(GeneralName.uniformResourceIdentifier, "urn:example:server")).getValue();

        assertEquals(List.of(), SecureChannel.certificateIdentityMismatches(certificate,
            List.of("plc.example"), "urn:example:server"));
        assertEquals(List.of(), SecureChannel.certificateIdentityMismatches(certificate,
            List.of("10.0.0.5"), null));
        assertEquals(List.of(), SecureChannel.certificateIdentityMismatches(certificate,
            List.of("other.example", "plc.example"), ""));
    }

    @Test
    void namesTheHostAndTheApplicationUriACertificateDoesNotName() {
        X509Certificate certificate = TestCertificateGenerator.generateWithAlternativeNames(2048, "CN=server", 3600,
            new GeneralName(GeneralName.dNSName, "plc.example"),
            new GeneralName(GeneralName.uniformResourceIdentifier, "urn:example:server")).getValue();

        List<String> mismatches = SecureChannel.certificateIdentityMismatches(certificate,
            List.of("10.0.0.5"), "urn:example:other");

        assertEquals(2, mismatches.size(), mismatches.toString());
        assertTrue(mismatches.get(0).contains("10.0.0.5"), mismatches.get(0));
        assertTrue(mismatches.get(1).contains("urn:example:other"), mismatches.get(1));
    }

    @Test
    void findsAHostMismatchForACertificateWithoutAlternativeNames() throws Exception {
        X509Certificate certificate = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();

        assertEquals(2, SecureChannel.certificateIdentityMismatches(certificate, List.of("localhost"),
            "urn:example:server").size());
    }

    /**
     * With tls.trust-store, the host checked against the server certificate is the one from the
     * connection string, not a host advertised in a server-supplied endpoint description.
     */
    @Test
    void trustStoreChecksConnectionStringHostAndNotServerSuppliedEndpointHost() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generateSignedBy(
            2048, "CN=advertised.example.com", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "advertised.example.com"));

        when(driverContext.getHost()).thenReturn("10.0.0.5");
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://10.0.0.5:4840");
        when(driverContext.getCertificateVerifier()).thenReturn(trustStoreVerifier(root.getValue()));

        // Protected channel: even when endpoint-host matches the server-supplied endpoint URL,
        // the certificate is checked against the connected host (10.0.0.5).
        OpcuaConfiguration protectedConfig = new ConfigurationFactory().createConfiguration(
            OpcuaConfiguration.class,
            "security-policy=Basic256Sha256&endpoint-host=advertised.example.com");
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.Basic256Sha256);
        CertificateKeyPair keyPair = Mockito.mock(CertificateKeyPair.class);
        when(keyPair.getEncodedCertificateChain()).thenReturn(new byte[]{1, 2, 3});
        when(driverContext.getCertificateKeyPair()).thenReturn(keyPair);
        when(driverContext.getThumbprint()).thenReturn(new PascalByteString(0, new byte[0]));
        remoteCertificate.set(server.getValue());

        SecureChannel protectedChannel = new SecureChannel(conversation, driverContext, protectedConfig, null);
        assertThrows(PlcRuntimeException.class, () -> protectedChannel.onConnectActivateSessionRequest(
            createSessionResponseForUrl("opc.tcp://advertised.example.com:4840",
                SecurityPolicy.Basic256Sha256, MessageSecurityMode.messageSecurityModeSignAndEncrypt,
                encoded(server.getValue()),
                tokenPolicy(UserTokenType.userTokenTypeAnonymous, SecurityPolicy.NONE))));
        assertNothingSent();

        // Unprotected channel encrypting credentials: refuses a certificate whose SAN matches only
        // the server-supplied endpoint URL rather than the connected host.
        OpcuaConfiguration noneConfig = new ConfigurationFactory().createConfiguration(
            OpcuaConfiguration.class,
            "security-policy=NONE&endpoint-host=advertised.example.com");
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.NONE);
        remoteCertificate.set(null);

        SecureChannel noneChannel = new SecureChannel(conversation, driverContext, noneConfig,
            new PlcUsernamePasswordAuthentication("user", "secret"));
        assertThrows(PlcRuntimeException.class, () -> noneChannel.onConnectActivateSessionRequest(
            createSessionResponseForUrl("opc.tcp://advertised.example.com:4840",
                SecurityPolicy.NONE, MessageSecurityMode.messageSecurityModeNone,
                encoded(server.getValue()),
                tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256))));
        verify(conversation, never()).encryptPassword(any(), any());
        assertNothingSent();
    }

    @Test
    void trustStoreAcceptsCertificateNamingConnectedDnsNameOrIpAddress() throws Exception {
        Entry<PrivateKey, X509Certificate> root =
            TestCertificateGenerator.generateCa(2048, "CN=Test Root", 3600, null, null);
        Entry<PrivateKey, X509Certificate> server = TestCertificateGenerator.generateSignedBy(
            2048, "CN=Test Server", 3600, root.getKey(), root.getValue(),
            new GeneralName(GeneralName.dNSName, "plc.example.com"),
            new GeneralName(GeneralName.iPAddress, "10.0.0.5"));
        when(driverContext.getCertificateVerifier()).thenReturn(trustStoreVerifier(root.getValue()));

        when(driverContext.getHost()).thenReturn("plc.example.com");
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://plc.example.com:4840");
        SecureChannel dnsChannel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));
        dnsChannel.onConnectActivateSessionRequest(createSessionResponseForUrl("opc.tcp://plc.example.com:4840",
            SecurityPolicy.NONE, MessageSecurityMode.messageSecurityModeNone, encoded(server.getValue()),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));
        assertEquals("secret", decryptedPassword(sentUsernameToken(), server.getKey()));

        Mockito.clearInvocations(conversation);
        when(driverContext.getHost()).thenReturn("10.0.0.5");
        when(driverContext.getEndpoint()).thenReturn("opc.tcp://10.0.0.5:4840");
        SecureChannel ipChannel = new SecureChannel(conversation, driverContext, configuration,
            new PlcUsernamePasswordAuthentication("user", "secret"));
        ipChannel.onConnectActivateSessionRequest(createSessionResponseForUrl("opc.tcp://10.0.0.5:4840",
            SecurityPolicy.NONE, MessageSecurityMode.messageSecurityModeNone, encoded(server.getValue()),
            tokenPolicy(UserTokenType.userTokenTypeUserName, SecurityPolicy.Basic256Sha256)));
        assertEquals("secret", decryptedPassword(sentUsernameToken(), server.getKey()));
    }

    private static TrustStoreCertificateVerifier trustStoreVerifier(X509Certificate anchor) throws Exception {
        KeyStore trustStore = KeyStore.getInstance(KeyStore.getDefaultType());
        trustStore.load(null, null);
        trustStore.setCertificateEntry("anchor", anchor);
        return new TrustStoreCertificateVerifier(trustStore);
    }

    private static CreateSessionResponse createSessionResponseForUrl(String endpointUrl,
                                                                     SecurityPolicy policy,
                                                                     MessageSecurityMode mode,
                                                                     PascalByteString serverCertificate,
                                                                     UserTokenPolicy... userTokenPolicies) {
        EndpointDescription endpoint = new EndpointDescription(
            new PascalString(endpointUrl),
            Mockito.mock(ApplicationDescription.class),
            serverCertificate,
            mode,
            new PascalString(policy.getSecurityPolicyUri()),
            List.of(userTokenPolicies),
            NULL_STRING,
            (short) 0);
        return new CreateSessionResponse(null, null, null, 0d,
            new PascalByteString(SERVER_NONCE.length, SERVER_NONCE), serverCertificate,
            List.of(endpoint), List.of(), null, 0L);
    }

    /**
     * Turns the channel into one with security policy Basic256Sha256, opened to a new certificate,
     * which it returns.
     */
    private X509Certificate protectedChannelTo() throws Exception {
        when(conversation.getSecurityPolicy()).thenReturn(SecurityPolicy.Basic256Sha256);
        CertificateKeyPair keyPair = Mockito.mock(CertificateKeyPair.class);
        when(keyPair.getEncodedCertificateChain()).thenReturn(new byte[]{1, 2, 3});
        when(driverContext.getCertificateKeyPair()).thenReturn(keyPair);
        when(driverContext.getThumbprint()).thenReturn(new PascalByteString(0, new byte[0]));
        X509Certificate channelCertificate = TestCertificateGenerator.generate(2048, "CN=server", 3600).getValue();
        remoteCertificate.set(channelCertificate);
        return channelCertificate;
    }

    private static OpcuaOpenResponse openResponse(PascalByteString senderCertificate) {
        return new OpcuaOpenResponse(ChunkType.FINAL,
            new OpenChannelMessageResponse(1, new PascalString(SecurityPolicy.Basic256Sha256.getSecurityPolicyUri()),
                senderCertificate, NO_CERTIFICATE),
            new BinaryPayload(new SequenceHeader(1, 1), new byte[0]));
    }

    private UserNameIdentityToken sentUsernameToken() {
        return (UserNameIdentityToken) ((BinaryExtensionObjectWithMask) sentActivateSessionRequest()
            .getUserIdentityToken()).getBody();
    }

    /** Decrypts the password block (length, password, server nonce) with the server's key. */
    private static String decryptedPassword(UserNameIdentityToken token, PrivateKey serverKey) throws Exception {
        assertEquals(SecurityPolicy.Basic256Sha256.getAsymmetricEncryptionAlgorithm().getUri(),
            token.getEncryptionAlgorithm().getStringValue());
        Cipher cipher = SecurityPolicy.Basic256Sha256.getAsymmetricEncryptionAlgorithm().getCipher();
        cipher.init(Cipher.DECRYPT_MODE, serverKey);
        ByteBuffer plain = ByteBuffer.wrap(cipher.doFinal(token.getPassword().getStringValue()))
            .order(ByteOrder.LITTLE_ENDIAN);
        byte[] password = new byte[plain.getInt() - SERVER_NONCE.length];
        plain.get(password);
        return new String(password, StandardCharsets.UTF_8);
    }

    private static PascalByteString encoded(X509Certificate certificate) throws Exception {
        byte[] bytes = certificate.getEncoded();
        return new PascalByteString(bytes.length, bytes);
    }

    private ActivateSessionRequest sentActivateSessionRequest() {
        ArgumentCaptor<ActivateSessionRequest> captor = ArgumentCaptor.forClass(ActivateSessionRequest.class);
        verify(conversation).submit(captor.capture(), eq(ActivateSessionResponse.class));
        return captor.getValue();
    }

    private void assertNothingSent() {
        verify(conversation, never()).submit(any(ActivateSessionRequest.class), eq(ActivateSessionResponse.class));
    }

    private static PlcAuthentication certificateAuthentication(Entry<PrivateKey, X509Certificate> user)
        throws Exception {
        KeyStore keyStore = KeyStore.getInstance("PKCS12");
        keyStore.load(null, PASSWORD);
        keyStore.setKeyEntry("operator", user.getKey(), PASSWORD, new Certificate[]{user.getValue()});
        return new PlcCertificateAuthentication(keyStore, PASSWORD, null);
    }

    private static UserTokenPolicy tokenPolicy(UserTokenType tokenType, SecurityPolicy tokenSecurityPolicy) {
        return new UserTokenPolicy(new PascalString("token-policy"), tokenType, NULL_STRING, NULL_STRING,
            new PascalString(tokenSecurityPolicy.getSecurityPolicyUri()));
    }

    /**
     * A CreateSession response from a server with one endpoint of security policy None, offering
     * the given user token policies.
     */
    private static CreateSessionResponse createSessionResponse(PascalByteString serverCertificate,
                                                               UserTokenPolicy... userTokenPolicies) {
        return createSessionResponse(serverCertificate, serverCertificate, userTokenPolicies);
    }

    /** As above, with an endpoint naming the given certificate, which may differ from the session's. */
    private static CreateSessionResponse createSessionResponse(PascalByteString serverCertificate,
                                                               PascalByteString endpointCertificate,
                                                               UserTokenPolicy... userTokenPolicies) {
        EndpointDescription endpoint = new EndpointDescription(
            new PascalString("opc.tcp://localhost:4840"),
            Mockito.mock(ApplicationDescription.class),
            endpointCertificate,
            MessageSecurityMode.messageSecurityModeNone,
            new PascalString(SecurityPolicy.NONE.getSecurityPolicyUri()),
            List.of(userTokenPolicies),
            NULL_STRING,
            (short) 0);
        return new CreateSessionResponse(null, null, null, 0d,
            new PascalByteString(SERVER_NONCE.length, SERVER_NONCE), serverCertificate,
            List.of(endpoint), List.of(), null, 0L);
    }
}
