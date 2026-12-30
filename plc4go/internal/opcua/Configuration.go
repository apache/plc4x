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
	"os"
	"path"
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
	Password         string `secret:"true"`
	SecurityPolicy   string
	KeyStoreFile     string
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
	// trusted as it is (when no TrustStore is set) and used to open a secure channel to.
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
	"discovery":             "Discovery",
	"username":              "Username",
	"password":              "Password",
	"security-policy":       "SecurityPolicy",
	"tls.keystore":          "KeyStoreFile",
	"tls.keystore-password": "KeyStorePassword",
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

// validateSecurityPolicy refuses security policies the driver cannot actually enforce: the
// secure-channel implementation performs no message-signature verification yet, so requesting
// anything but "None" must fail closed unless the user explicitly opted in.
func (c *Configuration) validateSecurityPolicy() error {
	if c.SecurityPolicy == "" || c.SecurityPolicy == "None" {
		return nil
	}
	if !c.AllowUnverifiedSecurityPolicies {
		return errors.Errorf("security-policy %s is not supported: the plc4go OPC UA driver does not verify message signatures yet. "+
			"Set allow-unverified-security-policies=true to connect anyway (NOT recommended for production use)", c.SecurityPolicy)
	}
	c.log.Warn().
		Str("securityPolicy", c.SecurityPolicy).
		Msg("allowUnverifiedSecurityPolicies is set: the requested security policy is used WITHOUT message-signature verification")
	return nil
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

func (c *Configuration) openKeyStore() error {
	c.IsEncrypted = true
	securityTempDir := path.Join(c.CertDirectory, "security")
	if _, err := os.Stat(securityTempDir); errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(securityTempDir, 700); err != nil {
			return errors.New("Unable to create directory please confirm folder permissions on " + securityTempDir)
		}
	}

	serverKeyStore := path.Join(securityTempDir, c.KeyStoreFile)
	if _, err := os.Stat(securityTempDir); errors.Is(err, os.ErrNotExist) {
		var err error
		c.Ckp, err = generateCertificate()
		if err != nil {
			return errors.Wrap(err, "error generating certificate")
		}
		c.log.Info().Str("serverKeyStore", serverKeyStore).Msg("Creating keystore")
		// TODO: not sure how to do that in golang. Seems pkc12 can only decode for now
		_ = os.WriteFile(serverKeyStore, []byte{0xA}, 0700)
	} else {
		c.log.Info().Str("serverKeyStore", serverKeyStore).Msg("Loading keystore")
		serverKeyStoreContent, err := os.ReadFile(serverKeyStore)
		if err != nil {
			return errors.Wrap(err, "error reading "+serverKeyStore)
		}
		// TODO: here we can parse with "golang.org/x/crypto/pkcs12" Decode
		_ = serverKeyStoreContent
	}

	return nil
}

func createDefaultConfiguration() Configuration {
	return Configuration{
		SecurityPolicy: "None",
		Verify:         true,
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
