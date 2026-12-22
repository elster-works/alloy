package spectest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// wildcard matches a ServeMux path wildcard; `{name...}` and `{name}` are
// the same template parameter, and `{$}` only anchors the end.
var wildcard = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)(\.\.\.)?\}`)

// NormalizePath turns a ServeMux pattern path or a spec path into one
// comparable form: `{name...}` becomes `{name}` and `{$}` is dropped.
func NormalizePath(path string) string {
	path = strings.ReplaceAll(path, "{$}", "")
	return wildcard.ReplaceAllString(path, "{$1}")
}

func routeKey(method, path string) string {
	return strings.ToUpper(method) + " " + NormalizePath(path)
}

// routePath is the full path of a registered route: its ServeMux pattern
// without the method.
func routePath(r httpx.Route) string {
	pattern := r.Pattern
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		pattern = strings.TrimSpace(pattern[i+1:])
	}
	if pattern == "" {
		pattern = r.Path
	}
	return pattern
}

// RoutesNotInSpec lists the registered routes with an operation id that the
// spec lacks, or that it declares under another method or path, one line per
// route, sorted.
func (s *Spec) RoutesNotInSpec(routes []httpx.Route) []string {
	var out []string
	for _, r := range routes {
		if r.OperationID == "" {
			continue
		}
		got := routeKey(r.Method, routePath(r))
		op, ok := s.byID[r.OperationID]
		if !ok {
			out = append(out, fmt.Sprintf("%s: %s is not in the spec", r.OperationID, got))
			continue
		}
		if want := routeKey(op.Method, op.FullPath); got != want {
			out = append(out, fmt.Sprintf("%s: registered as %s, spec has %s", r.OperationID, got, want))
		}
	}
	sort.Strings(out)
	return out
}

// Uncovered lists every missing operation.
func (s *Spec) Uncovered(routes []httpx.Route) []string {
	registered := map[string]bool{}
	for _, r := range routes {
		registered[r.OperationID] = true
	}
	var out []string
	for _, op := range s.ops {
		if !registered[op.ID] {
			out = append(out, fmt.Sprintf("%s: %s %s is not registered", op.ID, op.Method, op.FullPath))
		}
	}
	sort.Strings(out)
	return out
}

// AssertRoutesInSpec fails the test when a registered route with an
// operation id is missing from the spec or registered under a different
// method or path.
func AssertRoutesInSpec(t testing.TB, routes []httpx.Route) {
	t.Helper()
	if problems := Load(t).RoutesNotInSpec(routes); len(problems) > 0 {
		t.Errorf("%d registered route(s) disagree with api/openapi.yaml:\n  %s",
			len(problems), strings.Join(problems, "\n  "))
	}
}

// AssertSpecCovered requires a registered route for every operation.
func AssertSpecCovered(t testing.TB, routes []httpx.Route) {
	t.Helper()
	if problems := Load(t).Uncovered(routes); len(problems) > 0 {
		t.Errorf("route coverage of api/openapi.yaml (%d problem(s)):\n  %s",
			len(problems), strings.Join(problems, "\n  "))
	}
}
