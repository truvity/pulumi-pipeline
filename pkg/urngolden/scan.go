package urngolden

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

type (
	// Finding is one secret-shaped string FindSecrets saw. Sample is cut to
	// the first characters so that a report never carries the secret itself.
	Finding struct {
		Kind   string
		Sample string
		Line   int
	}

	shape struct {
		kind string
		re   *regexp.Regexp
		// ok, when set, narrows a match (a long run of letters is not a key).
		ok func(match string) bool
	}
)

var shapes = []shape{
	{kind: "PEM block", re: regexp.MustCompile(`-----BEGIN [A-Z0-9 ]+-----`)},
	{kind: "JWT", re: regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`)},
	{
		kind: "dotted token a.b.c",
		re:   regexp.MustCompile(`[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}`),
		ok:   mixed,
	},
	{kind: "Cloudflare token", re: regexp.MustCompile(`\bcf[a-z]{2}_[A-Za-z0-9]{20,}`)},
	{
		// The classic API token: 40 characters of letters, digits, - and _.
		kind: "Cloudflare API token (40 chars)",
		re:   regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])([A-Za-z0-9_-]{40})(?:$|[^A-Za-z0-9_-])`),
		ok:   mixed,
	},
	{kind: "Cloudflare global key (37 hex)", re: regexp.MustCompile(`(?:^|[^0-9A-Za-z])([0-9a-f]{37})(?:$|[^0-9A-Za-z])`)},
	{kind: "AWS access key", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{kind: "bearer credential", re: regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	{kind: "hex blob (64+ chars)", re: regexp.MustCompile(`[0-9a-fA-F]{64,}`)},
	{
		kind: "base64 blob (32+ chars)",
		re:   regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`),
		ok:   func(m string) bool { return mixed(m) || strings.HasSuffix(m, "=") },
	},
}

// mixed reports whether s has an upper case letter, a lower case letter and a
// digit: what a random credential has and an identifier (a type token, a
// host name, a hex id) almost never has all three of.
func mixed(s string) bool {
	var upper, lower, digit bool

	for _, c := range s {
		switch {
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		}
	}

	return upper && lower && digit
}

// FindSecrets scans raw for secret-shaped strings: PEM blocks, JWTs and other
// dotted tokens, Cloudflare token shapes, AWS access keys, bearer
// credentials, hex blobs of 64 or more characters and base64 blobs of 32 or
// more characters. A golden holds none of them (they are Redacted); a hit
// means a secret slipped past the redaction.
func FindSecrets(raw []byte) []Finding {
	var out []Finding

	for n, line := range strings.Split(string(raw), "\n") {
		for _, s := range shapes {
			for _, m := range s.re.FindAllStringSubmatch(line, -1) {
				match := m[len(m)-1]
				if len(m) == 1 {
					match = m[0]
				}

				if s.ok != nil && !s.ok(match) {
					continue
				}

				out = append(out, Finding{Kind: s.kind, Sample: sample(match), Line: n + 1})
			}
		}
	}

	return out
}

func sample(s string) string {
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}

	return s[:4] + "..."
}

// AssertNoSecrets fails the test if raw holds a secret-shaped string
// (FindSecrets). The report names the kind and line and the first four
// characters, never the value. Compare, CompareFrozen and the writers call it
// on every golden; a vendor test may call it on any other file it writes.
func AssertNoSecrets(t testing.TB, raw []byte) {
	t.Helper()

	found := FindSecrets(raw)
	if len(found) == 0 {
		return
	}

	var b strings.Builder
	for _, f := range found {
		fmt.Fprintf(&b, "\n  line %d: %s (%s)", f.Line, f.Kind, f.Sample)
	}

	t.Fatalf("a golden must hold no secret, found %d secret-shaped value(s):%s\n"+
		"mark the input secret, or name it like one (token, secret, password, key) so it is recorded as %q",
		len(found), b.String(), Redacted)
}
