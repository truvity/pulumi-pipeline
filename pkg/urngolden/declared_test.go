package urngolden_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/truvity/pulumi-pipeline/pkg/urngolden"
)

// stopped is what fakeT.Fatalf unwinds with.
const tunnelURN = "urn:pulumi:devel::nexus-acme::acme:cloudflare:Tunnel$" +
	"cloudflare:index/zeroTrustTunnelCloudflared:ZeroTrustTunnelCloudflared::tunnel-devel-acme"

type stopped struct{}

// fakeT is a testing.TB that records failures instead of failing the test, so
// a test can assert that a helper stops the run and what it says.
type fakeT struct {
	testing.TB
	errors []string
	fatal  string
}

func newFakeT(t testing.TB) *fakeT { return &fakeT{TB: t} }

func (f *fakeT) Helper() {}

func (f *fakeT) Errorf(format string, args ...any) {
	f.errors = append(f.errors, sprintf(format, args...))
}

func (f *fakeT) Fatalf(format string, args ...any) {
	f.fatal = sprintf(format, args...)

	panic(stopped{})
}

// run calls fn and reports whether it stopped through Fatalf.
func (f *fakeT) run(fn func(t testing.TB)) (fatal bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(stopped); !ok {
				panic(r)
			}

			fatal = true
		}
	}()

	fn(f)

	return false
}

type decl struct{ pulumi.CustomResourceState }

type group struct{ pulumi.ResourceState }

// tunnelProgram has the shape of an edge tunnel: a named provider, a random
// secret, a component with a child, an aliased child, and an SSM-like
// parameter that carries a secret value. Every kind of value a golden must
// hold or hide is in it.
func tunnelProgram(ctx *pulumi.Context) error {
	var cf struct{ pulumi.ProviderResourceState }

	if err := ctx.RegisterResource("pulumi:providers:cloudflare", "provider-acme", pulumi.Map{
		"apiToken": pulumi.String("cf-test-token-value"),
	}, &cf); err != nil {
		return err
	}

	var aws struct{ pulumi.ProviderResourceState }

	if err := ctx.RegisterResource("pulumi:providers:aws", "provider-aws-devel", pulumi.Map{
		"region": pulumi.String("eu-central-1"),
	}, &aws); err != nil {
		return err
	}

	var random decl
	if err := ctx.RegisterResource("random:index/randomBytes:RandomBytes", "tunnel-secret-devel", pulumi.Map{
		"length": pulumi.Int(32),
	}, &random); err != nil {
		return err
	}

	var comp group
	if err := ctx.RegisterComponentResource("acme:cloudflare:Tunnel", "devel-acme", &comp); err != nil {
		return err
	}

	secretFrom := pulumi.ToSecret(pulumi.String("a-secret-set-by-the-program")).(pulumi.StringOutput)

	var tunnel decl
	if err := ctx.RegisterResource("cloudflare:index/zeroTrustTunnelCloudflared:ZeroTrustTunnelCloudflared", "tunnel-devel-acme", pulumi.Map{
		"accountId":    pulumi.String("0123456789abcdef0123456789abcdef"),
		"name":         pulumi.String("devel-acme"),
		"tunnelSecret": random.ID(), // an output of the random secret
	}, &tunnel, pulumi.Parent(&comp), pulumi.Provider(&cf), pulumi.DependsOn([]pulumi.Resource{&random}),
		pulumi.Aliases([]pulumi.Alias{{Name: pulumi.String("tunnel-old"), NoParent: pulumi.Bool(true)}}),
		pulumi.RetainOnDelete(true), pulumi.Protect(true),
		pulumi.IgnoreChanges([]string{"tunnelSecret"}), pulumi.DeleteBeforeReplace(true)); err != nil {
		return err
	}

	var param decl

	return ctx.RegisterResource("aws:ssm/parameter:Parameter", "ssm-edge-tunnel-token-devel-acme", pulumi.Map{
		"name":      pulumi.String("/acme/generic/edge/tunnel-token"),
		"type":      pulumi.String("SecureString"),
		"keyId":     pulumi.String("alias/generic/data"),
		"overwrite": pulumi.Bool(true),
		"value":     secretFrom,
		"label":     secretFrom,
	}, &param, pulumi.Provider(&aws))
}

func declared(t *testing.T) []byte {
	t.Helper()

	return urngolden.Declared(t, "nexus-acme", "devel", map[string]string{}, tunnelProgram)
}

func TestDeclaredRecordsIdentityAndOptions(t *testing.T) {
	doc := urngolden.Parse(t, declared(t))

	byName := map[string]urngolden.Resource{}
	for _, r := range doc.Resources {
		byName[r.Name] = r
	}

	require.Equal(t, 6, doc.Count)

	tun := byName["tunnel-devel-acme"]
	assert.Equal(t, tunnelURN, tun.URN)
	assert.Equal(t, "urn:pulumi:devel::nexus-acme::acme:cloudflare:Tunnel::devel-acme", tun.Parent)
	assert.True(t, tun.RetainOnDelete)
	assert.True(t, tun.Protect)
	assert.True(t, tun.DeleteBeforeReplace)
	assert.Equal(t, []string{"tunnelSecret"}, tun.IgnoreChanges)
	assert.Len(t, tun.DependsOn, 1)
	assert.Contains(t, tun.DependsOn[0], "tunnel-secret-devel")

	// Arch condition 2: the alias is in the record, so a later swap of the
	// code can prove it kept the URN.
	require.Len(t, tun.Aliases, 1)
	assert.Contains(t, tun.Aliases[0], `name="tunnel-old"`)
	assert.Contains(t, tun.Aliases[0], "noParent=true")

	assert.Equal(t, "0123456789abcdef0123456789abcdef", tun.Inputs["accountId"])
	assert.Equal(t, "devel-acme", tun.Inputs["name"])

	param := byName["ssm-edge-tunnel-token-devel-acme"]
	assert.Contains(t, param.Provider, "provider-aws-devel")
	assert.Equal(t, "alias/generic/data", param.Inputs["keyId"], "an id is not a secret")
	assert.Equal(t, "/acme/generic/edge/tunnel-token", param.Inputs["name"])
}

func TestDeclaredIsDeterministic(t *testing.T) {
	first := declared(t)

	for range 5 {
		assert.Equal(t, string(first), string(declared(t)))
	}
}

// Arch condition 1: nothing secret is ever in the document.
func TestDeclaredRedactsSecrets(t *testing.T) {
	raw := string(declared(t))

	doc := urngolden.Parse(t, []byte(raw))
	byName := map[string]urngolden.Resource{}

	for _, r := range doc.Resources {
		byName[r.Name] = r
	}

	// (a) an input the program marked secret.
	assert.Equal(t, urngolden.Redacted, byName["ssm-edge-tunnel-token-devel-acme"].Inputs["value"])
	// A secret value that is reused under another key is hidden too.
	assert.Equal(t, urngolden.Redacted, byName["ssm-edge-tunnel-token-devel-acme"].Inputs["label"])
	// By name: a provider token and a tunnel secret.
	assert.Equal(t, urngolden.Redacted, byName["provider-acme"].Inputs["apiToken"])
	assert.Equal(t, urngolden.Redacted, byName["tunnel-devel-acme"].Inputs["tunnelSecret"])

	for _, leaked := range []string{"a-secret-set-by-the-program", "cf-test-token-value"} {
		assert.NotContains(t, raw, leaked)
	}

	// What the mock generates for a random_bytes is secret by type.
	assert.NotContains(t, raw, "abababab")
	assert.Empty(t, urngolden.FindSecrets([]byte(raw)))
	urngolden.AssertNoSecrets(t, []byte(raw))
}

func TestDeclaredRedactsSecretConfig(t *testing.T) {
	program := func(ctx *pulumi.Context) error {
		var res decl

		return ctx.RegisterResource("acme:index:Thing", "thing", pulumi.Map{
			"note":   pulumi.String("visible"),
			"gate":   pulumiConfigSecret(ctx, "acme:gateExpr"),
			"public": pulumi.String(pulumiConfig(ctx, "acme:region")),
		}, &res)
	}

	raw := urngolden.DeclaredWith(t, urngolden.Options{
		Project:      "acme",
		Stack:        "zones",
		Config:       map[string]string{"acme:gateExpr": urngolden.SecretPlaceholder, "acme:region": "eu"},
		SecretConfig: []string{"acme:gateExpr"},
	}, program)

	doc := urngolden.Parse(t, raw)
	require.Len(t, doc.Resources, 1)
	assert.Equal(t, urngolden.Redacted, doc.Resources[0].Inputs["gate"])
	assert.Equal(t, "eu", doc.Resources[0].Inputs["public"])
	assert.NotContains(t, string(raw), urngolden.SecretPlaceholder)
}

func TestSecretKey(t *testing.T) {
	for _, k := range []string{"apiToken", "tunnelSecret", "password", "secretString", "privateKeyPem", "token", "Key"} {
		assert.True(t, urngolden.SecretKey(k), k)
	}

	for _, k := range []string{"keyId", "kmsKeyId", "keyName", "accountId", "name", "value", "length", "tokenName", "secretID"} {
		assert.False(t, urngolden.SecretKey(k), k)
	}
}

func TestCompareWritesAndDiffs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "testdata", "declared-devel.json")
	got := declared(t)

	// A missing golden stops the run.
	f := newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.Compare(tb, path, got) }))
	assert.Contains(t, f.fatal, "UPDATE_GOLDEN=1")

	t.Setenv("UPDATE_GOLDEN", "1")
	urngolden.Compare(t, path, got)
	t.Setenv("UPDATE_GOLDEN", "")

	urngolden.Compare(t, path, got)

	// A resource that is renamed is a REMOVED and an ADDED.
	changed := []byte(strings.ReplaceAll(string(got), "tunnel-devel-acme", "tunnel-devel-renamed"))
	f = newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.Compare(tb, path, changed) }))

	joined := strings.Join(f.errors, "\n")
	assert.Contains(t, joined, "REMOVED "+tunnelURN)
	assert.Contains(t, joined, "ADDED")
}

func TestCompareRefusesToWriteASecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "declared.json")
	leaky := []byte(`{"resources":[{"inputs":{"x":"-----BEGIN PRIVATE KEY-----"}}]}`)

	t.Setenv("UPDATE_GOLDEN", "1")

	f := newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.Compare(tb, path, leaky) }))
	assert.Contains(t, f.fatal, "secret")

	_, err := os.Stat(path)
	assert.True(t, os.IsNotExist(err), "a leaky golden must not be written")
}

func isTunnelRecord(r urngolden.Resource) bool {
	return strings.HasPrefix(r.Name, "tunnel-") || strings.HasPrefix(r.Name, "ssm-edge-tunnel-token-")
}

func TestCompareFrozen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "frozen-devel.json")
	got := declared(t)

	// Missing: STOP, and UPDATE_GOLDEN does not create it.
	t.Setenv("UPDATE_GOLDEN", "1")

	f := newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.CompareFrozen(tb, path, got, isTunnelRecord) }))
	assert.True(t, strings.HasPrefix(f.fatal, "STOP: owner go"), f.fatal)

	t.Setenv("UPDATE_GOLDEN", "")
	t.Setenv("UPDATE_FROZEN", "1")
	urngolden.CompareFrozen(t, path, got, isTunnelRecord)
	t.Setenv("UPDATE_FROZEN", "")

	frozen := urngolden.Parse(t, mustRead(t, path))
	require.Equal(t, 3, frozen.Count, "tunnel-secret-devel, tunnel-devel-acme and the token parameter")

	urngolden.CompareFrozen(t, path, got, isTunnelRecord)

	// A change inside the frozen subset: STOP, and UPDATE_GOLDEN=1 does not
	// rewrite it.
	changed := []byte(strings.ReplaceAll(string(got), `"devel-acme"`, `"devel-acme-2"`))

	t.Setenv("UPDATE_GOLDEN", "1")

	f = newFakeT(t)
	assert.True(t, f.run(func(tb testing.TB) { urngolden.CompareFrozen(tb, path, changed, isTunnelRecord) }))
	assert.True(t, strings.HasPrefix(f.fatal, "STOP: owner go"), f.fatal)
	assert.Contains(t, strings.Join(f.errors, "\n"), "CHANGED")

	again := urngolden.Parse(t, mustRead(t, path))
	assert.Equal(t, frozen, again, "UPDATE_GOLDEN must not rewrite the frozen file")

	// A change outside the subset is not a STOP.
	t.Setenv("UPDATE_GOLDEN", "")
	outside := []byte(strings.ReplaceAll(string(got), `"eu-central-1"`, `"eu-west-1"`))
	urngolden.CompareFrozen(t, path, outside, isTunnelRecord)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()

	b, err := os.ReadFile(path)
	require.NoError(t, err)

	return b
}

func TestConfigFromStackFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Pulumi.devel.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`secretsprovider: awskms://alias/x
config:
  aws:region: eu-central-1
  acme:hosts:
    - a.example.com
    - b.example.com
  acme:adopt:
    a.example.com: 00/11
  acme:flag: true
  acme:gate:
    secure: AAABBBCCCdddEEEfffGGGhhhIIIjjjKKKlllMMMnnnOOOpppQQQrrrSSStttUUU
encryptedkey: AQICAHhNwusLXUs
`), 0o600))

	cfg, secrets := urngolden.ConfigFromStackFile(t, path)

	assert.Equal(t, "eu-central-1", cfg["aws:region"])
	assert.Equal(t, `["a.example.com","b.example.com"]`, cfg["acme:hosts"])
	assert.Equal(t, `{"a.example.com":"00/11"}`, cfg["acme:adopt"])
	assert.Equal(t, "true", cfg["acme:flag"])
	assert.Equal(t, urngolden.SecretPlaceholder, cfg["acme:gate"])
	assert.Equal(t, []string{"acme:gate"}, secrets)
	assert.Empty(t, urngolden.FindSecrets([]byte(strings.Join(mapValues(cfg), "\n"))))
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}

	return out
}

func pulumiConfig(ctx *pulumi.Context, key string) string {
	v, _ := ctx.GetConfig(key)

	return v
}

func pulumiConfigSecret(ctx *pulumi.Context, key string) pulumi.StringOutput {
	v, _ := ctx.GetConfig(key)

	return pulumi.ToSecret(pulumi.String(v)).(pulumi.StringOutput)
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

type randomBytes struct {
	pulumi.CustomResourceState

	Base64 pulumi.StringOutput `pulumi:"base64"`
	Hex    pulumi.StringOutput `pulumi:"hex"`
}

// What a provider generates for a random resource is secret by the type of
// the resource, wherever the program passes it, under any key and inside any
// string.
func TestDeclaredRedactsRandomOutputsWhereverTheyGo(t *testing.T) {
	program := func(ctx *pulumi.Context) error {
		var rnd randomBytes
		if err := ctx.RegisterResource("random:index/randomBytes:RandomBytes", "tunnel-secret-x", pulumi.Map{
			"length": pulumi.Int(32),
		}, &rnd); err != nil {
			return err
		}

		var res decl

		return ctx.RegisterResource("acme:index:Thing", "thing", pulumi.Map{
			"payload":  rnd.Base64,
			"embedded": pulumi.Sprintf("prefix-%s-suffix", rnd.Hex),
			"nested":   pulumi.Map{"inner": rnd.Hex},
			"plain":    pulumi.String("visible"),
		}, &res)
	}

	raw := urngolden.Declared(t, "acme", "devel", nil, program)
	doc := urngolden.Parse(t, raw)

	var thing urngolden.Resource

	for _, r := range doc.Resources {
		if r.Name == "thing" {
			thing = r
		}
	}

	assert.Equal(t, urngolden.Redacted, thing.Inputs["payload"])
	assert.Equal(t, urngolden.Redacted, thing.Inputs["embedded"])
	assert.Equal(t, map[string]any{"inner": urngolden.Redacted}, thing.Inputs["nested"])
	assert.Equal(t, "visible", thing.Inputs["plain"])
	assert.Empty(t, urngolden.FindSecrets(raw))
}
