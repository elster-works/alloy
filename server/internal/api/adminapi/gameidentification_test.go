package adminapi_test

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/ml"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const (
	identificationConfigPath = "/api/v1/admin/config/game-identification"
	identificationStatusPath = "/api/v1/admin/game-identification/status"
	defaultModel             = "elster-works/funkbild-game-classifier-v1"
)

// fakeClassifier stands in for funkbild-ml: it answers with a scripted status
// and body, or not at all, and records what it was sent.
type fakeClassifier struct {
	server *httptest.Server
	mu     sync.Mutex
	status int
	body   string
	stall  bool
	// requests are "METHOD path body" of every request received.
	requests []string
}

func newFakeClassifier(t *testing.T) *fakeClassifier {
	f := &fakeClassifier{status: http.StatusOK}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path+" "+string(sent))
		status, body, stall := f.status, f.body, f.stall
		f.mu.Unlock()
		if stall {
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeClassifier) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeClassifier) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// prepared is a /models/prepare answer.
func prepared(state, errorJSON, configJSON string) string {
	return fmt.Sprintf(`{"version":"1.4.2","modelName":"owner/name@main","state":%q,"error":%s,"config":%s}`, state, errorJSON, configJSON)
}

const bundleConfig = `{"modelName":"alloy-game-classifier-v1","numClasses":73,"trainedAt":"2026-12-10T18:46:15+01:00","architecture":"convnext_tiny"}`

// identificationStatus is the GameIdentificationStatus schema.
type identificationStatus struct {
	State          string  `json:"state"`
	Model          string  `json:"model"`
	ServiceVersion *string `json:"serviceVersion"`
	Message        *string `json:"message"`
	ModelInfo      *struct {
		Name      string  `json:"name"`
		Classes   int     `json:"classes"`
		TrainedAt *string `json:"trainedAt"`
	} `json:"modelInfo"`
}

// status asks for the classifier's status. It is a 200 whatever the
// classifier does.
func status(t *testing.T, client *testutil.Client) identificationStatus {
	t.Helper()
	res := spectest.Check(t, client.Get(identificationStatusPath).Expect(t, http.StatusOK), "getAdminGameIdentificationStatus")
	out := testutil.ReadJSON[identificationStatus](t, res)
	return out
}

func deref(s *string) string {
	if s == nil {
		return "<null>"
	}
	return *s
}

func (f *fixture) saveIdentification(patch map[string]any) config.AdminConfig {
	f.T.Helper()
	const op = "updateAdminGameIdentificationConfig"
	return adminConfig(f.T, f.admin.Do(http.MethodPatch, identificationConfigPath, spectest.Request(f.T, op, patch)), op)
}

func TestUpdateAdminGameIdentificationConfig(t *testing.T) {
	f := newFixture(t)
	const op = "updateAdminGameIdentificationConfig"
	classifier := newFakeClassifier(t)

	builtin := config.GameIdentification{Enabled: true, Model: defaultModel}
	cfg := adminConfig(t, f.admin.Get("/api/v1/admin/config"), "getAdminConfig")
	if !reflect.DeepEqual(cfg.GameIdentification, builtin) || !reflect.DeepEqual(cfg.Defaults.GameIdentification, builtin) {
		t.Fatalf("before any save: %+v, defaults %+v", cfg.GameIdentification, cfg.Defaults.GameIdentification)
	}

	// url and model are trimmed, and the url loses its trailing slash.
	cfg = f.saveIdentification(map[string]any{"url": "  " + classifier.server.URL + "/ ", "model": " owner/name@main "})
	want := config.GameIdentification{Enabled: true, URL: &classifier.server.URL, Model: "owner/name@main"}
	if !reflect.DeepEqual(cfg.GameIdentification, want) || !reflect.DeepEqual(cfg.Defaults.GameIdentification, builtin) {
		t.Fatalf("after save: %+v, defaults %+v", cfg.GameIdentification, cfg.Defaults.GameIdentification)
	}
	// Fields left out stay; the whole configuration comes back.
	cfg = f.saveIdentification(map[string]any{"enabled": false})
	want.Enabled = false
	if !reflect.DeepEqual(cfg.GameIdentification, want) || !cfg.PasskeyEnabled {
		t.Fatalf("after disabling: %+v", cfg.GameIdentification)
	}
	if got := adminConfig(t, f.admin.Get("/api/v1/admin/config"), "getAdminConfig"); !reflect.DeepEqual(got.GameIdentification, want) {
		t.Fatalf("getAdminConfig after saves: %+v", got.GameIdentification)
	}

	refused := []struct {
		body any
		path string
	}{
		{map[string]any{"url": "ml.internal:3003"}, "url"},
		{map[string]any{"url": "ftp://ml.internal"}, "url"},
		{map[string]any{"url": "http://user:secret@ml.internal"}, "url"},
		{map[string]any{"url": "http://ml.internal/?model=x"}, "url"},
		{map[string]any{"url": "http://ml.internal/#top"}, "url"},
		{map[string]any{"url": 3003}, "url"},
		{map[string]any{"model": ""}, "model"},
		{map[string]any{"model": "owner/name/extra"}, "model"},
		{map[string]any{"model": "owner name"}, "model"},
		{map[string]any{"model": strings.Repeat("m", 201)}, "model"},
		{map[string]any{"model": nil}, "model"},
		{map[string]any{"model": []string{"owner/name"}}, "model"},
		{map[string]any{"enabled": nil}, "enabled"},
		{map[string]any{"enabled": "yes"}, "enabled"},
		// One bad field refuses the whole save.
		{map[string]any{"enabled": true, "model": "a b"}, "model"},
	}
	for _, tt := range refused {
		spectest.Check(t, f.admin.Do(http.MethodPatch, identificationConfigPath, tt.body), op).ExpectIssue(t, tt.path)
	}
	for _, body := range []any{map[string]any{}, map[string]any{"timeoutMs": 5}} {
		res := spectest.CheckError(t, f.admin.Do(http.MethodPatch, identificationConfigPath, body), op, http.StatusBadRequest, "validation_failed")
		if message := res.ErrorMessage(t); !strings.Contains(message, "No updates provided") {
			t.Errorf("%v: message %q", body, message)
		}
	}
	spectest.CheckError(t, f.admin.Do(http.MethodPatch, identificationConfigPath, []string{"enabled"}), op, http.StatusBadRequest, "validation_failed")
	if got := f.deps.Config.GameIdentification(); !reflect.DeepEqual(got, want) {
		t.Fatalf("a refused save was applied: %+v", got)
	}

	// null and a blank string remove the url; the defaults' values reset.
	for _, url := range []any{nil, "  "} {
		f.saveIdentification(map[string]any{"url": classifier.server.URL})
		if cfg := f.saveIdentification(map[string]any{"url": url}); cfg.GameIdentification.URL != nil {
			t.Fatalf("url %v was not removed: %+v", url, cfg.GameIdentification)
		}
	}
	defaults := cfg.Defaults.GameIdentification
	cfg = f.saveIdentification(map[string]any{"enabled": defaults.Enabled, "url": defaults.URL, "model": defaults.Model})
	if !reflect.DeepEqual(cfg.GameIdentification, builtin) {
		t.Fatalf("after resetting: %+v", cfg.GameIdentification)
	}

	// Saving sends nothing to the classifier.
	if got := classifier.received(); len(got) != 0 {
		t.Fatalf("the classifier received %q", got)
	}
}

func TestGetAdminGameIdentificationStatus(t *testing.T) {
	f := newFixture(t)
	classifier := newFakeClassifier(t)

	// Enabled by default, but there is no classifier to ask.
	got := status(t, f.admin)
	if got.State != "unconfigured" || got.Model != defaultModel || got.ServiceVersion != nil || got.Message != nil || got.ModelInfo != nil {
		t.Fatalf("without a url: %+v", got)
	}
	// Disabled wins over a missing url, and over a present one.
	f.saveIdentification(map[string]any{"enabled": false})
	if got := status(t, f.admin); got.State != "disabled" || got.Model != defaultModel {
		t.Fatalf("disabled without a url: %+v", got)
	}
	f.saveIdentification(map[string]any{"url": classifier.server.URL + "/", "model": "owner/name@main"})
	if got := status(t, f.admin); got.State != "disabled" || got.Model != "owner/name@main" || got.ServiceVersion != nil {
		t.Fatalf("disabled with a url: %+v", got)
	}
	if got := classifier.received(); len(got) != 0 {
		t.Fatalf("the classifier was asked while disabled: %q", got)
	}
	f.saveIdentification(map[string]any{"enabled": true})

	long := strings.Repeat("long ", 400)
	tests := []struct {
		name       string
		status     int
		body       string
		state      string
		version    string // "" for null
		message    string // "" for null
		info, when string // modelInfo.name and .trainedAt; "" for null
	}{
		{"loaded", 200, prepared("loaded", "null", bundleConfig), "ready", "1.4.2", "", "alloy-game-classifier-v1", "2026-12-10T17:46:15.000Z"},
		{"cached", 200, prepared("cached", "null", bundleConfig), "cached", "1.4.2", "", "alloy-game-classifier-v1", "2026-12-10T17:46:15.000Z"},
		{"cached, no training date", 200, prepared("cached", "null", `{"modelName":"bundle","numClasses":73,"trainedAt":null}`), "cached", "1.4.2", "", "bundle", ""},
		{"cached, unusable training date", 200, prepared("cached", "null", `{"modelName":"bundle","numClasses":73,"trainedAt":"last week"}`), "cached", "1.4.2", "", "bundle", ""},
		{"cached without a description", 200, prepared("cached", "null", "null"), "cached", "1.4.2", "", "", ""},
		{"ready without a description", 200, prepared("loaded", "null", "null"), "ready", "1.4.2", "", "", ""},
		{"ready with an unusable description", 200, prepared("loaded", "null", `{"modelName":"bundle","numClasses":0}`), "ready", "1.4.2", "", "", ""},
		{"downloading", 200, prepared("downloading", "null", "null"), "downloading", "1.4.2", "", "", ""},
		{"failed", 200, prepared("failed", `"Repository owner/name was not found on Hugging Face."`, "null"),
			"failed", "1.4.2", "Repository owner/name was not found on Hugging Face.", "", ""},
		{"bundle that did not load", 200, prepared("failed", `"The bundle in /cache/m cannot be used: INVALID_PROTOBUF"`, "null"),
			"failed", "1.4.2", "The bundle in /cache/m cannot be used: INVALID_PROTOBUF", "", ""},
		{"failed without a reason", 200, prepared("failed", "null", "null"),
			"failed", "1.4.2", "The classifier could not provide the model and gave no reason", "", ""},
		{"failed, long reason", 200, prepared("failed", `"`+long+`"`, "null"), "failed", "1.4.2", strings.TrimSpace(long)[:299] + "…", "", ""},
		{"no version", 200, `{"state":"downloading"}`, "downloading", "", "", "", ""},
		{"invalid model name", 400, `{"detail":"Model name is not valid."}`,
			"unreachable", "", "Game identification service responded 400: Model name is not valid.", "", ""},
		{"malformed request", 422, `{"detail":[{"loc":["body","modelName"],"msg":"Field required"}]}`,
			"unreachable", "", "Game identification service responded 422", "", ""},
		{"not funkbild-ml", 404, `<html><body>` + long + `</body></html>`, "unreachable", "", "Game identification service responded 404", "", ""},
		{"server error", 500, `Internal Server Error`, "unreachable", "", "Game identification service responded 500", "", ""},
		{"accepted", 202, prepared("downloading", "null", "null"), "unreachable", "", "Game identification service responded 202", "", ""},
		{"not JSON", 200, `<html>`, "unreachable", "", "Game identification service returned invalid JSON", "", ""},
		{"unknown state", 200, prepared("warming", "null", "null"), "unreachable", "", "Game identification service returned an unexpected response", "", ""},
		{"no state", 200, `{"version":"1.4.2"}`, "unreachable", "", "Game identification service returned an unexpected response", "", ""},
		{"oversized", 200, prepared("failed", `"`+strings.Repeat("e", 1<<20)+`"`, "null"),
			"unreachable", "", "Game identification service returned an unexpected response", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classifier.answer(tt.status, tt.body)
			got := status(t, f.admin)
			if got.State != tt.state || got.Model != "owner/name@main" {
				t.Errorf("state %q for model %q, want %q", got.State, got.Model, tt.state)
			}
			if deref(got.ServiceVersion) != cmp.Or(tt.version, "<null>") || deref(got.Message) != cmp.Or(tt.message, "<null>") {
				t.Errorf("serviceVersion %q, message %q; want %q, %q", deref(got.ServiceVersion), deref(got.Message), tt.version, tt.message)
			}
			switch {
			case tt.info == "":
				if got.ModelInfo != nil {
					t.Errorf("modelInfo %+v, want null", got.ModelInfo)
				}
			case got.ModelInfo == nil:
				t.Errorf("modelInfo is null")
			case got.ModelInfo.Name != tt.info || got.ModelInfo.Classes != 73 || deref(got.ModelInfo.TrainedAt) != cmp.Or(tt.when, "<null>"):
				t.Errorf("modelInfo %+v, trainedAt %q", got.ModelInfo, deref(got.ModelInfo.TrainedAt))
			}
		})
	}
	requests := classifier.received()
	if len(requests) != len(tests) {
		t.Fatalf("the classifier received %d requests for %d status reads", len(requests), len(tests))
	}
	for _, request := range requests {
		if request != `POST /models/prepare {"modelName":"owner/name@main"}` {
			t.Fatalf("request = %s", request)
		}
	}

	// A newly chosen model is the one asked about from the next read on.
	classifier.answer(200, prepared("downloading", "null", "null"))
	f.saveIdentification(map[string]any{"model": "local-bundle"})
	if got := status(t, f.admin); got.State != "downloading" || got.Model != "local-bundle" {
		t.Fatalf("after choosing another model: %+v", got)
	}
	if requests := classifier.received(); requests[len(requests)-1] != `POST /models/prepare {"modelName":"local-bundle"}` {
		t.Fatalf("request = %s", requests[len(requests)-1])
	}

	// A classifier that is not there.
	classifier.server.Close()
	if got := status(t, f.admin); got.State != "unreachable" || deref(got.Message) != "Game identification service is unavailable" || got.ServiceVersion != nil {
		t.Fatalf("classifier gone: %+v, message %q", got, deref(got.Message))
	}
}

// A classifier that accepts the request and never answers is cut off, and
// the status read still answers 200.
func TestGetAdminGameIdentificationStatusSlowClassifier(t *testing.T) {
	f := newFixture(t)
	classifier := newFakeClassifier(t)
	classifier.stall = true
	f.saveIdentification(map[string]any{"url": classifier.server.URL})

	// The fixture's client waits the real 5 s; this one gives up sooner.
	deps := f.deps
	deps.Classifier = ml.NewClient(ml.Options{PrepareTimeout: 150 * time.Millisecond})
	router := httpx.NewRouter("/api/v1")
	deps.Register(router)
	admin := testutil.ServeSite(t, f.Pool, router).SignedIn(f.adminID)

	started := time.Now()
	got := status(t, admin)
	if got.State != "unreachable" || deref(got.Message) != "Game identification service timed out" || got.ServiceVersion != nil || got.ModelInfo != nil {
		t.Fatalf("slow classifier: %+v, message %q", got, deref(got.Message))
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("the status read took %v", elapsed)
	}
	if got := classifier.received(); len(got) != 1 {
		t.Fatalf("the classifier received %q", got)
	}
}
