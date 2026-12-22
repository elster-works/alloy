package spectest

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

const mini = `
openapi: 3.1.0
info: {title: mini, version: '1'}
servers:
  - url: /api/v1
paths:
  /things/{thingId}:
    get:
      operationId: getThing
      tags: [things]
      security: [{}, {sessionCookie: []}]
      x-browse-gated: true
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Thing'}
        '404':
          $ref: '#/components/responses/NotFound'
        4XX:
          $ref: '#/components/responses/Error'
    delete:
      operationId: deleteThing
      tags: [things]
      security: [{sessionCookie: []}]
      x-required-role: admin
      x-rate-limit: 10 per minute per IP
      x-error-codes:
        '409': [thing_busy]
      responses:
        '204': {description: deleted}
        '409':
          $ref: '#/components/responses/Error'
  /things:
    post:
      operationId: createThing
      tags: [things]
      security: []
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              required: [name]
              properties:
                name: {type: string, minLength: 1}
      responses:
        '201':
          description: created
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Thing'}
        default:
          $ref: '#/components/responses/Error'
  /files/{key}:
    get:
      operationId: getFile
      tags: [files]
      security: []
      responses:
        '200':
          description: bytes
          content:
            image/*:
              schema: {type: string}
        '304': {description: not modified}
components:
  responses:
    NotFound:
      description: not found
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Error'}
    Error:
      description: error
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Error'}
  schemas:
    Thing:
      type: object
      additionalProperties: false
      required: [id, createdAt, owner, link]
      properties:
        id: {type: string, format: uuid}
        createdAt: {type: string, format: date-time}
        link: {type: string, format: uri}
        owner: {$ref: '#/components/schemas/Owner'}
    Owner:
      type: object
      required: [name]
      properties:
        name: {type: string}
    Error:
      type: object
      required: [error]
      properties:
        error:
          type: object
          required: [code, message]
          properties:
            code: {type: string}
            message: {type: string}
`

func miniSpec(t *testing.T) *Spec {
	t.Helper()
	s, err := Parse([]byte(mini))
	if err != nil {
		t.Fatalf("parse mini spec: %v", err)
	}
	return s
}

var jsonHeader = http.Header{"Content-Type": []string{"application/json; charset=utf-8"}}

const goodThing = `{"id":"0b8e5a3e-9f6b-4c43-9a43-7f4a1f0f6b10","createdAt":"2026-01-31T12:00:00.000Z",` +
	`"link":"/api/v1/things/x","owner":{"name":"a","extra":1}}`

func TestReplyProblems(t *testing.T) {
	s := miniSpec(t)
	tests := []struct {
		name   string
		op     string
		reply  Reply
		expect string // substring of a problem; "" means no problems
	}{
		{"valid", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(goodThing)}, ""},
		{"undeclared status", "getThing", Reply{Status: 500, Header: jsonHeader, Body: []byte(`{}`)}, "status not declared"},
		{"unknown operation", "nope", Reply{Status: 200}, "not in the spec"},
		{"wrong content type", "getThing", Reply{Status: 200, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: []byte(goodThing)}, `Content-Type "text/plain" not declared`},
		{"missing content type", "getThing", Reply{Status: 200, Header: http.Header{}, Body: []byte(goodThing)}, "no Content-Type"},
		{"empty json body", "getThing", Reply{Status: 200, Header: jsonHeader}, "empty application/json body"},
		{"not json", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(`{`)}, "not JSON"},
		{"missing required", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(`{"id":"0b8e5a3e-9f6b-4c43-9a43-7f4a1f0f6b10"}`)}, "missing propert"},
		{"bad uuid", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(strings.Replace(goodThing, "0b8e5a3e-", "zz", 1))}, "at /id"},
		{"bad date-time", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(strings.Replace(goodThing, "2026-01-31T", "2026-01-31 ", 1))}, "at /createdAt"},
		{"additionalProperties false", "getThing", Reply{Status: 200, Header: jsonHeader, Body: []byte(strings.Replace(goodThing, `{"id"`, `{"surprise":1,"id"`, 1))}, "surprise"},
		{"generic error code", "getThing", Reply{Status: 404, Header: jsonHeader, Body: []byte(`{"error":{"code":"not_found","message":"x"}}`)}, ""},
		{"wrong generic code", "getThing", Reply{Status: 404, Header: jsonHeader, Body: []byte(`{"error":{"code":"forbidden","message":"x"}}`)}, `error code "forbidden" not allowed`},
		{"range status", "getThing", Reply{Status: 403, Header: jsonHeader, Body: []byte(`{"error":{"code":"forbidden","message":"x"}}`)}, ""},
		{"listed error code", "deleteThing", Reply{Status: 409, Header: jsonHeader, Body: []byte(`{"error":{"code":"thing_busy","message":"x"}}`)}, ""},
		{"generic beside listed", "deleteThing", Reply{Status: 409, Header: jsonHeader, Body: []byte(`{"error":{"code":"conflict","message":"x"}}`)}, ""},
		{"undeclared error code", "deleteThing", Reply{Status: 409, Header: jsonHeader, Body: []byte(`{"error":{"code":"username_taken","message":"x"}}`)}, `error code "username_taken" not allowed`},
		{"error schema", "deleteThing", Reply{Status: 409, Header: jsonHeader, Body: []byte(`{"error":{"code":"thing_busy"}}`)}, "missing propert"},
		{"204 empty", "deleteThing", Reply{Status: 204, Header: http.Header{}}, ""},
		{"body on 204", "deleteThing", Reply{Status: 204, Header: jsonHeader, Body: []byte(`{}`)}, "must not have a body"},
		{"default response", "createThing", Reply{Status: 400, Header: jsonHeader, Body: []byte(`{"error":{"code":"validation_failed","message":"x","details":{"issues":[]}}}`)}, ""},
		{"default response, unknown code", "createThing", Reply{Status: 422, Header: jsonHeader, Body: []byte(`{"error":{"code":"weird","message":"x"}}`)}, `error code "weird" not allowed`},
		{"wildcard media type", "getFile", Reply{Status: 200, Header: http.Header{"Content-Type": []string{"image/webp"}}, Body: []byte("RIFF")}, ""},
		{"wildcard mismatch", "getFile", Reply{Status: 200, Header: http.Header{"Content-Type": []string{"video/mp4"}}, Body: []byte("x")}, "not declared"},
		{"head without body", "getFile", Reply{Method: "HEAD", Status: 200, Header: http.Header{"Content-Type": []string{"image/png"}}}, ""},
		{"head with body", "getFile", Reply{Method: "HEAD", Status: 200, Header: http.Header{"Content-Type": []string{"image/png"}}, Body: []byte("x")}, "HEAD response has"},
		{"body on 304", "getFile", Reply{Status: 304, Header: http.Header{}, Body: []byte("x")}, "must not have a body"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			problems := s.ReplyProblems(tc.op, tc.reply)
			if tc.expect == "" {
				if len(problems) > 0 {
					t.Fatalf("unexpected problems:\n%s", strings.Join(problems, "\n"))
				}
				return
			}
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tc.expect) }) {
				t.Fatalf("want a problem containing %q, got:\n%s", tc.expect, strings.Join(problems, "\n"))
			}
		})
	}
}

func TestRequestProblems(t *testing.T) {
	s := miniSpec(t)
	if p := s.RequestProblems("createThing", map[string]any{"name": "x"}); len(p) > 0 {
		t.Errorf("valid request: %v", p)
	}
	if p := s.RequestProblems("createThing", struct {
		Name string `json:"name"`
	}{"x"}); len(p) > 0 {
		t.Errorf("valid struct request: %v", p)
	}
	if p := s.RequestProblems("createThing", `{"name":""}`); len(p) == 0 {
		t.Error("empty name accepted")
	}
	if p := s.RequestProblems("createThing", []byte(`{"name":"x","other":1}`)); len(p) == 0 {
		t.Error("undeclared property accepted under additionalProperties: false")
	}
	if p := s.RequestProblems("getThing", `{}`); len(p) == 0 || !strings.Contains(p[0], "no request body") {
		t.Errorf("getThing request: %v", p)
	}
	if _, err := s.RequestBodySchema("createThing"); err != nil {
		t.Errorf("RequestBodySchema: %v", err)
	}
}

func TestOperationIndex(t *testing.T) {
	s := miniSpec(t)
	var ids []string
	for _, op := range s.Operations() {
		ids = append(ids, op.ID)
	}
	if want := []string{"createThing", "deleteThing", "getFile", "getThing"}; !slices.Equal(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	get, _ := s.Operation("getThing")
	if get.Method != "GET" || get.FullPath != "/api/v1/things/{thingId}" || get.Security != SecurityOptional ||
		!get.BrowseGated || !slices.Equal(get.Statuses, []string{"200", "404", "4XX"}) {
		t.Errorf("getThing = %+v", get)
	}
	del, _ := s.Operation("deleteThing")
	if del.Security != SecurityRequired || del.RequiredRole != "admin" || del.RateLimit != "10 per minute per IP" ||
		!slices.Equal(del.ErrorCodes["409"], []string{"thing_busy"}) {
		t.Errorf("deleteThing = %+v", del)
	}
	create, _ := s.Operation("createThing")
	if create.Security != SecurityPublic {
		t.Errorf("createThing security = %v", create.Security)
	}
}

func TestRouteCoverage(t *testing.T) {
	s := miniSpec(t)
	route := func(id, method, path string) httpx.Route {
		return httpx.Route{OperationID: id, Method: method, Path: path, Pattern: method + " /api/v1" + path}
	}
	routes := []httpx.Route{
		route("getThing", "GET", "/things/{thingId}"),
		route("getFile", "GET", "/files/{key...}"),
		route("createThing", "POST", "/things"),
	}
	if p := s.RoutesNotInSpec(routes); len(p) > 0 {
		t.Errorf("RoutesNotInSpec: %v", p)
	}
	p := s.Uncovered(routes)
	if len(p) != 1 || !strings.Contains(p[0], "deleteThing: DELETE /api/v1/things/{thingId} is not registered") {
		t.Errorf("Uncovered: %v", p)
	}
	bad := []httpx.Route{
		route("getThing", "GET", "/things/{id}"),
		route("createThing", "PUT", "/things"),
		route("listThings", "GET", "/things"),
		{Method: "GET", Path: "/unlisted", Pattern: "GET /api/v1/unlisted"},
	}
	p = s.RoutesNotInSpec(bad)
	want := []string{
		"createThing: registered as PUT /api/v1/things, spec has POST /api/v1/things",
		"getThing: registered as GET /api/v1/things/{id}, spec has GET /api/v1/things/{thingId}",
		"listThings: GET /api/v1/things is not in the spec",
	}
	if !slices.Equal(p, want) {
		t.Errorf("RoutesNotInSpec:\n got %q\nwant %q", p, want)
	}
}

func TestParseRejects(t *testing.T) {
	for name, doc := range map[string]string{
		"not yaml":      "openapi: [",
		"duplicate key": "openapi: 3.1.0\npaths: {}\npaths: {}\n",
		"old version":   "openapi: 3.0.3\npaths: {}\n",
		"no paths":      "openapi: 3.1.0\n",
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: parsed without error", name)
		}
	}
}

func TestLintMini(t *testing.T) {
	s := miniSpec(t)
	for name, problems := range map[string][]string{
		"ids":       s.operationIDProblems(),
		"refs":      s.refProblems(),
		"schemas":   s.schemaProblems(),
		"responses": s.responseProblems(),
		"security":  s.securityProblems(),
	} {
		if len(problems) > 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}

	broken, err := Parse([]byte(strings.Replace(mini, "#/components/schemas/Owner", "#/components/schemas/Ownr", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if len(broken.refProblems()) != 1 || len(broken.schemaProblems()) == 0 {
		t.Errorf("broken ref: refs %v, schemas %v", broken.refProblems(), broken.schemaProblems())
	}
}
