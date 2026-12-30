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
	"bytes"
	"context"
	"net/url"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	spiOptions "github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports"
	_ "github.com/apache/plc4x/plc4go/spi/transports/tcp"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
)

// An option this driver does not know is reported and ignored, rather than refusing the
// connection.
//
// This driver used to be the only one in PLC4X that failed on an unknown option, so one
// connection string was accepted by plc4j and by every other Go driver, and rejected here. The
// reason it failed is still real - a typo in a security-relevant option falls back to a default -
// which is why the option has to be named in the log rather than passed over in silence.
func TestParseFromOptions_reportsAnUnknownOptionAndCarriesOn(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	configuration, err := ParseFromOptions(log, map[string][]string{
		"securityPolicy": {"None"},
		"scurityPolicy":  {"Basic256"}, // the typo that used to refuse the connection
	})

	require.NoError(t, err, "an unknown option must not refuse the connection")
	assert.Equal(t, "None", configuration.SecurityPolicy, "the options it does know still apply")
	assert.Contains(t, logged.String(), "scurityPolicy", "the ignored option must be named")
}

// The names PLC4J declares and the documentation lists are the ones that bind here. They used to
// be derived from this struct's Go field names, so "tls.keystore" reached the driver as an unknown
// option while "keyStoreFile" - a name no document mentions - was what actually worked.
func TestParseFromOptions_readsTheDocumentedNames(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	configuration, err := ParseFromOptions(log, map[string][]string{
		"security-policy":                    {"Basic256Sha256"},
		"allow-unverified-security-policies": {"true"},
		"tls.keystore":                       {"/etc/plc4x/client.p12"},
		"tls.keystore-password":              {"hunter2"},
		"username":                           {"operator"},
		"allow-insecure-credentials":         {"true"},
	})

	require.NoError(t, err)
	assert.Equal(t, "Basic256Sha256", configuration.SecurityPolicy)
	assert.True(t, configuration.AllowUnverifiedSecurityPolicies, "the opt-in binds under its documented name too")
	assert.Equal(t, "/etc/plc4x/client.p12", configuration.KeyStoreFile)
	assert.Equal(t, "hunter2", configuration.KeyStorePassword)
	assert.Equal(t, "operator", configuration.Username)
	assert.True(t, configuration.AllowInsecureCredentials)
	assert.NotContains(t, logged.String(), "not known", "every documented name is read")
}

// The pre-migration spelling is reported like any other unknown option, so an upgraded connection
// string says what it lost rather than quietly falling back to a default.
func TestParseFromOptions_reportsTheOldFieldNameSpelling(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	configuration, err := ParseFromOptions(log, map[string][]string{"keyStoreFile": {"/etc/old.p12"}})

	require.NoError(t, err)
	assert.Empty(t, configuration.KeyStoreFile)
	assert.Contains(t, logged.String(), "keyStoreFile")
}

// A transport-level option belongs to another consumer and is not this driver's to report. The
// TCP transport, linked in above, is what declares that it reads this one.
func TestParseFromOptions_saysNothingAboutTransportOptions(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	_, err := ParseFromOptions(log, map[string][]string{"tcp.connect-timeout-ms": {"5000"}})

	require.NoError(t, err)
	assert.NotContains(t, logged.String(), "tcp.connect-timeout-ms")
}

// The driver manager stamps the transport it selected into the options; that marker is its
// bookkeeping, not a user option, and must not be reported as one.
func TestParseFromOptions_saysNothingAboutTheActiveTransportMarker(t *testing.T) {
	var logged bytes.Buffer
	log := zerolog.New(&logged)

	_, err := ParseFromOptions(log, map[string][]string{spiOptions.ActiveTransportOption: {"tcp"}})

	require.NoError(t, err)
	assert.Empty(t, logged.String())
}

// A password must never appear in a rendering. The opcua Configuration and SecureChannel render
// themselves through generated code, which used to write the password verbatim - so turning on
// debug logging wrote the PLC password into the log.
//
// The value is planted and then looked for, rather than the field list being asserted: that is
// what makes this hold for a secret added later. A test that checked "password renders as
// <redacted>" would pass while a newly added token leaked.
func TestConfiguration_NoSecretIsRendered(t *testing.T) {
	const sentinel = "hunter2-sentinel-value"

	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username":                   {"operator"},
		"password":                   {sentinel},
		"keyStorePassword":           {sentinel},
		"allow-insecure-credentials": {"true"},
	})
	require.NoError(t, err)
	require.Equal(t, sentinel, configuration.Password, "the value is still available to the driver")

	rendered := configuration.String()
	assert.NotContains(t, rendered, sentinel, "no secret may appear in a rendering")
	assert.Contains(t, rendered, "<redacted>", "and the reader is told a secret is configured")
	assert.Contains(t, rendered, "operator", "the username is not a secret - it says who is connecting")
}

// A username selects the UserName token, whose password this driver can only encrypt to a server
// certificate it does not verify. Without allow-insecure-credentials such a connection is refused
// before it is opened, and the error names the option.
func TestParseFromOptions_refusesAUsernameWithoutTheCredentialsOptIn(t *testing.T) {
	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username": {"operator"},
		"password": {"secret"},
	})

	require.ErrorIs(t, err, errInsecureCredentials)
	assert.Contains(t, err.Error(), "allow-insecure-credentials=true")
}

func TestParseFromOptions_acceptsAUsernameWithTheCredentialsOptIn(t *testing.T) {
	configuration, err := ParseFromOptions(zerolog.Nop(), map[string][]string{
		"username":                   {"operator"},
		"password":                   {"secret"},
		"allow-insecure-credentials": {"true"},
	})

	require.NoError(t, err)
	assert.True(t, configuration.AllowInsecureCredentials)
	assert.Equal(t, "operator", configuration.Username)
}

// Anonymous access sends no secret and needs no opt-in. A password without a username is never
// sent either: without a username the driver logs in anonymously.
func TestParseFromOptions_anonymousNeedsNoCredentialsOptIn(t *testing.T) {
	_, err := ParseFromOptions(zerolog.Nop(), map[string][]string{})
	require.NoError(t, err)

	_, err = ParseFromOptions(zerolog.Nop(), map[string][]string{"password": {"secret"}})
	require.NoError(t, err)
}

// The driver logs the configuration it works with at debug level. That entry must go through the
// redacting String(): logged as an Interface it was marshalled as JSON, with every exported field,
// so the password and the key store password were written to the log in clear text.
func TestDriver_GetConnection_logsNoSecret(t *testing.T) {
	const sentinel = "hunter2-sentinel-value"
	var logged bytes.Buffer
	driver := NewDriver(spiOptions.WithCustomLogger(zerolog.New(&logged).Level(zerolog.DebugLevel)))
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // stop at connecting: the configuration is logged before that

	_, _ = driver.GetConnection(ctx, url.URL{Scheme: "test", Host: "127.0.0.1:4840"},
		map[string]transports.Transport{"test": test.NewTransport()},
		map[string][]string{
			"username":                   {"operator"},
			"password":                   {sentinel},
			"tls.keystore-password":      {sentinel},
			"allow-insecure-credentials": {"true"},
		})

	require.Contains(t, logged.String(), "working with configuration")
	assert.NotContains(t, logged.String(), sentinel)
}
