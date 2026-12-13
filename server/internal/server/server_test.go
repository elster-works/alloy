package server_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"

	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/server"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func newApp(t *testing.T) *server.App {
	t.Helper()
	return newAppWith(t, nil)
}

func newAppWith(t *testing.T, overrides map[string]string) *server.App {
	t.Helper()
	vars := map[string]string{"ALLOY_REQUIRE_AUTH_TO_BROWSE": "false"}
	for name, value := range overrides {
		vars[name] = value
	}
	e := testutil.Env(t, testutil.DatabaseURL(t), vars)
	t.Cleanup(server.SetSteamGridDBBaseURL(fakeSteamGridDB(t)))
	app, err := server.New(context.Background(), e, logx.Discard())
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	t.Cleanup(app.Close)
	if err := app.Start(context.Background()); err != nil {
		t.Fatalf("start app: %v", err)
	}
	return app
}

func TestRoutesMatchSpec(t *testing.T) {
	app := newApp(t)
	routes := app.Router.Routes()
	spectest.AssertRoutesInSpec(t, routes)
	spectest.AssertSpecCovered(t, routes)
}

func TestServesThroughFullStack(t *testing.T) {
	app := newApp(t)
	client := testutil.Serve(t, app.Handler())

	client.Get("/health").Expect(t, 200)
	for _, path := range []string{
		"/api/auth/oauth2/callback/oidc", "/api/oembed", "/api/assets/users/a", "/api/assets/games/a",
		"/api/clips/id/thumbnail", "/api/clips/id/source/file", "/api/clips/id/rendition/720p/file.mp4",
	} {
		client.Get(path).Expect(t, http.StatusNotFound)
	}
	client.Get("/.well-known/alloy").Expect(t, 200)
	spectest.Check(t, client.Get("/api/v1/feed").Expect(t, 200), "listFeed")
	spectest.Check(t, client.Get("/api/v1/instance/auth").Expect(t, 200), "getPublicAuthConfig")
	spectest.Check(t, client.Get("/api/v1/games").Expect(t, 200), "listGames")
	spectest.Check(t, client.Get("/api/v1/auth/session").Expect(t, 200), "getSession")
	spectest.Check(t, client.Get("/api/v1/setup").Expect(t, 200), "getSetupStatus")
	spectest.Check(t, client.Get("/api/v1/admin/config").Expect(t, 401), "getAdminConfig")
	if code := client.Get("/api/v1/nope").Expect(t, 404).ErrorCode(); code != "not_found" {
		t.Errorf("unknown API path: code %q", code)
	}
}

// Game identification follows the admin settings through the whole stack:
// ALLOY_ML_URL and ALLOY_ML_MODEL are their defaults, and a saved change
// applies to the instance metadata, identifyGame and the status read without
// a restart.
func TestGameIdentificationFollowsSettings(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent := r.FormValue("entries")
		if r.URL.Path == "/models/prepare" {
			body, _ := io.ReadAll(r.Body)
			sent = string(body)
		}
		mu.Lock()
		requests = append(requests, r.URL.Path+" "+sent)
		mu.Unlock()
		if r.URL.Path == "/models/prepare" {
			io.WriteString(w, `{"version":"1.4.2","modelName":"m","state":"loaded","error":null,
				"config":{"modelName":"bundle","numClasses":73,"trainedAt":"2026-12-10T17:46:15Z","architecture":"a"}}`) //nolint:errcheck
			return
		}
		io.WriteString(w, `{"game-classification":{"modelName":"m","framesProcessed":1,
			"isOutOfDistribution":true,"oodScore":-1,"predictions":[]}}`) //nolint:errcheck
	}))
	t.Cleanup(classifier.Close)
	lastRequest := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(requests) == 0 {
			return ""
		}
		return requests[len(requests)-1]
	}

	type session struct {
		app         *server.App
		user, admin *testutil.Client
	}
	start := func(vars map[string]string) session {
		t.Helper()
		app := newAppWith(t, vars)
		client := testutil.Serve(t, app.Handler())
		user := testutil.CreateUser(t, app.DB, testutil.UserOptions{})
		admin := testutil.CreateUser(t, app.DB, testutil.UserOptions{Role: "admin"})
		return session{
			app:   app,
			user:  client.As(testutil.SessionCookie(t, app.DB, user.ID)),
			admin: client.As(testutil.SessionCookie(t, app.DB, admin.ID)),
		}
	}
	enabled := func(s session) bool {
		t.Helper()
		var instance struct {
			GameIdentificationEnabled bool `json:"gameIdentificationEnabled"`
		}
		spectest.Check(t, s.user.Get("/api/v1/instance").Expect(t, 200), "getInstance").JSON(t, &instance)
		return instance.GameIdentificationEnabled
	}
	identify := func(s session) *testutil.Response {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", multipart.FileContentDisposition("frames", "frame.png"))
		header.Set("Content-Type", "image/png")
		part, _ := form.CreatePart(header)
		// A PNG header declaring 16×16.
		part.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x10\x08\x02\x00\x00\x00")) //nolint:errcheck
		form.Close()
		return s.user.Do("POST", "/api/v1/games/identify", &body, "Content-Type", form.FormDataContentType())
	}
	state := func(s session) string {
		t.Helper()
		var status struct {
			State string `json:"state"`
			Model string `json:"model"`
		}
		spectest.Check(t, s.admin.Get("/api/v1/admin/game-identification/status").Expect(t, 200), "getAdminGameIdentificationStatus").JSON(t, &status)
		return status.State + " " + status.Model
	}
	save := func(s session, patch map[string]any) {
		t.Helper()
		const op = "updateAdminGameIdentificationConfig"
		res := s.admin.Do("PATCH", "/api/v1/admin/config/game-identification", spectest.Request(t, op, patch))
		spectest.Check(t, res.Expect(t, 200), op)
	}
	expectDisabled := func(s session, when string) {
		t.Helper()
		code := spectest.Check(t, identify(s).Expect(t, 503), "identifyGame").ErrorCode()
		if enabled(s) || code != "game_identification_disabled" {
			t.Fatalf("%s: enabled = %v, code %q", when, enabled(s), code)
		}
	}
	expectIdentified := func(s session, when, model string) {
		t.Helper()
		spectest.Check(t, identify(s).Expect(t, 200), "identifyGame")
		if request := lastRequest(); !enabled(s) || !strings.HasPrefix(request, "/predict ") || !strings.Contains(request, `"modelName":"`+model+`"`) {
			t.Fatalf("%s: enabled = %v, classifier got %s", when, enabled(s), request)
		}
	}

	// No variables: on by default, but there is no classifier.
	plain := start(nil)
	expectDisabled(plain, "without ALLOY_ML_URL")
	if got := state(plain); got != "unconfigured zekurio/alloy-game-classifier-v1" {
		t.Fatalf("status without ALLOY_ML_URL = %q", got)
	}
	// An admin points the running server at a classifier.
	save(plain, map[string]any{"url": classifier.URL + "/"})
	expectIdentified(plain, "after saving a url", "zekurio/alloy-game-classifier-v1")
	save(plain, map[string]any{"model": "owner/name@main"})
	expectIdentified(plain, "after saving a model", "owner/name@main")
	if got, request := state(plain), lastRequest(); got != "ready owner/name@main" || request != `/models/prepare {"modelName":"owner/name@main"}` {
		t.Fatalf("status after saving = %q, classifier got %s", got, request)
	}
	save(plain, map[string]any{"enabled": false})
	expectDisabled(plain, "after disabling")
	if got := state(plain); got != "disabled owner/name@main" {
		t.Fatalf("status after disabling = %q", got)
	}

	// The variables alone turn it on, and a saved value overrides them.
	fromEnv := start(map[string]string{"ALLOY_ML_URL": classifier.URL + "/", "ALLOY_ML_MODEL": "custom-model"})
	expectIdentified(fromEnv, "with ALLOY_ML_URL", "custom-model")
	save(fromEnv, map[string]any{"url": nil})
	expectDisabled(fromEnv, "after removing the url")
	if got := state(fromEnv); got != "unconfigured custom-model" {
		t.Fatalf("status after removing the url = %q", got)
	}
}
