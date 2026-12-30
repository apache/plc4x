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

package opcua

import (
	"crypto/x509"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
)

// The checks on the certificates a server presents. On a channel with a security policy other
// than None the secure channel is opened to the certificate of server-certificate-file, which is
// known in advance, and every later certificate of the server has to be that same one (OPC UA
// Part 4, CreateSession: the server certificate is the one the secure channel was created with).
// As in plc4j, a certificate is never learned from the server it is meant to authenticate:
// without server-certificate-file no such channel is opened. On a channel with security policy
// None nothing is checked, except before a password is encrypted to the certificate of the
// CreateSession response.

// errNoChannelCertificate is why a channel with a security policy other than None is not opened
// without server-certificate-file.
func (s *SecureChannel) errNoChannelCertificate() error {
	return errors.Errorf("cannot open a secure channel with security policy %s: the server certificate is "+
		"not known in advance. Name it with server-certificate-file, or set security-policy=None to "+
		"accept an unprotected channel", s.configuration.SecurityPolicy)
}

// checkDiscoveredEndpoints checks the endpoints the server answered GetEndpoints with, as plc4j
// does: one of them is the endpoint this connection is for (address, security policy and message
// security mode of the channel, a user token policy for the configured login), and none of those
// names a certificate other than the one the channel was opened to.
func (s *SecureChannel) checkDiscoveredEndpoints(endpoints []readWriteModel.EndpointDescription) error {
	s.selectEndpoint(endpoints)
	if s.policyId == nil {
		var offered []string
		for _, endpoint := range endpoints {
			if endpoint == nil || endpoint.GetEndpointUrl() == nil || endpoint.GetEndpointUrl().GetStringValue() == nil {
				continue
			}
			offered = append(offered, *endpoint.GetEndpointUrl().GetStringValue())
		}
		return errors.Errorf("could not find an endpoint matching %s with security policy %s among the discovered endpoints %v",
			*s.endpoint.GetStringValue(), s.securityPolicy, offered)
	}
	if s.isEncrypted {
		if err := s.checkEndpointCertificates(endpoints); err != nil {
			return errors.Wrap(err, "discovered endpoints")
		}
	}
	return nil
}

// checkOpenResponseCertificate checks that the server answered OpenSecureChannel with the
// certificate the channel was opened to.
func (s *SecureChannel) checkOpenResponseCertificate(response readWriteModel.OpcuaOpenResponse) error {
	if !s.isEncrypted {
		return nil
	}
	header, ok := response.GetOpenResponse().(readWriteModel.OpenChannelMessageResponse)
	if !ok {
		return errors.Errorf("unexpected OpenSecureChannel response header %T", response.GetOpenResponse())
	}
	same, err := sameLeaf(header.GetSenderCertificate().GetStringValue(), s.senderCertificate)
	if err != nil {
		return errors.Wrap(err, "error reading the certificate of the OpenSecureChannel response")
	}
	if !same {
		return errors.New("the OpenSecureChannel response carries a server certificate other than the one the secure channel was opened to")
	}
	return nil
}

// connectedHost is the host the client connected to, kept separate from configuration.Host so
// server-supplied endpoint descriptions cannot replace it.
func (s *SecureChannel) connectedHost() string {
	if s.host != "" {
		return s.host
	}
	return s.configuration.Host
}

// adoptSessionCertificate takes the certificate of the CreateSession response, which a password is
// encrypted to. On a channel with a security policy other than None it has to be the one the
// channel was opened to, it has to be trusted, and the endpoint the session is for must not name
// another one. Whenever a server certificate is pinned (server-certificate-file), the session
// certificate has to be that pinned one on every channel.
func (s *SecureChannel) adoptSessionCertificate(response readWriteModel.CreateSessionResponse) error {
	var pinned []byte
	if s.isEncrypted {
		pinned = s.senderCertificate
	} else {
		pinned = s.configuration.SenderCertificate
	}
	chain, err := parseCertificateChain(response.GetServerCertificate().GetStringValue())
	if err != nil {
		if s.isEncrypted || len(pinned) > 0 {
			return err
		}
		// Security policy None without a pinned certificate: only a password needs the
		// certificate, and one that cannot be read is not encrypted to (encryptPassword finds no
		// certificate). An anonymous login goes on.
		s.log.Debug().Err(err).Msg("the server certificate of the CreateSession response cannot be read")
		chain = nil
	}
	if s.isEncrypted || len(pinned) > 0 {
		if len(chain) == 0 {
			return errors.New("the CreateSession response carries no server certificate")
		}
		if same, err := sameLeaf(chain[0].Raw, pinned); err != nil || !same {
			if s.isEncrypted {
				return errors.New("the server certificate of the CreateSession response is not the one the secure channel was opened to")
			}
			return errors.New("the server certificate of the CreateSession response is not the one of server-certificate-file")
		}
	}
	if s.isEncrypted {
		if err := s.configuration.certificateVerifier().verify(chain, s.connectedHost()); err != nil {
			return errors.Wrap(err, "the server certificate of the CreateSession response is not trusted")
		}
		if err := s.checkEndpointCertificates(response.GetServerEndpoints()); err != nil {
			return err
		}
	}
	s.serverCertificateChain = chain
	if len(chain) > 0 {
		s.senderCertificate = chain[0].Raw
		s.encryptionHandler.setServerCertificate(chain[0])
	}
	return nil
}

// checkEndpointCertificates checks that every endpoint the session can be for - this address, the
// security policy of the channel - that names a certificate names the one the channel was opened to.
func (s *SecureChannel) checkEndpointCertificates(endpoints []readWriteModel.EndpointDescription) error {
	for _, endpoint := range endpoints {
		if endpoint == nil || !s.isEndpoint(endpoint) {
			continue
		}
		policy := endpoint.GetSecurityPolicyUri()
		if policy == nil || policy.GetStringValue() == nil || *policy.GetStringValue() != s.securityPolicy {
			continue
		}
		certificate := endpoint.GetServerCertificate().GetStringValue()
		if len(certificate) == 0 {
			continue
		}
		same, err := sameLeaf(certificate, s.senderCertificate)
		if err != nil {
			return errors.Wrap(err, "error reading the certificate of an endpoint of the CreateSession response")
		}
		if !same {
			return errors.Errorf("the endpoint %s names a server certificate other than the one the secure channel was opened to",
				*endpoint.GetEndpointUrl().GetStringValue())
		}
	}
	return nil
}

// checkCertificateForCredentials says whether a password may be encrypted to the server
// certificate of the CreateSession response. On a channel with a security policy other than None
// that certificate was bound to the channel and verified already. On one with None it arrived
// unauthenticated, so it has to pass the verifier: a trust store, a pinned certificate, or
// tls.verify=false. The error wraps errInsecureCredentials.
func (s *SecureChannel) checkCertificateForCredentials() error {
	if s.isEncrypted {
		return nil
	}
	chain := s.serverCertificateChain
	if len(chain) == 0 && s.encryptionHandler != nil && s.encryptionHandler.serverCertificate != nil {
		chain = []*x509.Certificate{s.encryptionHandler.serverCertificate}
	}
	if len(chain) == 0 {
		// Nothing to encrypt to: encryptPassword refuses for want of a certificate.
		return nil
	}
	if err := s.configuration.certificateVerifier().verify(chain, s.connectedHost()); err != nil {
		return errors.WithMessagef(errInsecureCredentials, "the server certificate is not trusted (%v)", err)
	}
	return nil
}
