package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/logx"
)

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorPayload {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

func TestDecodeJSONRefusesNull(t *testing.T) {
	type body struct {
		Name  *string           `json:"name"`
		Limit Optional[int]     `json:"limit"`
		Tags  map[string]string `json:"tags"`
	}
	decode := func(raw string, dst any) error {
		return DecodeJSON(httptest.NewRequest("PUT", "/", strings.NewReader(raw)), dst)
	}
	for _, raw := range []string{"null", " \n\tnull\r\n"} {
		for _, dst := range []any{&body{}, &[]string{}, &map[string]string{}, new(*body)} {
			if apiErr, ok := AsError(decode(raw, dst)); !ok || apiErr.Status != 400 || apiErr.Code != "validation_failed" {
				t.Errorf("body %q into %T: %v", raw, dst, apiErr)
			}
		}
	}
	// A null field is the operation's business.
	var got body
	if err := decode(`{"name":null,"limit":null,"tags":null}`, &got); err != nil || !got.Limit.Set || !got.Limit.Null {
		t.Errorf("null fields: %+v, %v", got, err)
	}
}

func TestRouterDispatchAndErrors(t *testing.T) {
	r := NewRouter("/api/v1")
	r.Handle("getThing", "GET", "/things/{id}", func(w http.ResponseWriter, req *http.Request) error {
		if req.PathValue("id") == "missing" {
			return NotFound("Thing not found")
		}
		if req.PathValue("id") == "boom" {
			return errors.New("database exploded")
		}
		return OK(w, map[string]string{"id": req.PathValue("id")})
	})
	r.Handle("createThing", "POST", "/things", func(w http.ResponseWriter, req *http.Request) error {
		var body struct {
			Name string `json:"name"`
		}
		if err := DecodeJSON(req, &body); err != nil {
			return err
		}
		return Created(w, body)
	}, MaxBody(16))

	cases := []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"GET", "/api/v1/things/a", "", 200, ""},
		{"HEAD", "/api/v1/things/a", "", 200, ""},
		{"GET", "/api/v1/things/missing", "", 404, "not_found"},
		{"GET", "/api/v1/things/boom", "", 500, "internal"},
		{"GET", "/api/v1/nope", "", 404, "not_found"},
		{"DELETE", "/api/v1/things/a", "", 405, "method_not_allowed"},
		{"POST", "/api/v1/nope", "", 404, "not_found"},
		{"POST", "/api/v1/things", `{"name":"x"}`, 201, ""},
		{"POST", "/api/v1/things", `{"name":"a very long name"}`, 413, "payload_too_large"},
		{"POST", "/api/v1/things", `{"name":1}`, 400, "validation_failed"},
		{"POST", "/api/v1/things", `nope`, 400, "validation_failed"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%s %s: status %d, want %d (%s)", tc.method, tc.path, rec.Code, tc.status, rec.Body)
			continue
		}
		if tc.code != "" && tc.method != "HEAD" {
			if got := decodeError(t, rec).Code; got != tc.code {
				t.Errorf("%s %s: code %q, want %q", tc.method, tc.path, got, tc.code)
			}
		}
	}

	if routes := r.Routes(); len(routes) != 2 || routes[0].OperationID != "createThing" {
		t.Errorf("unexpected routes: %+v", routes)
	}
}

func TestResultErrorsLeaveResponseUntouched(t *testing.T) {
	failure := errors.New("operation failed")
	r := httptest.NewRecorder()
	if err := OKResult(r, "uncommitted", failure); err != failure {
		t.Fatalf("OKResult returned %v", err)
	}
	if err := NoContentResult(r, failure); err != failure {
		t.Fatalf("NoContentResult returned %v", err)
	}
	r.WriteHeader(http.StatusInternalServerError)
	if r.Code != http.StatusInternalServerError || r.Body.Len() != 0 || len(r.Header()) != 0 {
		t.Fatalf("response already started: %+v", r)
	}
}

func TestRouterMiddlewareOrder(t *testing.T) {
	var order []string
	mw := func(name string) Middleware {
		return Middleware{Wrap: func(next HandlerFunc) HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) error {
				order = append(order, name)
				return next(w, r)
			}
		}}
	}
	r := NewRouter("")
	r.Handle("op", "GET", "/x", func(w http.ResponseWriter, _ *http.Request) error {
		order = append(order, "handler")
		return NoContent(w)
	}, Use(mw("outer"), mw("inner")))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	if got := strings.Join(order, ","); got != "outer,inner,handler" {
		t.Errorf("order %q", got)
	}
}

func TestCSRF(t *testing.T) {
	handler := CSRF([]string{"https://funkbild.example"}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(204)
	}))
	cases := []struct {
		method, fetchSite, origin string
		status                    int
	}{
		{"GET", "cross-site", "https://evil.example", 204},
		{"POST", "same-origin", "null", 204},
		{"POST", "cross-site", "https://funkbild.example", 403},
		{"POST", "none", "", 403},
		{"POST", "", "https://funkbild.example", 204},
		{"POST", "", "https://evil.example", 403},
		{"POST", "same-site", "https://evil.example", 403},
		{"POST", "", "", 204},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "/", nil)
		if tc.fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("%+v: status %d", tc, rec.Code)
		}
	}

	// A refusal says whether trusting the origin would help.
	for site, want := range map[string]string{
		"cross-site": "same site as this server, even from an origin in TRUSTED_ORIGINS",
		"same-site":  "Add it to TRUSTED_ORIGINS if it is on the same site",
	} {
		req := httptest.NewRequest("POST", "/", nil)
		req.Header.Set("Sec-Fetch-Site", site)
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if got := decodeError(t, rec); got.Code != "forbidden" || !strings.Contains(got.Message, want) {
			t.Errorf("%s: %+v", site, got)
		}
	}
}

// A preflight answers what the write itself would: a trusted origin on another
// site may read but not write.
func TestPreflightMatchesCSRF(t *testing.T) {
	const trusted, stranger = "https://app.example", "https://evil.example"
	reached := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := CORS([]string{trusted}, CSRF([]string{trusted}, reached))
	send := func(method, site, origin, requestedMethod string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/me", nil)
		req.Header.Set("Origin", origin)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if requestedMethod != "" {
			req.Header.Set("Access-Control-Request-Method", requestedMethod)
			req.Header.Set("Access-Control-Request-Headers", "content-type")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const all = "GET,HEAD,PUT,POST,DELETE,PATCH"
	for _, tc := range []struct {
		site, origin, method string
		allowed              string // Access-Control-Allow-Methods; "" when the browser must not send the request
	}{
		{"same-site", trusted, "PATCH", all},
		{"same-site", trusted, "GET", all},
		{"cross-site", trusted, "GET", "GET,HEAD"},
		{"cross-site", trusted, "POST", ""},
		{"cross-site", trusted, "PATCH", ""},
		{"cross-site", trusted, "DELETE", ""},
		{"", trusted, "PATCH", all}, // browsers before Fetch Metadata
		{"same-site", stranger, "PATCH", ""},
	} {
		preflight := send(http.MethodOptions, tc.site, tc.origin, tc.method)
		if got := preflight.Header().Get("Access-Control-Allow-Methods"); got != tc.allowed {
			t.Errorf("%+v: preflight allows %q", tc, got)
		}
		if tc.method == "GET" {
			continue
		}
		write := send(tc.method, tc.site, tc.origin, "")
		if allowed := write.Code == http.StatusNoContent; allowed != (tc.allowed != "") {
			t.Errorf("%+v: the write answers %d", tc, write.Code)
		}
		if tc.origin != trusted || tc.allowed != "" {
			continue
		}
		// The page may read why, and the preflight and the write say the same.
		if preflight.Code != http.StatusForbidden || preflight.Body.String() != write.Body.String() {
			t.Errorf("%+v: preflight %d %s, write %s", tc, preflight.Code, preflight.Body, write.Body)
		}
		if write.Header().Get("Access-Control-Allow-Origin") != trusted {
			t.Errorf("%+v: the refusal hides its reason from the page", tc)
		}
	}
}

func TestPrivateByDefault(t *testing.T) {
	handler := PrivateByDefault(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/public" {
			w.Header().Set("Cache-Control", "public, max-age=60")
		}
		w.Write([]byte("ok")) //nolint:errcheck
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/private", nil))
	if rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("Vary") != "Cookie" {
		t.Errorf("private headers: %v", rec.Header())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/public", nil))
	if rec.Header().Get("Cache-Control") != "public, max-age=60" || rec.Header().Get("Vary") != "" {
		t.Errorf("public headers: %v", rec.Header())
	}
}

func TestRateLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewRateLimiter(time.Minute, 2)
	l.now = func() time.Time { return now }
	for i := range 2 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d rejected", i)
		}
	}
	ok, retry := l.Allow("a")
	if ok || retry != 60 {
		t.Fatalf("third request: ok=%v retry=%d", ok, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("other key rejected")
	}
	now = now.Add(61 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("request after window rejected")
	}
}

func TestClientIP(t *testing.T) {
	resolver := NewClientIPResolver([]netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.1/32"),
	}, logx.Discard())
	cases := []struct {
		remote            string
		forwarded, realIP []string
		want              string
	}{
		{"203.0.113.9:1234", nil, nil, "203.0.113.9"},
		{"203.0.113.9:1234", []string{"1.2.3.4"}, nil, "203.0.113.9"},
		{"127.0.0.1:1234", []string{"1.2.3.4"}, nil, "1.2.3.4"},
		{"127.0.0.1:1234", []string{"6.6.6.6, 1.2.3.4, 10.0.0.5"}, nil, "1.2.3.4"},
		{"127.0.0.1:1234", []string{"garbage, 10.0.0.5"}, nil, "10.0.0.5"},
		{"127.0.0.1:1234", nil, []string{"5.6.7.8"}, "5.6.7.8"},
		{"127.0.0.1:1234", nil, nil, "127.0.0.1"},
		{"[::ffff:127.0.0.1]:1234", []string{"1.2.3.4"}, nil, "1.2.3.4"},
		// A proxy can append a separate line after the one the client sent.
		{"127.0.0.1:1234", []string{"6.6.6.6", "203.0.113.9"}, nil, "203.0.113.9"},
		{"127.0.0.1:1234", nil, []string{"6.6.6.6", "203.0.113.9"}, "127.0.0.1"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.remote
		req.Header["X-Forwarded-For"] = tc.forwarded
		req.Header["X-Real-Ip"] = tc.realIP
		if got := resolver.ClientIP(req); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}

func TestRouterOutsideAPI(t *testing.T) {
	r := NewRouter("/api/v1")
	r.Mount("GET /health", func(w http.ResponseWriter, req *http.Request) error {
		return OK(w, map[string]string{"status": "ok"})
	})

	get := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}
	for _, tc := range [][2]string{{"GET", "/nope"}, {"POST", "/health"}, {"POST", "/"}} {
		rec := get(tc[0], tc[1])
		if rec.Code != 404 || rec.Body.String() != "404 Not Found" ||
			rec.Header().Get("Content-Type") != "text/plain; charset=UTF-8" {
			t.Errorf("%s %s: %d %q %v", tc[0], tc[1], rec.Code, rec.Body, rec.Header())
		}
	}

	r.Fallback(func(w http.ResponseWriter, req *http.Request) error {
		w.Write([]byte("app " + req.Method)) //nolint:errcheck
		return nil
	})
	if rec := get("GET", "/clips/1"); rec.Body.String() != "app GET" {
		t.Errorf("fallback GET: %q", rec.Body)
	}
	if rec := get("POST", "/health"); rec.Body.String() != "app POST" {
		t.Errorf("fallback POST: %q", rec.Body)
	}
	if rec := get("GET", "/health"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("health: %d %q", rec.Code, rec.Body)
	}
	if rec := get("GET", "/api/v1/nope"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("api 404 with fallback: %d %q", rec.Code, rec.Body)
	}
}

func TestWriteErrorClientGone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/api/v1/x", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	WriteError(rec, req, fmt.Errorf("query: %w", context.Canceled))
	if rec.Code != StatusClientClosedRequest || rec.Body.Len() != 0 {
		t.Errorf("got %d %q", rec.Code, rec.Body)
	}
}

func TestIfNoneMatch(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{`"v1"`, true},
		{`W/"v1"`, true},
		{`"other", W/"v1"`, true},
		{`"other","v1"`, true},
		{"*", true},
		{`"other"`, false},
		{"", false},
		// A tag is opaque: commas and asterisks inside it mean nothing.
		{`"a,*,b"`, false},
		{`"a,"v1",b"`, false},
		{`"v1`, false},
		{`v1`, false},
		{`junk, "v1"`, true},
		// The asterisk is a whole value, and a tag ends at its quote.
		{"*junk", false},
		{`*, "other"`, false},
		{`"v1"junk`, false},
		{`"v1"junk, "other"`, false},
		{`"other"junk, "v1"`, true},
		{`"v1" , "other"`, true},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if tc.header != "" {
			r.Header.Set("If-None-Match", tc.header)
		}
		for _, etag := range []string{`"v1"`, `W/"v1"`} {
			if got := IfNoneMatch(r, etag); got != tc.want {
				t.Errorf("If-None-Match %q against %s: %v", tc.header, etag, got)
			}
		}
	}

	// Several field lines are one list, so an asterisk on a line of its own
	// is no wildcard there, while the tags still match.
	for _, tc := range []struct {
		lines []string
		want  bool
	}{
		{[]string{"*", `"other"`}, false},
		{[]string{`"other"`, "*"}, false},
		{[]string{"*", "*"}, false},
		{[]string{"*", `"v1"`}, true},
		{[]string{`"other"`, `W/"v1"`}, true},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header["If-None-Match"] = tc.lines
		if got := IfNoneMatch(r, `"v1"`); got != tc.want {
			t.Errorf("If-None-Match lines %q: %v", tc.lines, got)
		}
		if IfNoneMatchAny(r) {
			t.Errorf("If-None-Match lines %q read as a wildcard", tc.lines)
		}
	}
}

func TestIsUUIDMatchesPattern(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	inputs := []string{
		"", "0e19dadd-934b-44e2-b1ce-ce7374c5760e", "0E19DADD-934B-44E2-B1CE-CE7374C5760E",
		"0e19dadd-934b-44e2-b1ce-ce7374c5760", "0e19dadd-934b-44e2-b1ce-ce7374c5760eX",
		"0e19dadd0934b-44e2-b1ce-ce7374c5760e", "ge19dadd-934b-44e2-b1ce-ce7374c5760e",
		"0e19dadd-934b-44e2-b1ce-ce7374c5760\n", "{e19dadd-934b-44e2-b1ce-ce7374c5760e}",
		"0e19dadd-934b-44e2-b1ce-ce7374c576é", "------------------------------------",
	}
	for _, in := range inputs {
		if got, want := IsUUID(in), pattern.MatchString(in); got != want {
			t.Errorf("IsUUID(%q) = %v, pattern says %v", in, got, want)
		}
	}
}
