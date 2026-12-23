package spectest

import (
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// GenericErrorCodes are the codes every operation may answer with for a
// declared status, from the "Generic codes, one per status" table in
// api/README.md. Operations list only their specific codes in
// `x-error-codes`, never these.
var GenericErrorCodes = map[int][]string{
	400: {"bad_request", "validation_failed", "invalid_cursor"},
	401: {"unauthorized"},
	403: {"forbidden"},
	404: {"not_found"},
	405: {"method_not_allowed"},
	409: {"conflict"},
	410: {"gone"},
	413: {"payload_too_large"},
	415: {"unsupported_media_type"},
	416: {"range_not_satisfiable"},
	429: {"rate_limited"},
	500: {"internal"},
	501: {"not_implemented"},
	502: {"upstream_error"},
	503: {"upstream_unavailable"},
	507: {"insufficient_storage"},
}

// Reply is a response to check. Method matters only for HEAD, whose
// response carries the headers of a GET without its body.
type Reply struct {
	Method string
	Status int
	Header http.Header
	Body   []byte
}

// CheckReply fails the test unless the reply conforms to the spec's
// declaration of operationID. All problems are reported at once.
func (s *Spec) CheckReply(t testing.TB, operationID string, r Reply) {
	t.Helper()
	if problems := s.ReplyProblems(operationID, r); len(problems) > 0 {
		t.Fatalf("response does not match api/openapi.yaml:\n  %s\nbody: %s",
			strings.Join(problems, "\n  "), clip(r.Body))
	}
}

// ReplyProblems is the non-fatal CheckReply: it returns every way the reply
// deviates from the spec, or nil.
func (s *Spec) ReplyProblems(operationID string, r Reply) []string {
	op, ok := s.byID[operationID]
	if !ok {
		return []string{fmt.Sprintf("operation %q is not in the spec", operationID)}
	}
	label := fmt.Sprintf("%s %d", operationID, r.Status)
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, label+": "+fmt.Sprintf(format, args...))
	}

	key, ok := statusKey(op.Statuses, r.Status)
	if !ok {
		add("status not declared (declared: %s)", strings.Join(op.Statuses, ", "))
		return problems
	}
	ptr, content, err := s.responseContent(op, key)
	if err != nil {
		add("%v", err)
		return problems
	}

	headers, err := s.responseHeaders(op, key)
	if err != nil {
		add("%v", err)
	}
	for _, name := range sortedKeys(headers) {
		if headers[name] && r.Header.Get(name) == "" {
			add("no %s header", name)
		}
	}
	if _, declared := headers["Www-Authenticate"]; !declared && r.Header.Get("WWW-Authenticate") != "" {
		add("WWW-Authenticate %q is not declared", r.Header.Get("WWW-Authenticate"))
	}

	head := strings.EqualFold(r.Method, http.MethodHead)
	if r.Status == http.StatusNoContent || r.Status == http.StatusNotModified {
		if len(r.Body) > 0 {
			add("must not have a body, got %d bytes", len(r.Body))
		}
		return problems
	}

	contentType := r.Header.Get("Content-Type")
	if len(content) == 0 {
		if len(r.Body) > 0 {
			add("has a %d-byte body (Content-Type %q) but the spec declares no content", len(r.Body), contentType)
		}
		return problems
	}
	declared := sortedKeys(content)
	if contentType == "" {
		if len(r.Body) > 0 || head {
			add("no Content-Type, want one of %s", strings.Join(declared, ", "))
		} else {
			add("empty body, want one of %s", strings.Join(declared, ", "))
		}
		return problems
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		add("unparseable Content-Type %q: %v", contentType, err)
		return problems
	}
	match := matchMediaType(declared, mediaType)
	if match == "" {
		add("Content-Type %q not declared (declared: %s)", mediaType, strings.Join(declared, ", "))
		return problems
	}
	if head {
		if len(r.Body) > 0 {
			add("HEAD response has a %d-byte body", len(r.Body))
		}
		return problems
	}
	if len(r.Body) == 0 {
		add("empty %s body", mediaType)
		return problems
	}
	if !isJSON(mediaType) {
		return problems
	}

	value, err := decodeJSON(r.Body)
	if err != nil {
		add("body is not JSON: %v", err)
		return problems
	}
	if _, hasSchema := content[match]["schema"]; hasSchema {
		sch, err := s.schemaAt(ptr + "/content/" + escape(match) + "/schema")
		if err != nil {
			add("%v", err)
		} else {
			for _, issue := range validate(sch, value) {
				add("body %s", issue)
			}
		}
	}
	if code, ok := errorCode(value); ok && r.Status >= 400 {
		allowed := append(slices.Clone(GenericErrorCodes[r.Status]), op.ErrorCodes[strconv.Itoa(r.Status)]...)
		if !slices.Contains(allowed, code) {
			add("error code %q not allowed for this status (allowed: %s)", code, strings.Join(allowed, ", "))
		}
	}
	return problems
}

// statusKey finds the response key that covers status: the exact code, then
// a range such as 4XX, then default.
func statusKey(declared []string, status int) (string, bool) {
	exact := strconv.Itoa(status)
	rangeKey := exact[:1] + "XX"
	var found, def string
	for _, key := range declared {
		switch {
		case key == exact:
			return key, true
		case strings.EqualFold(key, rangeKey):
			found = key
		case key == "default":
			def = key
		}
	}
	if found != "" {
		return found, true
	}
	return def, def != ""
}

// responseContent resolves the response object of op for key and returns
// its pointer and its `content` map (media type → media type object).
func (s *Spec) responseContent(op *Operation, key string) (string, map[string]map[string]any, error) {
	raw, err := s.lookup("#" + op.ptr + "/responses/" + escape(key))
	if err != nil {
		return "", nil, err
	}
	ptr, resolved, err := s.deref(op.ptr+"/responses/"+escape(key), raw)
	if err != nil {
		return "", nil, err
	}
	response, _ := resolved.(map[string]any)
	content := map[string]map[string]any{}
	if raw, ok := response["content"].(map[string]any); ok {
		for mediaType, entry := range raw {
			m, _ := entry.(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			content[mediaType] = m
		}
	}
	return ptr, content, nil
}

// responseHeaders lists the headers the response of op for key declares, by
// canonical name, and whether each is required.
func (s *Spec) responseHeaders(op *Operation, key string) (map[string]bool, error) {
	ptr := op.ptr + "/responses/" + escape(key)
	raw, err := s.lookup("#" + ptr)
	if err != nil {
		return nil, err
	}
	_, resolved, err := s.deref(ptr, raw)
	if err != nil {
		return nil, err
	}
	response, _ := resolved.(map[string]any)
	declared, _ := response["headers"].(map[string]any)
	out := make(map[string]bool, len(declared))
	for name, entry := range declared {
		_, header, err := s.deref(ptr+"/headers/"+escape(name), entry)
		if err != nil {
			return nil, err
		}
		object, _ := header.(map[string]any)
		required, _ := object["required"].(bool)
		out[http.CanonicalHeaderKey(name)] = required
	}
	return out, nil
}

// matchMediaType returns the declared media type range that covers
// mediaType (exact, then type/*, then */*), or "".
func matchMediaType(declared []string, mediaType string) string {
	var wildcard, all string
	for _, key := range declared {
		base, _, err := mime.ParseMediaType(key)
		if err != nil {
			base = strings.ToLower(key)
		}
		switch {
		case base == mediaType:
			return key
		case base == "*/*":
			all = key
		case strings.HasSuffix(base, "/*") && strings.HasPrefix(mediaType, strings.TrimSuffix(base, "*")):
			wildcard = key
		}
	}
	if wildcard != "" {
		return wildcard
	}
	return all
}

func isJSON(mediaType string) bool {
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// errorCode returns error.code when v is the error envelope.
func errorCode(v any) (string, bool) {
	body, _ := v.(map[string]any)
	inner, _ := body["error"].(map[string]any)
	code, ok := inner["code"].(string)
	return code, ok
}

func clip(body []byte) string {
	const limit = 2048
	if len(body) > limit {
		return string(body[:limit]) + "…"
	}
	return string(body)
}
