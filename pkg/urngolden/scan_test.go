package urngolden_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/truvity/pulumi-pipeline/pkg/urngolden"
)

// The samples are built, not written, so that this file holds no string a
// scanner (or a reader) would take for a credential.
var (
	b64     = strings.Repeat("Ab3dEf7hIj", 5)
	hex64   = strings.Repeat("0123456789abcdef", 4)
	jwt     = "eyJhbGciOiJIUzI1NiJ9" + "." + "eyJzdWIiOiIxMjM0NTY3ODkwIn0" + "." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r"
	cfToken = "cfut" + "_" + strings.Repeat("aB1cD2eF3g", 4)
	classic = "aB1cD2eF3gH4iJ5kL6mN7oP8qR9sT0uV_wX-yZ12"
	pem     = "-----BEGIN " + "PRIVATE KEY-----"
	aws     = "AKIA" + "ABCDEFGHIJKLMNOP"
)

func TestFindSecretsFlagsSecretShapes(t *testing.T) {
	cases := map[string]string{
		"base64":            `"x": "` + b64 + `"`,
		"padded base64":     `"x": "` + strings.Repeat("a", 32) + `="`,
		"hex":               `"x": "` + hex64 + `"`,
		"jwt":               `"x": "` + jwt + `"`,
		"cloudflare prefix": `"x": "` + cfToken + `"`,
		"cloudflare 40":     `"x": "` + classic + `"`,
		"pem":               `"x": "` + pem + `\nMIIE"`,
		"aws key":           `"x": "` + aws + `"`,
		"bearer":            `"Authorization": "Bearer ` + strings.Repeat("q", 20) + `"`,
	}

	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			found := urngolden.FindSecrets([]byte(line))
			assert.NotEmpty(t, found, line)

			for _, f := range found {
				assert.LessOrEqual(t, len(f.Sample), 7, "a report holds a cut sample only")
			}
		})
	}
}

func TestFindSecretsLeavesIdentifiersAlone(t *testing.T) {
	clean := []string{
		`"urn": "urn:pulumi:devel::nexus-acme-cloudflare::acme:cloudflare:Tunnel$` +
			`cloudflare:index/zeroTrustTunnelCloudflaredConfig:ZeroTrustTunnelCloudflaredConfig::ingress-devel-acme-generic"`,
		`"name": "ssm-edge-tunnel-token-devel-acme-generic"`,
		`"import": "0123456789abcdef0123456789abcdef/fedcba9876543210fedcba9876543210"`,
		`"accountId": "0123456789abcdef0123456789abcdef"`,
		`"name": "/acme/generic/edge/cloudflare/acme/tunnel-token"`,
		`"content": "<unknown>"`,
		`"apiToken": "[secret]"`,
		`"host": "vci.eudi.devel.example.com"`,
		`"provider": "urn:pulumi:devel::nexus-acme-cloudflare::pulumi:providers:cloudflare::provider-acme::provider-acme-id"`,
	}

	for _, line := range clean {
		assert.Empty(t, urngolden.FindSecrets([]byte(line)), line)
	}
}

func TestAssertNoSecretsReportsWithoutTheValue(t *testing.T) {
	f := newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.AssertNoSecrets(tb, []byte("{\n\"x\": \""+b64+"\"\n}")) }))
	assert.Contains(t, f.fatal, "line 2")
	assert.Contains(t, f.fatal, "base64")
	assert.NotContains(t, f.fatal, b64)
}
