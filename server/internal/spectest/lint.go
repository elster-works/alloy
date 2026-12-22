package spectest

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The checks below keep the spec itself usable by this package. They return
// problems instead of failing so the package's tests can list all of them.

// operationIDProblems reports operations without an id and duplicate ids.
func (s *Spec) operationIDProblems() []string {
	return slices.Clone(s.indexProblems)
}

// refProblems reports every `$ref` that is not local or does not resolve.
func (s *Spec) refProblems() []string {
	var out []string
	var walk func(ptr string, v any)
	walk = func(ptr string, v any) {
		switch node := v.(type) {
		case map[string]any:
			if ref, ok := node["$ref"].(string); ok {
				if _, err := s.lookup(ref); err != nil {
					out = append(out, fmt.Sprintf("%s: %v", ptr, err))
				}
			}
			for _, key := range sortedKeys(node) {
				walk(ptr+"/"+escape(key), node[key])
			}
		case []any:
			for i, child := range node {
				walk(fmt.Sprintf("%s/%d", ptr, i), child)
			}
		}
	}
	walk("", s.doc)
	return out
}

// schemaProblems compiles every schema the document declares.
func (s *Spec) schemaProblems() []string {
	var out []string
	for _, ptr := range s.schemaPointers() {
		if _, err := s.schemaAt(ptr); err != nil {
			out = append(out, strings.ReplaceAll(err.Error(), "\n", "\n    "))
		}
	}
	return out
}

// responseProblems reports operations without a 2xx/3xx response and
// x-error-codes entries that break the README's rules: every status in the
// map is a declared response, and generic codes are never listed.
func (s *Spec) responseProblems() []string {
	var out []string
	for _, op := range s.ops {
		success := false
		for _, key := range op.Statuses {
			if key != "" && (key[0] == '2' || key[0] == '3') {
				success = true
			}
		}
		if !success {
			out = append(out, fmt.Sprintf("%s: no 2xx or 3xx response", op.ID))
		}
		for status, codes := range op.ErrorCodes {
			if !slices.Contains(op.Statuses, status) {
				out = append(out, fmt.Sprintf("%s: x-error-codes lists status %s, which is not a declared response", op.ID, status))
			}
			n, err := strconv.Atoi(status)
			if err != nil {
				out = append(out, fmt.Sprintf("%s: x-error-codes key %q is not a status code", op.ID, status))
				continue
			}
			for _, code := range codes {
				if slices.Contains(GenericErrorCodes[n], code) {
					out = append(out, fmt.Sprintf("%s: x-error-codes %s lists generic code %q", op.ID, status, code))
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// securityProblems reports operations whose access declarations are not in the
// documented form or contradict each other or the declared responses.
func (s *Spec) securityProblems() []string {
	var out []string
	add := func(op *Operation, format string, args ...any) {
		out = append(out, op.ID+": "+fmt.Sprintf(format, args...))
	}
	for _, op := range s.ops {
		access := op.Access
		if op.Security == SecurityUnknown {
			add(op, "security is missing or not one of the forms in api/README.md")
			continue
		}
		if len(access.Permissions) > 0 && !access.Required {
			add(op, "x-permissions on an operation that does not require a session")
		}
		if op.BrowseGated != (len(access.BrowsePermissions) > 0) {
			add(op, "x-browse-gated and x-browse-permissions must appear together")
		}
		if op.BrowseGated && !(access.Cookie && access.Bearer) {
			add(op, "x-browse-gated, but security does not list both credentials")
		}

		key, declares401 := statusKey(op.Statuses, http.StatusUnauthorized)
		switch {
		case !declares401 && (access.Required || op.BrowseGated):
			add(op, "can refuse a request without a session but declares no 401")
		case declares401 && key == "401":
			headers, err := s.responseHeaders(op, key)
			if err != nil {
				add(op, "%v", err)
			} else if _, challenge := headers["Www-Authenticate"]; challenge != access.Bearer {
				add(op, "401 must declare WWW-Authenticate exactly when bearerAuth is accepted")
			}
			if op.Security == SecurityPublic {
				add(op, "declares 401 but ignores the session")
			}
		}
		if _, ok := statusKey(op.Statuses, http.StatusForbidden); !ok && op.Method != http.MethodGet {
			add(op, "declares no 403, which every write answers to a cross-site request")
		}
	}
	return out
}
