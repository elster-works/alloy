// Package spectest keeps the server honest against api/openapi.yaml.
//
// It loads the OpenAPI document once per test binary, indexes its
// operations, compares a router's registered routes with them, and validates
// recorded responses (status, Content-Type, JSON Schema 2020-12 body, error
// codes) and request fixtures against the declared contract.
//
// Only tests import this package; it must stay out of the production binary,
// which is why its YAML and JSON Schema dependencies are allowed here.
//
// A handler test reads:
//
//	res := client.Get("/api/v1/clips/" + id).Expect(t, 200)
//	spectest.Check(t, res, "getClip")
package spectest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

// SpecFile is the spec's path relative to the repository root.
const SpecFile = "api/openapi.yaml"

// docURL is the base URL the document is registered under in the JSON
// Schema compiler, so `#/components/schemas/X` refs resolve inside it.
const docURL = "file:///openapi.yaml"

var methods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// Security is the session requirement of an operation, in one of the three
// forms api/README.md allows.
type Security int

const (
	// SecurityUnknown means the operation's `security` is missing or is not
	// one of the documented forms.
	SecurityUnknown Security = iota
	// SecurityPublic is `security: []`: the session is never looked at.
	SecurityPublic
	// SecurityOptional is `security: [{}, {sessionCookie: []}]`.
	SecurityOptional
	// SecurityRequired is `security: [{sessionCookie: []}]`.
	SecurityRequired
)

func (s Security) String() string {
	switch s {
	case SecurityPublic:
		return "public"
	case SecurityOptional:
		return "optional-session"
	case SecurityRequired:
		return "required-session"
	}
	return "unknown"
}

// Operation is one operation of the spec's `paths`.
type Operation struct {
	ID string
	// Method is upper case, as in httpx.Route.
	Method string
	// Path is the spec path, e.g. /clips/{clipId}.
	Path string
	// FullPath is Path with the server prefix, e.g. /api/v1/clips/{clipId}.
	FullPath string
	Tags     []string
	// Statuses are the declared response keys, sorted ("200", "4XX",
	// "default").
	Statuses     []string
	Security     Security
	RequiredRole string // x-required-role
	BrowseGated  bool   // x-browse-gated
	RateLimit    string // x-rate-limit
	// ErrorCodes is x-error-codes: status → operation-specific codes.
	ErrorCodes map[string][]string

	ptr string // JSON pointer of the operation object
}

// Spec is a parsed OpenAPI document.
type Spec struct {
	doc    map[string]any
	prefix string
	ops    []*Operation
	byID   map[string]*Operation
	// problems found while indexing (duplicate or missing operation ids);
	// reported by the spec's own tests rather than failing the load.
	indexProblems []string
	formats       []string

	mu        sync.Mutex
	compilers map[bool]*jsonschema.Compiler // keyed by strict URI validation
}

var repositorySpec = sync.OnceValues(func() (*Spec, error) {
	path, err := findSpec()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	spec, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return spec, nil
})

// Load returns the repository's spec, parsed once per test binary.
func Load(t testing.TB) *Spec {
	t.Helper()
	spec, err := repositorySpec()
	if err != nil {
		t.Fatalf("spectest: %v", err)
	}
	return spec
}

func findSpec() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("working directory: %w", err)
	}
	start := dir
	for {
		candidate := filepath.Join(dir, filepath.FromSlash(SpecFile))
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%s not found in %s or any parent directory", SpecFile, start)
		}
		dir = parent
	}
}

// Parse parses an OpenAPI 3.1 document (YAML or JSON) and indexes its
// operations. Local `$ref`s are resolved on use; external refs are not
// supported.
func Parse(data []byte) (*Spec, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	value, err := fromYAML(&root)
	if err != nil {
		return nil, fmt.Errorf("parse yaml: %w", err)
	}
	doc, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("document is not a mapping")
	}
	if v, _ := doc["openapi"].(string); !strings.HasPrefix(v, "3.1") {
		return nil, fmt.Errorf("openapi version %q, want 3.1.x", v)
	}
	s := &Spec{doc: doc, byID: map[string]*Operation{}, compilers: map[bool]*jsonschema.Compiler{}}
	if servers, _ := doc["servers"].([]any); len(servers) > 0 {
		if server, _ := servers[0].(map[string]any); server != nil {
			url, _ := server["url"].(string)
			s.prefix = strings.TrimSuffix(url, "/")
		}
	}
	if err := s.index(); err != nil {
		return nil, err
	}
	s.formats = collectFormats(doc)
	return s, nil
}

// Operations lists the operations of `paths`, sorted by operation id.
// Outgoing webhooks are not operations the server answers and are left out.
func (s *Spec) Operations() []*Operation {
	return append([]*Operation{}, s.ops...)
}

// Operation looks up an operation by id.
func (s *Spec) Operation(id string) (*Operation, bool) {
	op, ok := s.byID[id]
	return op, ok
}

func (s *Spec) index() error {
	paths, _ := s.doc["paths"].(map[string]any)
	if paths == nil {
		return errors.New("document has no paths")
	}
	rootSecurity, hasRootSecurity := s.doc["security"]
	for _, path := range sortedKeys(paths) {
		itemPtr, item, err := s.deref("/paths/"+escape(path), paths[path])
		if err != nil {
			return err
		}
		itemMap, _ := item.(map[string]any)
		for _, method := range methods {
			raw, ok := itemMap[method].(map[string]any)
			if !ok {
				continue
			}
			op := &Operation{
				Method:   strings.ToUpper(method),
				Path:     path,
				FullPath: s.prefix + path,
				ptr:      itemPtr + "/" + method,
			}
			op.ID, _ = raw["operationId"].(string)
			for _, tag := range asSlice(raw["tags"]) {
				if name, ok := tag.(string); ok {
					op.Tags = append(op.Tags, name)
				}
			}
			responses, _ := raw["responses"].(map[string]any)
			op.Statuses = sortedKeys(responses)
			if security, ok := raw["security"]; ok {
				op.Security = parseSecurity(security)
			} else if hasRootSecurity {
				op.Security = parseSecurity(rootSecurity)
			}
			op.RequiredRole, _ = raw["x-required-role"].(string)
			op.BrowseGated, _ = raw["x-browse-gated"].(bool)
			op.RateLimit, _ = raw["x-rate-limit"].(string)
			if codes, ok := raw["x-error-codes"].(map[string]any); ok {
				op.ErrorCodes = map[string][]string{}
				for status, list := range codes {
					for _, code := range asSlice(list) {
						if c, ok := code.(string); ok {
							op.ErrorCodes[status] = append(op.ErrorCodes[status], c)
						}
					}
				}
			}

			switch {
			case op.ID == "":
				s.indexProblems = append(s.indexProblems,
					fmt.Sprintf("%s %s has no operationId", op.Method, op.Path))
				continue
			case s.byID[op.ID] != nil:
				prev := s.byID[op.ID]
				s.indexProblems = append(s.indexProblems,
					fmt.Sprintf("operationId %q is used by %s %s and %s %s",
						op.ID, prev.Method, prev.Path, op.Method, op.Path))
				continue
			}
			s.byID[op.ID] = op
			s.ops = append(s.ops, op)
		}
	}
	sort.Slice(s.ops, func(i, j int) bool { return s.ops[i].ID < s.ops[j].ID })
	return nil
}

func parseSecurity(v any) Security {
	list, ok := v.([]any)
	if !ok {
		return SecurityUnknown
	}
	if len(list) == 0 {
		return SecurityPublic
	}
	empty, named := 0, 0
	for _, item := range list {
		req, ok := item.(map[string]any)
		if !ok {
			return SecurityUnknown
		}
		if len(req) == 0 {
			empty++
		} else {
			named++
		}
	}
	switch {
	case empty == 0 && named > 0:
		return SecurityRequired
	case empty == 1 && named > 0:
		return SecurityOptional
	}
	return SecurityUnknown
}

// deref follows local `$ref`s starting at v (found at JSON pointer ptr) and
// returns the pointer and value of the final target.
func (s *Spec) deref(ptr string, v any) (string, any, error) {
	for hops := 0; ; hops++ {
		m, ok := v.(map[string]any)
		if !ok {
			return ptr, v, nil
		}
		ref, ok := m["$ref"].(string)
		if !ok {
			return ptr, v, nil
		}
		if hops == 32 {
			return "", nil, fmt.Errorf("$ref cycle at %s", ptr)
		}
		target, err := s.lookup(ref)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", ptr, err)
		}
		ptr, v = strings.TrimPrefix(ref, "#"), target
	}
}

// lookup resolves a local reference such as "#/components/schemas/Clip".
func (s *Spec) lookup(ref string) (any, error) {
	if !strings.HasPrefix(ref, "#") {
		return nil, fmt.Errorf("$ref %q is not local", ref)
	}
	pointer := strings.TrimPrefix(ref, "#")
	var cur any = s.doc
	if pointer == "" {
		return cur, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("$ref %q: not a JSON pointer", ref)
	}
	for _, token := range strings.Split(pointer[1:], "/") {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, fmt.Errorf("$ref %q does not resolve (no %q)", ref, token)
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(node) {
				return nil, fmt.Errorf("$ref %q does not resolve (bad index %q)", ref, token)
			}
			cur = node[i]
		default:
			return nil, fmt.Errorf("$ref %q does not resolve (%q is not a container)", ref, token)
		}
	}
	return cur, nil
}

// fromYAML converts a YAML node tree to the value shapes the JSON Schema
// validator works on: map[string]any, []any, string, bool, nil and
// json.Number. Timestamps stay strings, as they would in JSON.
func fromYAML(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, errors.New("empty document")
		}
		return fromYAML(n.Content[0])
	case yaml.AliasNode:
		return fromYAML(n.Alias)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, child := range n.Content {
			v, err := fromYAML(child)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: non-scalar mapping key", key.Line)
			}
			if _, dup := out[key.Value]; dup {
				return nil, fmt.Errorf("line %d: duplicate key %q", key.Line, key.Value)
			}
			v, err := fromYAML(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[key.Value] = v
		}
		return out, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			return nil, nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, fmt.Errorf("line %d: %w", n.Line, err)
			}
			return b, nil
		case "!!int":
			var i int64
			if err := n.Decode(&i); err != nil {
				return nil, fmt.Errorf("line %d: %w", n.Line, err)
			}
			return json.Number(strconv.FormatInt(i, 10)), nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d: %w", n.Line, err)
			}
			encoded, err := json.Marshal(f)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v is not a JSON number", n.Line, n.Value)
			}
			return json.Number(encoded), nil
		default:
			return n.Value, nil
		}
	}
	return nil, fmt.Errorf("line %d: unsupported yaml node", n.Line)
}

// collectFormats lists every `format` value used in the document, so the
// compiler can turn assertions off for all but date-time and uuid.
func collectFormats(v any) []string {
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch node := v.(type) {
		case map[string]any:
			if f, ok := node["format"].(string); ok {
				seen[f] = true
			}
			for _, child := range node {
				walk(child)
			}
		case []any:
			for _, child := range node {
				walk(child)
			}
		}
	}
	walk(v)
	return sortedKeys(seen)
}

func escape(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
