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
	"crypto/sha1"
	"crypto/x509"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
)

// The checks on the certificates a server presents. On a channel with a security policy other
// than None the secure channel is opened to one certificate - from server-certificate-file, or
// learned through discovery and verified first - and every later certificate of the server has to
// be that same one (OPC UA Part 4, CreateSession: the server certificate is the one the secure
// channel was created with). On a channel with security policy None nothing is checked, except
// before a password is encrypted to the certificate of the CreateSession response.

// adoptDiscoveredCertificate takes the certificate of the endpoint discovery found as the one to
// open the secure channel to, if it is trusted. Discovery runs unprotected, so the certificate
// comes from whoever answered: it is verified before anything is encrypted to it.
func (s *SecureChannel) adoptDiscoveredCertificate(der []byte) error {
	chain, err := parseCertificateChain(der)
	if err == nil && len(chain) == 0 {
		err = errors.New("the discovered endpoint carries no server certificate")
	}
	if err == nil && s.senderCertificate != nil {
		if same, sameErr := sameLeaf(chain[0].Raw, s.senderCertificate); sameErr != nil || !same {
			err = errors.New("the certificate of the discovered endpoint is not the one of server-certificate-file")
		}
	}
	if err == nil {
		if verifyErr := s.configuration.certificateVerifier().verify(chain); verifyErr != nil {
			err = errors.Wrap(verifyErr, "the certificate of the discovered endpoint is not trusted")
		}
	}
	if err != nil {
		s.channelCertificateErr = err
		return err
	}
	s.senderCertificate = chain[0].Raw
	s.configuration.SenderCertificate = chain[0].Raw
	if s.encryptionHandler != nil {
		s.encryptionHandler.setServerCertificate(chain[0])
	}
	digest := sha1.Sum(chain[0].Raw)
	s.thumbprint = readWriteModel.NewPascalByteString(int32(len(digest)), digest[:])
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

// adoptSessionCertificate takes the certificate of the CreateSession response, which a password is
// encrypted to. On a channel with a security policy other than None it has to be the one the
// channel was opened to, it has to be trusted, and the endpoint the session is for must not name
// another one.
func (s *SecureChannel) adoptSessionCertificate(response readWriteModel.CreateSessionResponse) error {
	chain, err := parseCertificateChain(response.GetServerCertificate().GetStringValue())
	if err != nil {
		if s.isEncrypted {
			return err
		}
		// Security policy None: only a password needs the certificate, and one that cannot be read
		// is not encrypted to (encryptPassword finds no certificate). An anonymous login goes on.
		s.log.Debug().Err(err).Msg("the server certificate of the CreateSession response cannot be read")
		chain = nil
	}
	if s.isEncrypted {
		if len(chain) == 0 {
			return errors.New("the CreateSession response carries no server certificate")
		}
		if same, err := sameLeaf(chain[0].Raw, s.senderCertificate); err != nil || !same {
			return errors.New("the server certificate of the CreateSession response is not the one the secure channel was opened to")
		}
		if err := s.configuration.certificateVerifier().verify(chain); err != nil {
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
	if err := s.configuration.certificateVerifier().verify(chain); err != nil {
		return errors.WithMessagef(errInsecureCredentials, "the server certificate is not trusted (%v)", err)
	}
	return nil
}
