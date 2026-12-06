package urngolden

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"go.yaml.in/yaml/v3"
)

// SecretPlaceholder is what ConfigFromStackFile puts in place of a secure
// config value: a fixed string the program can parse (it matches no
// credential shape) and the golden then holds as Redacted.
const SecretPlaceholder = "placeholder-not-a-secret"

// ConfigFromStackFile reads the config of a checked-in Pulumi.<stack>.yaml as
// the program would see it: each "<namespace>:<name>" key of the config:
// block, a structured value as JSON, a scalar as its text. A `secure:` value
// (an encrypted secret) is replaced by SecretPlaceholder and its key is
// returned in secretKeys; the encrypted text is never read into the result.
// Keys without a namespace (none are config) are skipped.
func ConfigFromStackFile(t testing.TB, path string) (config map[string]string, secretKeys []string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read stack file: %v", err)
	}

	var file struct {
		Config map[string]any `yaml:"config"`
	}

	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	config = map[string]string{}

	for key, val := range file.Config {
		if !containsColon(key) {
			continue
		}

		if m, ok := val.(map[string]any); ok && len(m) == 1 {
			if _, secure := m["secure"]; secure {
				config[key] = SecretPlaceholder
				secretKeys = append(secretKeys, key)

				continue
			}
		}

		switch v := val.(type) {
		case string:
			config[key] = v
		case bool, int, int64, float64:
			config[key] = fmt.Sprint(v)
		default:
			b, err := json.Marshal(normalize(v))
			if err != nil {
				t.Fatalf("config %s: %v", key, err)
			}

			config[key] = string(b)
		}
	}

	return config, secretKeys
}

func containsColon(s string) bool {
	for _, c := range s {
		if c == ':' {
			return true
		}
	}

	return false
}

// normalize makes a decoded YAML value JSON-encodable (yaml.v3 yields
// map[string]any already; a nested map[any]any would not marshal).
func normalize(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[fmt.Sprint(k)] = normalize(e)
		}

		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalize(e)
		}

		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}

		return out
	default:
		return v
	}
}
