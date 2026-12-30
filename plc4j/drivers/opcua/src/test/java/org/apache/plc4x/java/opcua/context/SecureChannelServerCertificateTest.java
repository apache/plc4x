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

import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.cert.Certificate;
import java.security.cert.X509Certificate;
import java.util.List;
import java.util.Map.Entry;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicReference;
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
import org.apache.plc4x.java.opcua.readwrite.EndpointDescription;
import org.apache.plc4x.java.opcua.readwrite.MessageSecurityMode;
import org.apache.plc4x.java.opcua.readwrite.NodeId;
import org.apache.plc4x.java.opcua.readwrite.NodeIdTwoByte;
import org.apache.plc4x.java.opcua.readwrite.PascalByteString;
import org.apache.plc4x.java.opcua.readwrite.PascalString;
import org.apache.plc4x.java.opcua.readwrite.RequestHeader;
import org.apache.plc4x.java.opcua.readwrite.UserNameIdentityToken;
import org.apache.plc4x.java.opcua.readwrite.UserTokenPolicy;
import org.apache.plc4x.java.opcua.readwrite.UserTokenType;
import org.apache.plc4x.java.opcua.security.SecurityPolicy;
import org.apache.plc4x.java.spi.config.ConfigurationFactory;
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
     * the given user token policy.
     */
    private static CreateSessionResponse createSessionResponse(PascalByteString serverCertificate,
                                                               UserTokenPolicy userTokenPolicy) {
        EndpointDescription endpoint = new EndpointDescription(
            new PascalString("opc.tcp://localhost:4840"),
            Mockito.mock(ApplicationDescription.class),
            serverCertificate,
            MessageSecurityMode.messageSecurityModeNone,
            new PascalString(SecurityPolicy.NONE.getSecurityPolicyUri()),
            List.of(userTokenPolicy),
            NULL_STRING,
            (short) 0);
        return new CreateSessionResponse(null, null, null, 0d,
            new PascalByteString(SERVER_NONCE.length, SERVER_NONCE), serverCertificate,
            List.of(endpoint), List.of(), null, 0L);
    }
}
