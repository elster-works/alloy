package adminapi_test

import (
	"net/http"
	"testing"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestWellKnownDiscovery(t *testing.T) {
	f := newFixture(t)

	res := f.Client.Get("/.well-known/funkbild").Expect(t, http.StatusOK)
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin %q", got)
	}
	if vary := res.Header.Values("Vary"); len(vary) != 0 {
		t.Errorf("Vary %q, want none", vary)
	}
	var body struct {
		Product    string `json:"product"`
		Version    string `json:"version"`
		APIVersion int    `json:"apiVersion"`
		Endpoints  struct {
			API string `json:"api"`
			Web string `json:"web"`
		} `json:"endpoints"`
	}
	res.JSON(t, &body)
	if body.Product != "funkbild" || body.Version != testVersion || body.APIVersion != 1 {
		t.Errorf("well-known body: %+v", body)
	}
	if body.Endpoints.API != "https://funkbild.example/api/v1" || body.Endpoints.Web != "https://funkbild.example" {
		t.Errorf("well-known endpoints: %+v", body.Endpoints)
	}
}

func TestGetInstance(t *testing.T) {
	f := newFixture(t)

	res := spectest.Check(t, f.Client.Get("/api/v1/instance").Expect(t, http.StatusOK), "getInstance")
	if got := res.Header.Get("Cache-Control"); got != "public, max-age=60, stale-while-revalidate=300" {
		t.Errorf("Cache-Control %q", got)
	}
	if etag := res.Header.Get("ETag"); etag == "" {
		t.Error("missing ETag")
	} else {
		f.Client.Get("/api/v1/instance", "If-None-Match", etag).Expect(t, http.StatusNotModified)
	}
	if vary := res.Header.Values("Vary"); len(vary) != 0 {
		t.Errorf("Vary %q, want none", vary)
	}
	var body struct {
		Version                   string              `json:"version"`
		UploadLimits              config.UploadLimits `json:"uploadLimits"`
		GameIdentificationEnabled *bool               `json:"gameIdentificationEnabled"`
	}
	res.JSON(t, &body)
	if body.Version != testVersion || body.UploadLimits != f.deps.Config.UploadLimits() {
		t.Errorf("body %+v", body)
	}
	if body.GameIdentificationEnabled == nil || *body.GameIdentificationEnabled {
		t.Errorf("gameIdentificationEnabled without a classifier: %s", res.Body)
	}

	// Admin changes apply immediately.
	f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
		spectest.Request(t, "replaceAdminUploadLimits", map[string]any{"avatarMaxBytes": 12345})).
		Expect(t, http.StatusOK)
	f.Client.Get("/api/v1/instance").Expect(t, http.StatusOK).JSON(t, &body)
	if body.UploadLimits.AvatarMaxBytes != 12345 {
		t.Errorf("avatarMaxBytes %d after save", body.UploadLimits.AvatarMaxBytes)
	}
}

// gameIdentificationEnabled follows the admin setting from the next request
// on: enabled, with a classifier URL.
func TestGetInstanceFollowsGameIdentification(t *testing.T) {
	f := newFixture(t)
	enabled := func() bool {
		t.Helper()
		var body struct {
			GameIdentificationEnabled bool `json:"gameIdentificationEnabled"`
		}
		spectest.Check(t, f.Client.Get("/api/v1/instance").Expect(t, http.StatusOK), "getInstance").JSON(t, &body)
		return body.GameIdentificationEnabled
	}
	steps := []struct {
		patch map[string]any
		want  bool
	}{
		{map[string]any{"url": "http://ml.internal:3003"}, true},
		{map[string]any{"model": "local-bundle"}, true},
		{map[string]any{"enabled": false}, false},
		{map[string]any{"enabled": true, "url": nil}, false},
		{map[string]any{"url": "http://ml.internal:3003"}, true},
		{map[string]any{"url": " "}, false},
	}
	if enabled() {
		t.Fatal("enabled without a classifier URL")
	}
	for _, step := range steps {
		f.admin.Do(http.MethodPatch, "/api/v1/admin/config/game-identification", step.patch).Expect(t, http.StatusOK)
		if got := enabled(); got != step.want {
			t.Fatalf("after %v: gameIdentificationEnabled = %v, want %v", step.patch, got, step.want)
		}
	}
}

func TestGetPublicAuthConfig(t *testing.T) {
	f := newFixture(t)
	res := spectest.Check(t, f.Client.Get("/api/v1/instance/auth").Expect(t, http.StatusOK), "getPublicAuthConfig")
	var body struct {
		PasskeyEnabled bool `json:"passkeyEnabled"`
	}
	res.JSON(t, &body)
	if !body.PasskeyEnabled {
		t.Errorf("passkeyEnabled false: %s", res.Body)
	}
}

func TestListLoginBackdrops(t *testing.T) {
	f := newFixture(t)
	author := f.adminID
	thumb := "aa/bb/thumb.jpg"
	shown := f.insertClip(author, nil, "ready", "public", &thumb)
	f.insertClip(author, nil, "ready", "private", &thumb)
	f.insertClip(author, nil, "processing", "public", &thumb)
	f.insertClip(author, nil, "ready", "public", nil)
	disabled := testutil.Value[string](t, f.Pool, `insert into "user" (username, status, disabled_at) values ('gone', 'disabled', now()) returning id::text`)
	f.insertClip(disabled, nil, "ready", "public", &thumb)

	// The backdrop is off by default: no clips.
	res := spectest.Check(t, f.Client.Get("/api/v1/instance/login-backdrops").Expect(t, http.StatusOK), "listLoginBackdrops")
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	if len(testutil.ItemIDs(t, res)) != 0 {
		t.Fatalf("items while disabled: %s", res.Body)
	}

	f.admin.Do(http.MethodPatch, "/api/v1/admin/config/appearance",
		map[string]any{"loginSplash": map[string]any{"enabled": true}}).Expect(t, http.StatusOK)
	res = spectest.Check(t, f.Client.Get("/api/v1/instance/login-backdrops").Expect(t, http.StatusOK), "listLoginBackdrops")
	if ids := testutil.ItemIDs(t, res); len(ids) != 1 || ids[0] != shown {
		t.Fatalf("items %s, want only %s", res.Body, shown)
	}
}
