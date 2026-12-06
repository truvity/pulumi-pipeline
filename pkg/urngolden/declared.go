package urngolden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Redacted is what a secret value is recorded as. A golden never holds a
// secret: not one the program marked secret, not an output the provider
// generates and not an input whose name says it is one (see Declared).
const Redacted = "[secret]"

// Unknown is what a value that is only known after the apply is recorded as.
const Unknown = "<unknown>"

type (
	// Resource is one resource registration as the program declared it: the
	// identity (URN, type, name, parent, provider), the options that a move of
	// the code must carry over and the inputs, with secrets redacted.
	Resource struct {
		URN                  string              `json:"urn"`
		Type                 string              `json:"type"`
		Name                 string              `json:"name"`
		Custom               bool                `json:"custom"`
		Parent               string              `json:"parent,omitempty"`
		Provider             string              `json:"provider,omitempty"`
		Protect              bool                `json:"protect"`
		RetainOnDelete       bool                `json:"retainOnDelete"`
		DeleteBeforeReplace  bool                `json:"deleteBeforeReplace"`
		Import               string              `json:"import,omitempty"`
		Version              string              `json:"version,omitempty"`
		Aliases              []string            `json:"aliases"`
		DependsOn            []string            `json:"dependsOn"`
		IgnoreChanges        []string            `json:"ignoreChanges"`
		ReplaceOnChanges     []string            `json:"replaceOnChanges"`
		AdditionalSecretOuts []string            `json:"additionalSecretOutputs"`
		PropertyDependencies map[string][]string `json:"propertyDependencies"`
		Inputs               map[string]any      `json:"inputs"`
	}

	// Invoke is one provider function call (a read) the program made.
	Invoke struct {
		Token    string         `json:"token"`
		Provider string         `json:"provider,omitempty"`
		Args     map[string]any `json:"args"`
	}

	// Document is what Declared returns, as JSON.
	Document struct {
		Count     int        `json:"count"`
		Resources []Resource `json:"resources"`
		Invokes   []Invoke   `json:"invokes"`
	}

	// Options is DeclaredWith's input.
	Options struct {
		// Project and Stack are the Pulumi project and stack; both are part
		// of every URN.
		Project, Stack string
		// Config is the stack configuration, key "<namespace>:<name>" to
		// the value as Pulumi hands it to the program (structured values as
		// JSON), as ConfigFromStackFile reads it from Pulumi.<stack>.yaml.
		Config map[string]string
		// SecretConfig are the keys of Config that are secrets: the program
		// reads them as secrets and they are recorded as Redacted.
		SecretConfig []string
		// Extra answers mock invokes first (Recorder.Extra); a token it does
		// not know falls through to AWSCall.
		Extra func(args pulumi.MockCallArgs) (resource.PropertyMap, bool)
		// State adds created-resource outputs after AWSState.
		State func(args pulumi.MockResourceArgs, state resource.PropertyMap)
	}

	declaredRecorder struct {
		inner   *Recorder
		project string
		stack   string

		mu      sync.Mutex
		records map[string]Resource
		invokes []Invoke
		dup     []string
		// taint holds every secret value the mock handed out or the program
		// marked secret; a string that is or contains one is Redacted wherever
		// it ends up.
		taint map[string]bool
	}
)

// Declared runs program under Pulumi mocks, as the given project and stack
// with the given config, and returns what it declared as deterministic JSON:
// for every registered resource its URN, type, name, parent, provider
// reference, the options that matter (aliases, retainOnDelete, protect,
// dependsOn, ignoreChanges, deleteBeforeReplace, import, replaceOnChanges),
// property dependencies and inputs, then every invoke, sorted by URN.
//
// Secrets are never recorded. A value marked secret, an input whose key
// matches /token|secret|password|key/i (other than one ending in Id, ID or
// Name), the outputs the mock gives a random resource, a private key or a
// secret-named invoke answer, and any string that contains one of those, is written as Redacted.
//
// No cloud call is made. The AWS SDK is not touched (use FakeAWS when the
// program itself calls AWS), and the AWS provider's reads are answered by
// AWSCall and AWSState.
func Declared(t testing.TB, project, stack string, config map[string]string, program pulumi.RunFunc) []byte {
	t.Helper()

	return DeclaredWith(t, Options{Project: project, Stack: stack, Config: config}, program)
}

// DeclaredWith is Declared with the full set of options.
func DeclaredWith(t testing.TB, opts Options, program pulumi.RunFunc) []byte {
	t.Helper()

	rec := &declaredRecorder{
		project: opts.Project,
		stack:   opts.Stack,
		records: map[string]Resource{},
		taint:   map[string]bool{},
	}

	rec.inner = &Recorder{
		Extra: AWSCall(opts.Extra),
		State: func(args pulumi.MockResourceArgs, state resource.PropertyMap) {
			AWSState(args, state)

			if opts.State != nil {
				opts.State(args, state)
			}

			rec.taintState(args.TypeToken, state)
		},
	}

	err := pulumi.RunErr(program, pulumi.WithMocks(opts.Project, opts.Stack, rec), func(ri *pulumi.RunInfo) {
		ri.Config = opts.Config
		ri.ConfigSecretKeys = opts.SecretConfig
	})
	if err != nil {
		t.Fatalf("program: %v", err)
	}

	if len(rec.dup) > 0 {
		t.Fatalf("the program declares %v twice", rec.dup)
	}

	urns := make([]string, 0, len(rec.records))
	for urn := range rec.records {
		urns = append(urns, urn)
	}

	sort.Strings(urns)

	doc := Document{Resources: make([]Resource, 0, len(urns)), Invokes: append([]Invoke{}, rec.invokes...)}
	for _, urn := range urns {
		doc.Resources = append(doc.Resources, rec.scrub(rec.records[urn]))
	}

	doc.Count = len(doc.Resources)

	for i := range doc.Invokes {
		doc.Invokes[i].Args = rec.scrubMap(doc.Invokes[i].Args)
	}

	sort.Slice(doc.Invokes, func(i, j int) bool { return invokeKey(doc.Invokes[i]) < invokeKey(doc.Invokes[j]) })

	raw, err := marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	return raw
}

func invokeKey(i Invoke) string {
	b, _ := json.Marshal(i)

	return string(b)
}

// marshal is the one encoding of a document: indented, no HTML escaping (the
// unknown marker reads as it is), newline at the end.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// NewResource implements pulumi.MockResourceMonitor.
func (r *declaredRecorder) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	res := Resource{
		Type:                 args.TypeToken,
		Name:                 args.Name,
		Custom:               args.Custom,
		Aliases:              []string{},
		DependsOn:            []string{},
		IgnoreChanges:        []string{},
		ReplaceOnChanges:     []string{},
		AdditionalSecretOuts: []string{},
		PropertyDependencies: map[string][]string{},
	}

	parent := ""

	if rpc := args.RegisterRPC; rpc != nil {
		parent = rpc.GetParent()
		res.Parent = parent
		res.Provider = rpc.GetProvider()
		res.Protect = rpc.GetProtect()
		res.RetainOnDelete = rpc.GetRetainOnDelete()
		res.DeleteBeforeReplace = rpc.GetDeleteBeforeReplace()
		res.Import = rpc.GetImportId()
		res.Version = rpc.GetVersion()
		res.DependsOn = sortedCopy(rpc.GetDependencies())
		res.IgnoreChanges = sortedCopy(rpc.GetIgnoreChanges())
		res.ReplaceOnChanges = sortedCopy(rpc.GetReplaceOnChanges())
		res.AdditionalSecretOuts = sortedCopy(rpc.GetAdditionalSecretOutputs())

		aliases := append([]string{}, rpc.GetAliasURNs()...)

		for _, alias := range rpc.GetAliases() {
			// Not alias.String(): protobuf text output is deliberately unstable.
			if spec := alias.GetSpec(); spec != nil {
				aliases = append(aliases, fmt.Sprintf("spec name=%q type=%q stack=%q project=%q noParent=%t parent=%q",
					spec.GetName(), spec.GetType(), spec.GetStack(), spec.GetProject(), spec.GetNoParent(), spec.GetParentUrn()))
			} else {
				aliases = append(aliases, "urn "+alias.GetUrn())
			}
		}

		res.Aliases = sortedCopy(aliases)

		for k, v := range rpc.GetPropertyDependencies() {
			res.PropertyDependencies[k] = sortedCopy(v.GetUrns())
		}
	}

	res.URN = r.urnOf(parent, args.TypeToken, args.Name)

	r.noteSecrets(args.Inputs)
	res.Inputs = renderMap(args.Inputs)

	r.mu.Lock()
	if _, ok := r.records[res.URN]; ok {
		r.dup = append(r.dup, res.URN)
	}

	r.records[res.URN] = res
	r.mu.Unlock()

	return r.inner.NewResource(args)
}

// Call implements pulumi.MockResourceMonitor.
func (r *declaredRecorder) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	r.noteSecrets(args.Args)

	r.mu.Lock()
	r.invokes = append(r.invokes, Invoke{Token: args.Token, Provider: args.Provider, Args: renderMap(args.Args)})
	r.mu.Unlock()

	out, err := r.inner.Call(args)
	if err == nil {
		r.noteNamedSecrets(out)
	}

	return out, err
}

// urnOf builds the URN the engine would give the resource: the parent's type
// chain, then the type, in the stack and project.
func (r *declaredRecorder) urnOf(parent, typ, name string) string {
	chain := typ

	if parent != "" {
		// urn:pulumi:<stack>::<project>::<chain>::<name>
		parts := strings.SplitN(parent, "::", 4)
		if len(parts) == 4 && parts[2] != stackType {
			chain = parts[2] + "$" + typ
		}
	}

	return fmt.Sprintf("urn:pulumi:%s::%s::%s::%s", r.stack, r.project, chain, name)
}

// taintState records the values a mock handed a resource as outputs that are
// secret by what the resource is: random bytes, private keys, and anything
// the mock stored under a secret-looking name.
func (r *declaredRecorder) taintState(typ string, state resource.PropertyMap) {
	r.mu.Lock()
	defer r.mu.Unlock()

	switch typ {
	case "random:index/randomBytes:RandomBytes", "random:index/randomPassword:RandomPassword", "random:index/randomString:RandomString":
		for _, k := range []string{"hex", "base64", "base64Std", "base64Url", "result"} {
			if v, ok := state[resource.PropertyKey(k)]; ok && v.IsString() {
				r.taint[v.StringValue()] = true
			}
		}
	case "tls:index/privateKey:PrivateKey":
		for _, k := range []string{"privateKeyPem", "privateKeyOpenssh", "privateKeyPemPkcs8"} {
			if v, ok := state[resource.PropertyKey(k)]; ok && v.IsString() {
				r.taint[v.StringValue()] = true
			}
		}
	}

}

// noteNamedSecrets taints the secret-named values of a mock's answer.
func (r *declaredRecorder) noteNamedSecrets(m resource.PropertyMap) {
	r.mu.Lock()
	defer r.mu.Unlock()

	collectNamed(m, r.taint)
}

// noteSecrets taints every value the program marked secret.
func (r *declaredRecorder) noteSecrets(m resource.PropertyMap) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, v := range m {
		collectMarked(v, false, r.taint)
	}
}

func collectMarked(v resource.PropertyValue, inSecret bool, out map[string]bool) {
	switch {
	case v.IsSecret():
		collectMarked(v.SecretValue().Element, true, out)
	case v.IsOutput():
		if o := v.OutputValue(); o.Known {
			collectMarked(o.Element, inSecret || o.Secret, out)
		}
	case v.IsString():
		if inSecret && len(v.StringValue()) >= minTaint {
			out[v.StringValue()] = true
		}
	case v.IsArray():
		for _, e := range v.ArrayValue() {
			collectMarked(e, inSecret, out)
		}
	case v.IsObject():
		for _, e := range v.ObjectValue() {
			collectMarked(e, inSecret, out)
		}
	}
}

func collectNamed(m resource.PropertyMap, out map[string]bool) {
	for k, v := range m {
		if SecretKey(string(k)) {
			collectMarked(v, true, out)

			continue
		}

		switch {
		case v.IsObject():
			collectNamed(v.ObjectValue(), out)
		case v.IsSecret():
			collectMarked(v, true, out)
		}
	}
}

// minTaint is the shortest secret value a string is scrubbed for: a shorter
// one ("true", "1") would redact innocent text.
const minTaint = 6

// scrub redacts, in a recorded resource, every string that holds a tainted
// secret value.
func (r *declaredRecorder) scrub(res Resource) Resource {
	res.Inputs = r.scrubMap(res.Inputs)

	return res
}

func (r *declaredRecorder) scrubMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = r.scrubValue(v)
	}

	return out
}

func (r *declaredRecorder) scrubValue(v any) any {
	switch x := v.(type) {
	case string:
		if x == Redacted {
			return x
		}

		for secret := range r.taint {
			if strings.Contains(x, secret) {
				return Redacted
			}
		}

		return x
	case map[string]any:
		return r.scrubMap(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = r.scrubValue(e)
		}

		return out
	default:
		return v
	}
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)

	return out
}

var (
	secretKeyRe = regexp.MustCompile(`(?i)token|secret|password|key`)
	// notSecretKeyRe names the keys that merely identify (keyId, tokenName).
	notSecretKeyRe = regexp.MustCompile(`(Id|ID|Ids|IDs|Name)$`)
)

// SecretKey reports whether an input called key is held to be a secret by its
// name: it matches /token|secret|password|key/i and does not end in Id, ID or
// Name.
func SecretKey(key string) bool {
	return secretKeyRe.MatchString(key) && !notSecretKeyRe.MatchString(key)
}

// renderMap renders a property map. A secret-named key is Redacted whatever
// its value.
func renderMap(m resource.PropertyMap) map[string]any {
	out := make(map[string]any, len(m))

	for k, v := range m {
		if SecretKey(string(k)) && !v.IsNull() {
			out[string(k)] = Redacted

			continue
		}

		out[string(k)] = renderValue(v)
	}

	return out
}

func renderValue(v resource.PropertyValue) any {
	switch {
	case v.IsNull():
		return nil
	case v.IsSecret():
		return Redacted
	case v.IsComputed():
		return Unknown
	case v.IsOutput():
		o := v.OutputValue()
		if !o.Known {
			return Unknown
		}

		if o.Secret {
			return Redacted
		}

		return renderValue(o.Element)
	case v.IsBool():
		return v.BoolValue()
	case v.IsNumber():
		return v.NumberValue()
	case v.IsString():
		return v.StringValue()
	case v.IsArray():
		out := make([]any, 0, len(v.ArrayValue()))
		for _, e := range v.ArrayValue() {
			out = append(out, renderValue(e))
		}

		return out
	case v.IsObject():
		return renderMap(v.ObjectValue())
	case v.IsAsset() || v.IsArchive():
		return map[string]any{"$assetOrArchive": v.String()}
	case v.IsResourceReference():
		return map[string]any{"$resourceRef": string(v.ResourceReferenceValue().URN)}
	default:
		return fmt.Sprintf("<%T>", v.V)
	}
}

// Parse reads a document Declared wrote.
func Parse(t testing.TB, raw []byte) Document {
	t.Helper()

	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse declared document: %v", err)
	}

	return doc
}

// Compare holds got (Declared's result) to the golden file at path. A secret
// in got fails the test (AssertNoSecrets) before anything is read or written.
// UPDATE_GOLDEN=1 rewrites the file; otherwise a difference names each
// resource ADDED, REMOVED or CHANGED by URN.
func Compare(t testing.TB, path string, got []byte) {
	t.Helper()

	AssertNoSecrets(t, got)

	if os.Getenv("UPDATE_GOLDEN") != "" {
		write(t, path, got)

		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (UPDATE_GOLDEN=1 writes it): %v", err)
	}

	if bytes.Equal(want, got) {
		return
	}

	diffDocuments(t, want, got)
	t.Fatalf("declared resources differ from %s (UPDATE_GOLDEN=1 rewrites it; a change that is not an intended new resource is a rename)", path)
}

func write(t testing.TB, path string, raw []byte) {
	t.Helper()

	AssertNoSecrets(t, raw)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// diffDocuments reports each resource and invoke that differs, by URN.
func diffDocuments(t testing.TB, want, got []byte) {
	t.Helper()

	index := func(raw []byte) (map[string]string, []string) {
		var doc Document
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse document: %v", err)
		}

		out := map[string]string{}

		for i := range doc.Resources {
			b, _ := json.Marshal(doc.Resources[i])
			out[doc.Resources[i].URN] = string(b)
		}

		invokes := make([]string, 0, len(doc.Invokes))
		for _, i := range doc.Invokes {
			invokes = append(invokes, invokeKey(i))
		}

		return out, invokes
	}

	w, wi := index(want)
	g, gi := index(got)

	for _, urn := range sortedKeys(w) {
		gv, ok := g[urn]

		switch {
		case !ok:
			t.Errorf("REMOVED %s", urn)
		case gv != w[urn]:
			t.Errorf("CHANGED %s\n  want %s\n  got  %s", urn, w[urn], gv)
		}
	}

	for _, urn := range sortedKeys(g) {
		if _, ok := w[urn]; !ok {
			t.Errorf("ADDED %s", urn)
		}
	}

	if strings.Join(wi, "\n") != strings.Join(gi, "\n") {
		t.Errorf("INVOKES differ:\n  want %v\n  got  %v", wi, gi)
	}
}

// CompareFrozen holds the resources of got that match to the frozen file at
// path. The frozen subset is the part of a stack that must never move: a
// tunnel, its secret, the token's parameter. Unlike Compare, UPDATE_GOLDEN
// does not rewrite it. A difference, or a missing file, fails with a message
// that starts "STOP: owner go", and only UPDATE_FROZEN=1 (to be run after the
// owner's go) rewrites the file.
func CompareFrozen(t testing.TB, path string, got []byte, match func(Resource) bool) {
	t.Helper()

	AssertNoSecrets(t, got)

	doc := Parse(t, got)
	subset := Document{Resources: []Resource{}, Invokes: []Invoke{}}

	for i := range doc.Resources {
		if match(doc.Resources[i]) {
			subset.Resources = append(subset.Resources, doc.Resources[i])
		}
	}

	subset.Count = len(subset.Resources)

	raw, err := marshal(subset)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	if os.Getenv("UPDATE_FROZEN") != "" {
		write(t, path, raw)

		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("STOP: owner go required to create the frozen file %s (UPDATE_FROZEN=1 writes it): %v", path, err)
	}

	if bytes.Equal(want, raw) {
		return
	}

	diffDocuments(t, want, raw)
	t.Fatalf("STOP: owner go required: the frozen resources (tunnel, secret, token parameter) differ from %s; "+
		"a change here replaces a live tunnel or rotates its token. Only UPDATE_FROZEN=1 rewrites this file, "+
		"and only after the owner's go", path)
}
