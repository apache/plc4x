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
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/opcua/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
)

//go:generate go tool plc4xGenerator -type=Configuration
type Configuration struct {
	Code              string
	Host              string
	Port              string
	Endpoint          string
	TransportEndpoint string
	Params            string
	IsEncrypted       bool
	Thumbprint        readWriteModel.PascalByteString
	SenderCertificate []byte
	Discovery         bool
	Username          string
	// The credentials below render as <redacted>, never as their values - see the generator's
	// secret tag. Username is not marked: it says who is connecting, which is a diagnostic.
	Password       string `secret:"true"`
	SecurityPolicy string
	// MessageSecurity (message-security) is the message security mode of a channel with a security
	// policy other than None: SIGN_ENCRYPT (the default) or SIGN, as in plc4j.
	MessageSecurity string
	// ChannelLifetime (channel-lifetime-ms) is the lifetime of the secure channel the driver asks
	// for, in ms; the channel is renewed before the one the server gives it ends.
	ChannelLifetime uint32
	// MinChannelLifetime (min-channel-lifetime-ms) is the shortest channel lifetime the driver
	// takes from the server, in ms: one below it is raised to it, so the renewals stay apart.
	MinChannelLifetime uint32
	// KeyStoreFile (tls.keystore) is a PEM file with the client certificate, the certificates that
	// issued it, and its RSA private key, unencrypted. plc4j's PKCS#12 and JKS stores are not read.
	KeyStoreFile string
	// CertDirectory (cert-directory) is where a client certificate generated for want of a
	// KeyStoreFile is kept, so the server can be told to trust it and it is the same next time.
	CertDirectory    string
	KeyStorePassword string `secret:"true"`
	// Ckp holds the client's private key. Rendering it prints pointer addresses rather than key
	// material, so nothing leaks today - but a struct that holds a key by value later would, and
	// a field whose contents must never be printed should say so where it is declared.
	Ckp *CertificateKeyPair `secret:"true"`
	// AllowUnverifiedSecurityPolicies is an explicit opt-in for security policies other than "None".
	// The plc4go OPC UA secure-channel implementation does not verify message signatures yet, so any
	// other policy is refused unless this is set to true. The server certificate is verified either
	// way (Verify, TrustStore, ServerCertificateFile).
	AllowUnverifiedSecurityPolicies bool
	// AllowInsecureCredentials is an explicit opt-in for logging in with a username and password
	// over a channel with security policy None when the server certificate is not trusted. The
	// password is encrypted to the certificate the server presents in its CreateSession response,
	// and on such a channel that certificate arrives unauthenticated: whoever answers the
	// connection can present their own and decrypt the password. Unless the certificate is trusted
	// (TrustStore, ServerCertificateFile, or Verify=false), the login is refused without this.
	// A user token policy with security policy None has the password sent unencrypted; that, too,
	// is refused without this. PLC4J declares the same option.
	AllowInsecureCredentials bool
	// Verify (tls.verify, default true) verifies the server certificate. False trusts any
	// certificate, as in plc4j.
	Verify bool
	// TrustStore (tls.trust-store) is a PEM or DER certificate file, or a directory of them, that
	// the server certificate's chain is validated against.
	TrustStore string
	// TrustStoreType (tls.trust-store-type) is "pem" or "der"; both are recognised from the
	// content anyway. plc4j's PKCS#12 and JKS stores are not read here.
	TrustStoreType string
	// ServerCertificateFile (server-certificate-file) is the server's own certificate, PEM or DER:
	// pinned on every channel and used to open a secure channel to. When TrustStore is also set,
	// the pinned certificate must also validate against it.
	ServerCertificateFile string

	// verifier judges the server certificate; built from the fields above by ParseFromOptions.
	// Without one (a Configuration not made by ParseFromOptions), nothing is trusted.
	verifier certificateVerifier

	log zerolog.Logger
}

// fieldForOption maps a connection-string option to the Configuration field it sets.
//
// The names are the ones PLC4J declares and the documentation lists, not this struct's Go field
// names. Deriving them from the field names is what made this driver read "keyStoreFile" and
// "keyStorePassword": the documented "tls.keystore" and "tls.keystore-password" reached it as
// unknown options and were ignored, so the two bindings disagreed about the same string.
//
// Keys are lower-case; lookup lower-cases the option, which keeps the case-insensitive matching
// this driver has always had.
var fieldForOption = map[string]string{
	"discovery":               "Discovery",
	"username":                "Username",
	"password":                "Password",
	"security-policy":         "SecurityPolicy",
	"message-security":        "MessageSecurity",
	"channel-lifetime-ms":     "ChannelLifetime",
	"min-channel-lifetime-ms": "MinChannelLifetime",
	"tls.keystore":            "KeyStoreFile",
	"tls.keystore-password":   "KeyStorePassword",
	// No PLC4J counterpart: this binding generates its certificate into a directory rather than
	// taking a key store, so the name is this binding's own - in the shared spelling.
	"cert-directory":                     "CertDirectory",
	"allow-unverified-security-policies": "AllowUnverifiedSecurityPolicies",
	"allow-insecure-credentials":         "AllowInsecureCredentials",
	"tls.verify":                         "Verify",
	"tls.trust-store":                    "TrustStore",
	"tls.trust-store-type":               "TrustStoreType",
	"server-certificate-file":            "ServerCertificateFile",
}

func ParseFromOptions(log zerolog.Logger, options map[string][]string) (Configuration, error) {
	configuration := createDefaultConfiguration()
	reflectConfiguration := reflect.ValueOf(&configuration).Elem()
	for optionKey := range options {
		fieldName, ok := fieldForOption[strings.ToLower(optionKey)]
		if !ok {
			// The driver manager's bookkeeping, not a user option.
			if optionKey == spiOptions.ActiveTransportOption {
				continue
			}
			// Read by the transport rather than by this driver. The names come from the
			// transports themselves, which register what they read, so this driver does not
			// keep its own copy of a list that would drift from them.
			if spiOptions.IsTransportOption(optionKey) {
				continue
			}
			// Warn rather than fail, matching plc4j, which reports an unknown parameter and
			// carries on for every driver. This driver used to be the only one anywhere in
			// PLC4X that refused the connection, which meant one connection string was
			// accepted by plc4j and rejected here.
			//
			// The reason it refused is still real and is now carried by the warning instead:
			// a typo in a security-relevant option (securityPolicy, allowUnverified...) falls
			// back to a default, and the operator has to see that it did. An unread option is
			// reported by name, so it is visible - but it no longer stops the connection.
			log.Warn().
				Str("option", optionKey).
				Msg("Connection string option is not known to the opcua driver and is ignored")
			continue
		}
		optionValue := getFromOptions(log, options, optionKey)
		if optionValue == "" {
			continue
		}
		field := reflectConfiguration.FieldByName(fieldName)
		switch field.Kind() {
		case reflect.String:
			field.SetString(optionValue)
		case reflect.Uint8:
			parseUint, err := strconv.ParseUint(optionValue, 0, 8)
			if err != nil {
				return Configuration{}, errors.Wrapf(err, "Error parsing %s", optionKey)
			}
			field.SetUint(parseUint)
		case reflect.Uint32:
			parseUint, err := strconv.ParseUint(optionValue, 10, 32)
			if err != nil {
				return Configuration{}, errors.Wrapf(err, "Error parsing %s", optionKey)
			}
			if parseUint == 0 {
				return Configuration{}, errors.Errorf("%s must be greater than 0", optionKey)
			}
			field.SetUint(parseUint)
		case reflect.Bool:
			parseBool, err := strconv.ParseBool(optionValue)
			if err != nil {
				return Configuration{}, errors.Wrapf(err, "Error parsing %s", optionKey)
			}
			field.SetBool(parseBool)
		default:
			return Configuration{}, errors.Errorf("%s not yet supported", field.Kind())
		}
	}
	configuration.log = log
	verifier, err := newCertificateVerifier(log, &configuration)
	if err != nil {
		return Configuration{}, err
	}
	configuration.verifier = verifier
	if err := configuration.validateSecurityPolicy(); err != nil {
		return Configuration{}, err
	}
	if err := configuration.validateCredentials(); err != nil {
		return Configuration{}, err
	}
	return configuration, nil
}

// validateSecurityPolicy refuses a security policy or message security mode the driver does not
// support, rather than connect with less protection than asked for, and gives the policy its
// canonical name.
func (c *Configuration) validateSecurityPolicy() error {
	if c.AllowUnverifiedSecurityPolicies {
		c.log.Warn().Msg("allow-unverified-security-policies has no effect any more: the supported security policies verify every message, the others are refused")
	}
	policy, err := securityPolicyByName(c.SecurityPolicy)
	if err != nil {
		return err
	}
	if policy == nil {
		c.SecurityPolicy = "None"
		if mode := strings.ToUpper(c.MessageSecurity); mode == "SIGN" || mode == "SIGN_ENCRYPT" {
			// As in plc4j, message-security applies only to a security policy other than None.
			c.log.Warn().Str("messageSecurity", c.MessageSecurity).Msg("message-security has no effect with security-policy None: the messages are neither signed nor encrypted")
		}
		return nil
	}
	c.SecurityPolicy = policy.name
	switch strings.ToUpper(c.MessageSecurity) {
	case "", "SIGN_ENCRYPT", "SIGN":
		return nil
	case "NONE":
		return errors.Errorf("message-security NONE does not go with security-policy %s: a channel with a security policy is signed (SIGN) or signed and encrypted (SIGN_ENCRYPT)", policy.name)
	default:
		return errors.Errorf("message-security %s is not known: it is SIGN_ENCRYPT, SIGN or NONE", c.MessageSecurity)
	}
}

// messageSecurityMode is the message security mode of the channel: None for security policy None,
// else the one of message-security.
func (c *Configuration) messageSecurityMode() readWriteModel.MessageSecurityMode {
	if policy, err := securityPolicyByName(c.SecurityPolicy); err != nil || policy == nil {
		return readWriteModel.MessageSecurityMode_messageSecurityModeNone
	}
	if strings.EqualFold(c.MessageSecurity, "SIGN") {
		return readWriteModel.MessageSecurityMode_messageSecurityModeSign
	}
	return readWriteModel.MessageSecurityMode_messageSecurityModeSignAndEncrypt
}

// errInsecureCredentials is why a login with a username is refused without the opt-in.
var errInsecureCredentials = errors.New("refusing to send the username and password: the channel has " +
	"security policy None, so the server certificate the password would be encrypted to arrives " +
	"unauthenticated, and it is not trusted - the encryption would not protect the password. " +
	"Make the certificate trusted with tls.trust-store or server-certificate-file, connect anonymously, " +
	"or set allow-insecure-credentials=true to send them anyway")

// errPlaintextCredentials is why a login with a username is refused without the opt-in when the
// user token policy the server offers has security policy None.
var errPlaintextCredentials = errors.New("refusing to send the username and password: the user token policy " +
	"the server offers has security policy None, so the token would carry the password unencrypted. " +
	"Connect anonymously, or set allow-insecure-credentials=true to send it anyway")

// hasTrustAnchor says whether a server certificate can be trusted at all: something to trust
// is configured, or verification is turned off.
func (c *Configuration) hasTrustAnchor() bool {
	return !c.Verify || c.TrustStore != "" || c.ServerCertificateFile != ""
}

// certificateVerifier is the verifier ParseFromOptions built, or one that trusts nothing.
func (c *Configuration) certificateVerifier() certificateVerifier {
	if c.verifier == nil {
		return rejectingVerifier{}
	}
	return c.verifier
}

// validateCredentials refuses a configured username when nothing could make the server
// certificate trusted and allow-insecure-credentials is not set. A username selects the UserName
// identity token, which carries the password encrypted to the server certificate (see
// AllowInsecureCredentials). Refusing here keeps the connection from being opened at all;
// SecureChannel checks the certificate itself before it builds the token.
func (c *Configuration) validateCredentials() error {
	if c.Username == "" || c.AllowInsecureCredentials || c.hasTrustAnchor() {
		return nil
	}
	return errInsecureCredentials
}

// generatedCertificateFile is the file in cert-directory a generated client certificate is kept in.
const generatedCertificateFile = "plc4x-opcua-client.pem"

// loadClientCertificate gives the channel the client certificate and key a security policy other
// than None needs: the ones of tls.keystore, else those kept in cert-directory, which are
// generated and kept there the first time, else ones generated for this connection only. A server
// accepts the client certificate only when it trusts it.
func (c *Configuration) loadClientCertificate() error {
	c.IsEncrypted = true
	if c.KeyStoreFile != "" {
		ckp, err := readKeyStore(c.KeyStoreFile)
		if err != nil {
			return errors.Wrapf(err, "error reading tls.keystore %s", c.KeyStoreFile)
		}
		if c.KeyStorePassword != "" {
			c.log.Warn().Msg("tls.keystore-password is not used: the key in tls.keystore is not encrypted")
		}
		c.Ckp = ckp
		return nil
	}
	if c.CertDirectory == "" {
		ckp, err := generateCertificate()
		if err != nil {
			return errors.Wrap(err, "error generating the client certificate")
		}
		c.log.Info().Msg("no tls.keystore and no cert-directory: generated a client certificate for this connection, which the server has to accept")
		c.Ckp = ckp
		return nil
	}
	file := filepath.Join(c.CertDirectory, generatedCertificateFile)
	if _, err := os.Stat(file); err == nil {
		ckp, err := readKeyStore(file)
		if err != nil {
			return errors.Wrapf(err, "error reading %s", file)
		}
		c.Ckp = ckp
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.Wrapf(err, "error reading %s", file)
	}
	ckp, err := generateCertificate()
	if err != nil {
		return errors.Wrap(err, "error generating the client certificate")
	}
	if err := writeKeyStore(file, ckp); err != nil {
		return errors.Wrapf(err, "error keeping the generated client certificate in %s", file)
	}
	c.log.Info().Str("file", file).Msg("generated a client certificate, which the server has to trust")
	c.Ckp = ckp
	return nil
}

// readKeyStore reads a PEM file with a certificate, the certificates that issued it, and its RSA
// private key (PKCS #1 or PKCS #8), unencrypted.
func readKeyStore(file string) (*CertificateKeyPair, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var certificates []*x509.Certificate
	var key *rsa.PrivateKey
	for rest := content; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch {
		case block.Type == "CERTIFICATE":
			certificate, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, errors.Wrap(err, "error reading a certificate")
			}
			certificates = append(certificates, certificate)
		case block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["Proc-Type"] != "":
			return nil, errors.New("the private key is encrypted, which this driver does not read: give it unencrypted, " +
				"in a file only the application can read (openssl pkey -in key.pem -out plain.pem)")
		case block.Type == "RSA PRIVATE KEY" || block.Type == "PRIVATE KEY":
			if key != nil {
				return nil, errors.New("more than one private key")
			}
			parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				parsed, err = x509.ParsePKCS1PrivateKey(block.Bytes)
			}
			if err != nil {
				return nil, errors.New("the private key cannot be read")
			}
			rsaKey, ok := parsed.(*rsa.PrivateKey)
			if !ok {
				return nil, errors.Errorf("the private key is a %T, not an RSA key", parsed)
			}
			key = rsaKey
		}
	}
	if len(certificates) == 0 {
		return nil, errors.New("no certificate in it (a PEM file is read: PKCS#12 and JKS stores are not)")
	}
	if key == nil {
		return nil, errors.New("no private key in it")
	}
	if certificateKey, ok := certificates[0].PublicKey.(*rsa.PublicKey); !ok || !certificateKey.Equal(&key.PublicKey) {
		return nil, errors.New("the first certificate is not the one of the private key")
	}
	return NewCertificateKeyPair(key, certificates[0]).withIssuers(certificates[1:]), nil
}

// writeKeyStore writes a certificate and its key as readKeyStore reads them, readable by the owner
// only, into a directory it creates if needed, which only the owner can enter.
func writeKeyStore(file string, ckp *CertificateKeyPair) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	key, err := x509.MarshalPKCS8PrivateKey(ckp.getKeyPair())
	if err != nil {
		return err
	}
	content := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ckp.getCertificate().Raw})
	content = append(content, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})...)
	// O_EXCL: a file that appeared since it was looked for is not overwritten.
	out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := out.Write(content); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func createDefaultConfiguration() Configuration {
	return Configuration{
		SecurityPolicy:     "None",
		Verify:             true,
		ChannelLifetime:    DEFAULT_CONNECTION_LIFETIME,
		MinChannelLifetime: DEFAULT_MIN_CONNECTION_LIFETIME,
	}
}

func getFromOptions(localLog zerolog.Logger, options map[string][]string, key string) string {
	if optionValues, ok := options[key]; ok {
		if len(optionValues) <= 0 {
			return ""
		}
		if len(optionValues) > 1 {
			localLog.Warn().Str("key", key).Msg("Options must be unique")
		}
		return optionValues[0]
	}
	return ""
}
