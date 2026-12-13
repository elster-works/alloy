package ml

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/zekurio/alloy/server/internal/httpx"
)

const validResponse = `{"game-classification":{
	"modelName":"alloy-game-v1","framesProcessed":2,"isOutOfDistribution":false,"oodScore":-7.42,
	"predictions":[
		{"slug":"counter-strike-2","name":"Counter-Strike 2","steamAppId":730,"score":0.942,"aliases":["CS2"]},
		{"slug":"minecraft","name":"Minecraft","steamAppId":null,"score":0.051,"aliases":[]}
	]}}`

const testModel = "alloy-game-v1"

// service is a client and the stand-in for alloy-ml it calls.
type service struct {
	client *Client
	url    string
}

func (s service) Predict(ctx context.Context, frames []Frame) (*Classification, error) {
	return s.client.Predict(ctx, s.url, testModel, frames)
}

func (s service) PrepareModel(ctx context.Context) (*ModelStatus, error) {
	return s.client.PrepareModel(ctx, s.url, testModel)
}

// fake starts a stand-in for alloy-ml and returns a client for it. timeout
// bounds both kinds of call.
func fake(t *testing.T, timeout time.Duration, handler http.HandlerFunc) service {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return service{NewClient(Options{PredictTimeout: timeout, PrepareTimeout: timeout}), server.URL}
}

func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) //nolint:errcheck
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck
	}
}

var testFrames = []Frame{
	{Data: []byte("jpeg bytes"), ContentType: "image/jpeg"},
	{Data: []byte("png bytes"), ContentType: "image/png"},
	{Data: []byte("webp bytes"), ContentType: "image/webp"},
}

func int64p(v int64) *int64 { return &v }

func TestPredict(t *testing.T) {
	type upload struct{ name, contentType, data string }
	var gotPath, gotEntries string
	var gotLength int64
	var gotUploads []upload
	client := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotLength = r.Method+" "+r.URL.Path, r.ContentLength
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse form: %v", err)
			return
		}
		gotEntries = r.FormValue("entries")
		for _, header := range r.MultipartForm.File["images"] {
			file, err := header.Open()
			if err != nil {
				t.Errorf("open upload: %v", err)
				return
			}
			data, _ := io.ReadAll(file)
			file.Close()
			gotUploads = append(gotUploads, upload{header.Filename, header.Header.Get("Content-Type"), string(data)})
		}
		io.WriteString(w, validResponse) //nolint:errcheck
	})

	got, err := client.Predict(context.Background(), testFrames)
	if err != nil {
		t.Fatalf("Predict: %v", err)
	}
	want := &Classification{
		ModelName: "alloy-game-v1",
		Predictions: []Prediction{
			{Slug: "counter-strike-2", Name: "Counter-Strike 2", SteamAppID: int64p(730), Score: 0.942, Aliases: []string{"CS2"}},
			{Slug: "minecraft", Name: "Minecraft", Score: 0.051, Aliases: []string{}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("classification = %+v, want %+v", got, want)
	}
	if gotPath != "POST /predict" {
		t.Errorf("request = %s", gotPath)
	}
	if gotLength <= 0 {
		t.Errorf("Content-Length = %d, want the body's size", gotLength)
	}
	const wantEntries = `{"game-classification":{"detection":{"modelName":"alloy-game-v1","options":{"topK":5,"minScore":0.05}}}}`
	if gotEntries != wantEntries {
		t.Errorf("entries = %s\nwant      %s", gotEntries, wantEntries)
	}
	wantUploads := []upload{
		{"frame-1.jpg", "image/jpeg", "jpeg bytes"},
		{"frame-2.png", "image/png", "png bytes"},
		{"frame-3.webp", "image/webp", "webp bytes"},
	}
	if !reflect.DeepEqual(gotUploads, wantUploads) {
		t.Errorf("uploads = %+v, want %+v", gotUploads, wantUploads)
	}
}

func TestPredictOutOfDistribution(t *testing.T) {
	client := fake(t, 5*time.Second, respond(http.StatusOK, `{"game-classification":{
		"modelName":"m","framesProcessed":1,"isOutOfDistribution":true,"oodScore":-1.5,"predictions":[]}}`))
	got, err := client.Predict(context.Background(), testFrames[:1])
	if err != nil {
		t.Fatalf("Predict: %v", err)
	}
	if !got.IsOutOfDistribution || got.ModelName != "m" || len(got.Predictions) != 0 {
		t.Errorf("classification = %+v", got)
	}
}

// expectFailure checks that err is an *Error mapping to the given API error.
func expectFailure(t *testing.T, err error, status int, code, message string) *Error {
	t.Helper()
	var failure *Error
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want an *Error", err)
	}
	api, ok := httpx.AsError(HTTPError(err))
	if !ok || api.Status != status || api.Code != code || !strings.Contains(api.Message, message) {
		t.Fatalf("API error = %+v, want %d %s %q (%v)", api, status, code, message, err)
	}
	return failure
}

func TestPredictStatusFailures(t *testing.T) {
	tests := []struct {
		status     int
		wantStatus int
		wantCode   string
	}{
		{http.StatusInternalServerError, 503, "upstream_unavailable"},
		{http.StatusServiceUnavailable, 503, "upstream_unavailable"},
		{http.StatusBadRequest, 502, "upstream_error"},
		{http.StatusNotFound, 502, "upstream_error"},
		{http.StatusUnprocessableEntity, 502, "upstream_error"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			client := fake(t, 5*time.Second, respond(tt.status, `{"detail":"Model 'x' was not found."}`))
			_, err := client.Predict(context.Background(), testFrames)
			failure := expectFailure(t, err, tt.wantStatus, tt.wantCode, fmt.Sprintf("responded %d", tt.status))
			if failure.Status != tt.status {
				t.Errorf("Status = %d", failure.Status)
			}
			// The service's own explanation reaches the log, not the client.
			if !strings.Contains(err.Error(), "was not found") || strings.Contains(failure.Message, "was not found") {
				t.Errorf("error = %q, message = %q", err, failure.Message)
			}
		})
	}
}

func TestPredictDoesNotFollowRedirects(t *testing.T) {
	var followed bool
	client := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			io.WriteString(w, validResponse) //nolint:errcheck
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	_, err := client.Predict(context.Background(), testFrames)
	expectFailure(t, err, 502, "upstream_error", "responded 307")
	if followed {
		t.Error("the redirect was followed")
	}
}

func TestPredictUnusableBodies(t *testing.T) {
	tests := []struct {
		name, body, message string
	}{
		{"not JSON", `<html>`, "invalid JSON"},
		{"truncated", `{"game-classification":{"modelName":"m"`, "invalid JSON"},
		{"trailing data", validResponse + `x`, "invalid JSON"},
		{"empty", ``, "invalid JSON"},
		{"array", `[]`, "unexpected response"},
		{"no task", `{}`, "unexpected response"},
		{"null task", `{"game-classification":null}`, "unexpected response"},
		{"missing modelName", `{"game-classification":{"framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[]}}`, "unexpected response"},
		{"negative frames", `{"game-classification":{"modelName":"m","framesProcessed":-1,"isOutOfDistribution":false,"oodScore":0,"predictions":[]}}`, "unexpected response"},
		{"missing flag", `{"game-classification":{"modelName":"m","framesProcessed":1,"oodScore":0,"predictions":[]}}`, "unexpected response"},
		{"missing oodScore", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"predictions":[]}}`, "unexpected response"},
		{"missing predictions", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0}}`, "unexpected response"},
		{"predictions not a list", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":{}}}`, "unexpected response"},
		{"prediction without slug", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"name":"A","steamAppId":1,"score":0.5}]}}`, "unexpected response"},
		{"prediction without name", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"slug":"a","steamAppId":1,"score":0.5}]}}`, "unexpected response"},
		{"prediction without score", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"slug":"a","name":"A","steamAppId":1}]}}`, "unexpected response"},
		{"score above 1", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"slug":"a","name":"A","steamAppId":1,"score":1.5}]}}`, "unexpected response"},
		{"fractional app id", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"slug":"a","name":"A","steamAppId":7.5,"score":0.5}]}}`, "unexpected response"},
		{"name not a string", `{"game-classification":{"modelName":"m","framesProcessed":1,"isOutOfDistribution":false,"oodScore":0,"predictions":[{"slug":"a","name":7,"steamAppId":1,"score":0.5}]}}`, "unexpected response"},
		{"too large", `{"game-classification":{"modelName":"` + strings.Repeat("m", maxResponseBytes) + `"}}`, "unexpected response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := fake(t, 5*time.Second, respond(http.StatusOK, tt.body))
			_, err := client.Predict(context.Background(), testFrames)
			expectFailure(t, err, 502, "upstream_error", tt.message)
		})
	}
}

// hang reads the request and then holds the response until the client
// gives up.
func hang(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body) //nolint:errcheck
	select {
	case <-r.Context().Done():
	case <-time.After(10 * time.Second):
	}
}

func TestPredictTimeout(t *testing.T) {
	t.Run("no response", func(t *testing.T) {
		client := fake(t, 50*time.Millisecond, hang)
		_, err := client.Predict(context.Background(), testFrames)
		expectFailure(t, err, 503, "upstream_unavailable", "timed out")
	})
	t.Run("stalled body", func(t *testing.T) {
		client := fake(t, 50*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, validResponse[:40]) //nolint:errcheck
			w.(http.Flusher).Flush()
			hang(w, r)
		})
		_, err := client.Predict(context.Background(), testFrames)
		expectFailure(t, err, 503, "upstream_unavailable", "timed out")
	})
}

func TestPredictUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := NewClient(Options{PredictTimeout: 5 * time.Second})
	_, err := client.Predict(context.Background(), server.URL, testModel, testFrames)
	failure := expectFailure(t, err, 503, "upstream_unavailable", "is unavailable")
	if failure.Status != 0 {
		t.Errorf("Status = %d", failure.Status)
	}
}

// A caller that goes away must stay recognisable, so the router records a
// closed request instead of an upstream outage.
func TestPredictCancelled(t *testing.T) {
	started := make(chan struct{})
	client := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		hang(w, r)
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	_, err := client.Predict(ctx, testFrames)
	if !errors.Is(HTTPError(err), context.Canceled) {
		t.Fatalf("error = %v, want one wrapping context.Canceled", err)
	}
}

func TestEndpoint(t *testing.T) {
	for _, base := range []string{"http://ml.internal:3003", "http://ml.internal:3003/", "https://example.com/ml"} {
		got := endpoint(base, "/predict")
		if want := strings.TrimSuffix(base, "/") + "/predict"; got != want {
			t.Errorf("predict URL for %q = %q, want %q", base, got, want)
		}
	}
}

// The service and the model are chosen per call, and the calls share the
// client's connections.
func TestClientIsSharedAcrossTargets(t *testing.T) {
	var connections atomic.Int32
	var models []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models/prepare" {
			var body struct {
				ModelName string `json:"modelName"`
			}
			json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
			models = append(models, "prepare "+body.ModelName)
			io.WriteString(w, `{"version":"1.0.0","modelName":"m","state":"downloading","error":null,"config":null}`) //nolint:errcheck
			return
		}
		var entries map[string]struct {
			Detection struct {
				ModelName string `json:"modelName"`
			} `json:"detection"`
		}
		json.Unmarshal([]byte(r.FormValue("entries")), &entries) //nolint:errcheck
		models = append(models, "predict "+entries["game-classification"].Detection.ModelName)
		io.WriteString(w, validResponse) //nolint:errcheck
	})
	start := func() *httptest.Server {
		server := httptest.NewUnstartedServer(handler)
		server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				connections.Add(1)
			}
		}
		server.Start()
		t.Cleanup(server.Close)
		return server
	}
	first, second := start(), start()
	client := NewClient(Options{PredictTimeout: 5 * time.Second})
	ctx := context.Background()

	for range 3 {
		for _, model := range []string{"owner/one", "owner/two@main"} {
			if _, err := client.Predict(ctx, first.URL, model, testFrames); err != nil {
				t.Fatalf("Predict: %v", err)
			}
			if _, err := client.PrepareModel(ctx, first.URL, model); err != nil {
				t.Fatalf("PrepareModel: %v", err)
			}
		}
	}
	if got := connections.Load(); got != 1 {
		t.Errorf("12 calls to one service opened %d connections, want 1", got)
	}
	if len(models) != 12 || models[0] != "predict owner/one" || models[1] != "prepare owner/one" ||
		models[2] != "predict owner/two@main" || models[3] != "prepare owner/two@main" {
		t.Errorf("models asked for = %q", models)
	}

	// Another service is another connection, and going back reuses the first.
	if _, err := client.Predict(ctx, second.URL+"/", "owner/one", testFrames); err != nil {
		t.Fatalf("Predict at the second service: %v", err)
	}
	if _, err := client.PrepareModel(ctx, first.URL, "owner/one"); err != nil {
		t.Fatalf("PrepareModel back at the first service: %v", err)
	}
	if got := connections.Load(); got != 2 {
		t.Errorf("two services opened %d connections, want 2", got)
	}
}

// prepared is a /models/prepare answer.
func prepared(state, errorJSON, configJSON string) string {
	return fmt.Sprintf(`{"version":"1.4.2","modelName":%q,"state":%q,"error":%s,"config":%s}`, testModel, state, errorJSON, configJSON)
}

const bundleConfig = `{"modelName":"alloy-game-classifier-v1","numClasses":73,"trainedAt":"2026-12-10T17:46:15Z","architecture":"convnext_tiny"}`

func TestPrepareModel(t *testing.T) {
	trained := time.Date(2026, 12, 10, 17, 46, 15, 0, time.UTC)
	info := &ModelInfo{Name: "alloy-game-classifier-v1", Classes: 73, TrainedAt: &trained}
	tests := []struct {
		name, body string
		want       ModelStatus
	}{
		{"loaded", prepared("loaded", "null", bundleConfig), ModelStatus{ServiceVersion: "1.4.2", State: ModelLoaded, Info: info}},
		{"cached", prepared("cached", "null", bundleConfig), ModelStatus{ServiceVersion: "1.4.2", State: ModelCached, Info: info}},
		{"downloading", prepared("downloading", "null", "null"), ModelStatus{ServiceVersion: "1.4.2", State: ModelDownloading}},
		{"failed", prepared("failed", `"Repository owner/name was not found on Hugging Face."`, "null"),
			ModelStatus{ServiceVersion: "1.4.2", State: ModelFailed, Reason: "Repository owner/name was not found on Hugging Face."}},
		// Only the state is needed; what else is missing is reported as absent.
		{"state alone", `{"state":"cached"}`, ModelStatus{State: ModelCached}},
		{"failed without a reason", `{"state":"failed","error":null}`, ModelStatus{State: ModelFailed}},
		// A reason or a description that does not belong to the state is dropped.
		{"reason while downloading", prepared("downloading", `"stale"`, bundleConfig), ModelStatus{ServiceVersion: "1.4.2", State: ModelDownloading}},
		{"description of a failed model", prepared("failed", `"Broken bundle."`, bundleConfig),
			ModelStatus{ServiceVersion: "1.4.2", State: ModelFailed, Reason: "Broken bundle."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotRequest, gotType, gotBody string
			service := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				gotRequest, gotType, gotBody = r.Method+" "+r.URL.Path, r.Header.Get("Content-Type"), string(body)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tt.body) //nolint:errcheck
			})
			got, err := service.PrepareModel(context.Background())
			if err != nil {
				t.Fatalf("PrepareModel: %v", err)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("status = %+v (info %+v), want %+v", *got, got.Info, tt.want)
			}
			if gotRequest != "POST /models/prepare" || gotType != "application/json" || gotBody != `{"modelName":"alloy-game-v1"}` {
				t.Errorf("request = %s, %s, %s", gotRequest, gotType, gotBody)
			}
		})
	}
}

// Nothing the service says is taken at face value: strings are cleaned and
// cut, and a description that cannot be right is left out.
func TestPrepareModelUntrustedFields(t *testing.T) {
	prepare := func(t *testing.T, body string) *ModelStatus {
		t.Helper()
		got, err := fake(t, 5*time.Second, respond(http.StatusOK, body)).PrepareModel(context.Background())
		if err != nil {
			t.Fatalf("PrepareModel(%s): %v", body, err)
		}
		return got
	}
	config := func(fields string) string { return prepared("loaded", "null", "{"+fields+"}") }

	long := strings.Repeat("é", 5000)
	got := prepare(t, fmt.Sprintf(`{"version":%q,"state":"failed","error":%q}`, long, long))
	if n := utf8.RuneCountInString(got.ServiceVersion); n != maxVersionLength || !strings.HasSuffix(got.ServiceVersion, "…") {
		t.Errorf("version has %d characters: %q", n, got.ServiceVersion)
	}
	if n := utf8.RuneCountInString(got.Reason); n != maxReasonLength || !strings.HasSuffix(got.Reason, "…") {
		t.Errorf("reason has %d characters", n)
	}
	got = prepare(t, `{"version":" 1.0\u0000\u001b[31m ","state":"failed","error":"  Download failed:\n\tconnection‮ reset.\r\n"}`)
	if got.ServiceVersion != "1.0[31m" || got.Reason != "Download failed: connection reset." {
		t.Errorf("cleaned version = %q, reason = %q", got.ServiceVersion, got.Reason)
	}
	got = prepare(t, config(fmt.Sprintf(`"modelName":%q,"numClasses":2`, long)))
	if got.Info == nil || utf8.RuneCountInString(got.Info.Name) != maxModelNameLength || got.Info.Classes != 2 || got.Info.TrainedAt != nil {
		t.Errorf("info = %+v", got.Info)
	}

	// Fields of the wrong type count as absent.
	got = prepare(t, `{"version":7,"state":"failed","error":["a","b"],"config":"none"}`)
	if got.ServiceVersion != "" || got.State != ModelFailed || got.Reason != "" || got.Info != nil {
		t.Errorf("status = %+v", got)
	}

	for _, fields := range []string{
		``,
		`"numClasses":73`,
		`"modelName":"m"`,
		`"modelName":"  ","numClasses":73`,
		`"modelName":null,"numClasses":73`,
		`"modelName":7,"numClasses":73`,
		`"modelName":"m","numClasses":0`,
		`"modelName":"m","numClasses":-3`,
		`"modelName":"m","numClasses":73.5`,
		`"modelName":"m","numClasses":"73"`,
		`"modelName":"m","numClasses":4294967296`,
		`"modelName":"m","numClasses":1e400`,
	} {
		if got := prepare(t, config(fields)); got.State != ModelLoaded || got.Info != nil {
			t.Errorf("config {%s}: status = %+v, info = %+v", fields, got, got.Info)
		}
	}
	for _, body := range []string{prepared("loaded", "null", "null"), prepared("loaded", "null", "[]"), `{"state":"loaded"}`} {
		if got := prepare(t, body); got.State != ModelLoaded || got.Info != nil {
			t.Errorf("%s: status = %+v", body, got)
		}
	}

	times := []struct {
		raw  string
		want string // RFC 3339 in UTC, "" for none
	}{
		{`"2026-12-10T17:46:15Z"`, "2026-12-10T17:46:15Z"},
		{`"2026-12-10T18:46:15.25+01:00"`, "2026-12-10T17:46:15.25Z"},
		{`"2026-12-10t17:46:15z"`, ""},
		{`"2026-12-10T17:46:15"`, ""},
		{`"2026-12-10 17:46:15Z"`, ""},
		{`"2026-12-10"`, ""},
		{`"2026-13-40T17:46:15Z"`, ""},
		{`"yesterday"`, ""},
		{`""`, ""},
		{`null`, ""},
		{`1765388775`, ""},
		// Parses, but its year in UTC has five digits or is negative.
		{`"9999-12-31T23:59:59-01:00"`, ""},
		{`"0000-01-01T00:00:00+01:00"`, ""},
	}
	for _, tt := range times {
		got := prepare(t, config(`"modelName":"m","numClasses":1,"trainedAt":`+tt.raw))
		if got.Info == nil {
			t.Errorf("trainedAt %s: no info", tt.raw)
			continue
		}
		formatted := ""
		if got.Info.TrainedAt != nil {
			formatted = got.Info.TrainedAt.Format(time.RFC3339Nano)
		}
		if formatted != tt.want {
			t.Errorf("trainedAt %s = %q, want %q", tt.raw, formatted, tt.want)
		}
	}
}

func TestPrepareModelStatusFailures(t *testing.T) {
	tests := []struct {
		status     int
		body       string
		wantDetail string
	}{
		{http.StatusBadRequest, `{"detail":"Model name 'a b' is not valid."}`, "Model name 'a b' is not valid."},
		{http.StatusNotFound, `{"detail":"Not Found"}`, "Not Found"},
		{http.StatusInternalServerError, `Internal Server Error`, ""},
		{http.StatusServiceUnavailable, `{"detail":"  Shutting\n down. "}`, "Shutting down."},
		// A validation error's detail is a list: for the log, not for the admin.
		{http.StatusUnprocessableEntity, `{"detail":[{"loc":["body","modelName"],"msg":"Field required"}]}`, ""},
		{http.StatusBadGateway, `<html><body>` + strings.Repeat("proxy error ", 1000) + `</body></html>`, ""},
		{http.StatusBadRequest, `{"detail":"` + strings.Repeat("x", 1000) + `"}`, strings.Repeat("x", maxReasonLength-1) + "…"},
		// An answer that is not 200 is not a status, whatever it holds.
		{http.StatusAccepted, prepared("downloading", "null", "null"), ""},
		{http.StatusNoContent, ``, ""},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			_, err := fake(t, 5*time.Second, respond(tt.status, tt.body)).PrepareModel(context.Background())
			var failure *Error
			if !errors.As(err, &failure) {
				t.Fatalf("error = %v, want an *Error", err)
			}
			if failure.Status != tt.status || failure.Message != fmt.Sprintf("Game identification service responded %d", tt.status) ||
				failure.Detail != tt.wantDetail {
				t.Errorf("failure = %d %q, detail %q", failure.Status, failure.Message, failure.Detail)
			}
			if len(err.Error()) > maxErrorDetailBytes+100 {
				t.Errorf("the error carries %d bytes of the response", len(err.Error()))
			}
		})
	}
}

func TestPrepareModelDoesNotFollowRedirects(t *testing.T) {
	var followed bool
	service := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			io.WriteString(w, prepared("loaded", "null", bundleConfig)) //nolint:errcheck
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	_, err := service.PrepareModel(context.Background())
	expectFailure(t, err, 502, "upstream_error", "responded 307")
	if followed {
		t.Error("the redirect was followed")
	}
}

func TestPrepareModelUnusableBodies(t *testing.T) {
	tests := []struct {
		name, body, message string
	}{
		{"not JSON", `<html>`, "invalid JSON"},
		{"truncated", `{"version":"1.0.0","state":"loa`, "invalid JSON"},
		{"trailing data", prepared("loaded", "null", bundleConfig) + `x`, "invalid JSON"},
		{"empty", ``, "invalid JSON"},
		{"array", `[]`, "unexpected response"},
		{"string", `"loaded"`, "unexpected response"},
		{"no state", `{"version":"1.0.0"}`, "unexpected response"},
		{"null state", `{"state":null}`, "unexpected response"},
		{"state not a string", `{"state":1}`, "unexpected response"},
		{"unknown state", prepared("warming", "null", "null"), "unexpected response"},
		{"state in another case", prepared("Loaded", "null", bundleConfig), "unexpected response"},
		{"too large", prepared("failed", `"`+strings.Repeat("e", maxStatusBytes)+`"`, "null"), "unexpected response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := fake(t, 5*time.Second, respond(http.StatusOK, tt.body)).PrepareModel(context.Background())
			failure := expectFailure(t, err, 502, "upstream_error", tt.message)
			if failure.Detail != "" {
				t.Errorf("detail = %q", failure.Detail)
			}
		})
	}
}

func TestPrepareModelTimeout(t *testing.T) {
	t.Run("no response", func(t *testing.T) {
		_, err := fake(t, 50*time.Millisecond, hang).PrepareModel(context.Background())
		expectFailure(t, err, 503, "upstream_unavailable", "timed out")
	})
	t.Run("stalled body", func(t *testing.T) {
		service := fake(t, 50*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"version":"1.0.0",`) //nolint:errcheck
			w.(http.Flusher).Flush()
			hang(w, r)
		})
		_, err := service.PrepareModel(context.Background())
		expectFailure(t, err, 503, "upstream_unavailable", "timed out")
	})
	// Five seconds unless the options say otherwise.
	if got := NewClient(Options{}).prepareTimeout; got != 5*time.Second {
		t.Errorf("default timeout = %v", got)
	}
}

func TestPrepareModelUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err := NewClient(Options{}).PrepareModel(context.Background(), server.URL, testModel)
	failure := expectFailure(t, err, 503, "upstream_unavailable", "is unavailable")
	if failure.Status != 0 || failure.Detail != "" {
		t.Errorf("failure = %+v", failure)
	}
}

func TestPrepareModelCancelled(t *testing.T) {
	started := make(chan struct{})
	service := fake(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		hang(w, r)
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	if _, err := service.PrepareModel(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want one wrapping context.Canceled", err)
	}
}
