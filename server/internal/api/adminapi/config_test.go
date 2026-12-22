package adminapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// adminOperations is one request per admin operation, for the auth checks.
var adminOperations = []struct {
	op, method, path string
}{
	{"listAdminGames", "GET", "/admin/games"},
	{"createAdminGame", "POST", "/admin/games"},
	{"updateAdminGame", "PATCH", "/admin/games/00000000-0000-4000-8000-000000000000"},
	{"deleteAdminGame", "DELETE", "/admin/games/00000000-0000-4000-8000-000000000000"},
	{"listAdminGameArtwork", "GET", "/admin/games/00000000-0000-4000-8000-000000000000/artwork?role=hero"},
	{"replaceAdminGameAsset", "PUT", "/admin/games/00000000-0000-4000-8000-000000000000/assets/hero"},
	{"deleteAdminGameAsset", "DELETE", "/admin/games/00000000-0000-4000-8000-000000000000/assets/hero"},
	{"getAdminConfig", "GET", "/admin/config"},
	{"replaceAdminUploadLimits", "PUT", "/admin/config/upload-limits"},
	{"replaceAdminLimits", "PUT", "/admin/config/limits"},
	{"updateAdminAuthConfig", "PATCH", "/admin/config/auth"},
	{"replaceAdminOidcConfig", "PUT", "/admin/config/oidc"},
	{"updateAdminAppearanceConfig", "PATCH", "/admin/config/appearance"},
	{"updateAdminTranscodingConfig", "PATCH", "/admin/config/transcoding"},
	{"updateAdminGameIdentificationConfig", "PATCH", "/admin/config/game-identification"},
	{"getAdminGameIdentificationStatus", "GET", "/admin/game-identification/status"},
	{"getAdminTranscodingCapabilities", "GET", "/admin/transcoding/capabilities"},
}

func TestAdminOperationsRequireAdmin(t *testing.T) {
	f := newFixture(t)
	for _, tc := range adminOperations {
		t.Run(tc.op, func(t *testing.T) {
			spectest.CheckError(t, f.Client.Do(tc.method, "/api/v1"+tc.path, map[string]any{}), tc.op, http.StatusUnauthorized, "unauthorized")
			spectest.CheckError(t, f.user.Do(tc.method, "/api/v1"+tc.path, map[string]any{}), tc.op, http.StatusForbidden, "forbidden")
		})
	}
}

func adminConfig(t testing.TB, res *testutil.Response, op string) config.AdminConfig {
	t.Helper()
	spectest.Check(t, res.Expect(t, http.StatusOK), op)
	out := testutil.ReadJSON[config.AdminConfig](t, res)
	return out
}

func TestReplaceAdminUploadLimits(t *testing.T) {
	f := newFixture(t)
	const op = "replaceAdminUploadLimits"
	cfg := adminConfig(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
		spectest.Request(t, op, map[string]any{"gameAssetMaxBytes": 2048})), op)
	if cfg.UploadLimits.GameAssetMaxBytes != 2048 || cfg.UploadLimits.AvatarMaxBytes != cfg.Defaults.UploadLimits.AvatarMaxBytes {
		t.Errorf("upload limits %+v", cfg.UploadLimits)
	}

	spectest.Check(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
		map[string]any{"screenshotMaxBytes": 0}), op).ExpectIssue(t, "screenshotMaxBytes")
	spectest.Check(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
		map[string]any{"avatarMaxBytes": "10"}), op).ExpectIssue(t, "avatarMaxBytes")
}

func TestReplaceAdminLimits(t *testing.T) {
	f := newFixture(t)
	const op = "replaceAdminLimits"
	cfg := adminConfig(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/limits",
		spectest.Request(t, op, map[string]any{"defaultStorageQuotaBytes": nil, "uploadTtlSec": 600})), op)
	if cfg.Limits.DefaultStorageQuotaBytes != nil || cfg.Limits.UploadTTLSec != 600 {
		t.Errorf("limits %+v", cfg.Limits)
	}
	spectest.Check(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/limits",
		map[string]any{"uploadTtlSec": 10}), op).ExpectIssue(t, "uploadTtlSec")
}

// null has no fields either, and a replace fills every missing field with its
// default.
func TestReplaceLimitsRefusesNull(t *testing.T) {
	f := newFixture(t)
	adminConfig(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/limits",
		map[string]any{"defaultStorageQuotaBytes": 1 << 30, "uploadTtlSec": 600}), "replaceAdminLimits")
	adminConfig(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/upload-limits",
		map[string]any{"avatarMaxBytes": 2048}), "replaceAdminUploadLimits")

	for op, path := range map[string]string{
		"replaceAdminLimits":       "/api/v1/admin/config/limits",
		"replaceAdminUploadLimits": "/api/v1/admin/config/upload-limits",
	} {
		spectest.CheckError(t, f.admin.Do(http.MethodPut, path, json.RawMessage(" null ")), op, http.StatusBadRequest, "validation_failed")
	}
	cfg := adminConfig(t, f.admin.Get("/api/v1/admin/config"), "getAdminConfig")
	if q := cfg.Limits.DefaultStorageQuotaBytes; q == nil || *q != 1<<30 || cfg.Limits.UploadTTLSec != 600 || cfg.UploadLimits.AvatarMaxBytes != 2048 {
		t.Errorf("a null body changed the limits: %+v, %+v", cfg.Limits, cfg.UploadLimits)
	}

	// {} is how a client asks for the defaults.
	cfg = adminConfig(t, f.admin.Do(http.MethodPut, "/api/v1/admin/config/limits", map[string]any{}), "replaceAdminLimits")
	if cfg.Limits.DefaultStorageQuotaBytes != nil || cfg.Limits.UploadTTLSec == 600 {
		t.Errorf("limits after {}: %+v", cfg.Limits)
	}
}

func TestUpdateAdminAuthConfig(t *testing.T) {
	f := newFixture(t)
	const op = "updateAdminAuthConfig"
	path := "/api/v1/admin/config/auth"
	if cfg := adminConfig(t, f.admin.Get("/api/v1/admin/config"), "getAdminConfig"); cfg.AuthBaseURL != "http://localhost:2552" || !cfg.PasskeyEnabled {
		t.Errorf("initial auth %+v", cfg)
	}

	spectest.CheckError(t, f.admin.Do(http.MethodPatch, path, map[string]any{}), op, http.StatusBadRequest, "validation_failed")

	// Neither passkeys nor a usable OIDC provider would remain.
	spectest.CheckError(t, f.admin.Do(http.MethodPatch, path, map[string]any{"passkeyEnabled": false}),
		op, http.StatusConflict, "sign_in_method_required")

	// The lockout check runs on every save, under the admin-access lock.
	var seen []config.SignInMethods
	f.setLockout(func(next config.SignInMethods) error {
		seen = append(seen, next)
		return config.AdminSignInMethodRequired()
	})
	spectest.CheckError(t, f.admin.Do(http.MethodPatch, path, map[string]any{"openRegistrations": true}),
		op, http.StatusConflict, "admin_sign_in_method_required")
	if len(seen) != 1 || !seen[0].PasskeyEnabled || seen[0].OIDCUsable {
		t.Errorf("lockout saw %+v", seen)
	}
	if f.deps.Config.OpenRegistrations() {
		t.Error("refused save was applied")
	}

	f.setLockout(func(config.SignInMethods) error { return nil })
	runs := f.lockRuns.Load()
	cfg := adminConfig(t, f.admin.Do(http.MethodPatch, path,
		spectest.Request(t, op, map[string]any{"openRegistrations": true, "requireAuthToBrowse": true})), op)
	if !cfg.OpenRegistrations || !cfg.RequireAuthToBrowse || !cfg.PasskeyEnabled {
		t.Errorf("auth after save %+v", cfg)
	}
	if f.lockRuns.Load() != runs+1 {
		t.Error("save did not take the admin-access lock")
	}
}

func TestReplaceAdminOidcConfig(t *testing.T) {
	f := newFixture(t)
	const op = "replaceAdminOidcConfig"
	path := "/api/v1/admin/config/oidc"

	spectest.Check(t, f.admin.Do(http.MethodPut, path, map[string]any{"enabled": true}), op).ExpectIssue(t, "clientId")

	provider := map[string]any{
		"enabled":      true,
		"displayName":  "Example",
		"clientId":     "funkbild",
		"issuerUrl":    "https://idp.example.com",
		"clientSecret": "s3cret",
	}
	f.setLockout(func(config.SignInMethods) error { return config.AdminSignInMethodRequired() })
	spectest.CheckError(t, f.admin.Do(http.MethodPut, path, provider), op, http.StatusConflict, "admin_sign_in_method_required")

	f.setLockout(func(config.SignInMethods) error { return nil })
	cfg := adminConfig(t, f.admin.Do(http.MethodPut, path, spectest.Request(t, op, provider)), op)
	if !cfg.OIDC.Enabled || cfg.OIDC.ClientID != "funkbild" || cfg.OIDC.ClientSecretSource != config.SecretFromSettings {
		t.Errorf("oidc after save %+v", cfg.OIDC)
	}

	// The provider decides who signs in and with which groups, so
	// instance:manage alone may read the settings but not point it elsewhere.
	testutil.Exec(t, f.Pool, `insert into permission_group (slug, name, permissions) values ('config', 'Config', ARRAY['instance:manage'])`)
	_, configOnly := f.NewUser(testutil.UserOptions{Groups: []string{"config"}})
	adminConfig(t, configOnly.Get("/api/v1/admin/config"), "getAdminConfig")
	spectest.CheckError(t, configOnly.Do(http.MethodPut, path, provider), op, http.StatusForbidden, "forbidden")

	// With passkeys off, OIDC is the only way in: disabling it is refused.
	f.admin.Do(http.MethodPatch, "/api/v1/admin/config/auth", map[string]any{"passkeyEnabled": false}).
		Expect(t, http.StatusOK)
	spectest.CheckError(t, f.admin.Do(http.MethodPut, path, map[string]any{}), op, http.StatusConflict, "sign_in_method_required")
}

func TestUpdateAdminAppearanceConfig(t *testing.T) {
	f := newFixture(t)
	const op = "updateAdminAppearanceConfig"
	path := "/api/v1/admin/config/appearance"

	cfg := adminConfig(t, f.admin.Do(http.MethodPatch, path, spectest.Request(t, op, map[string]any{
		"loginSplash": map[string]any{"blurPx": 12},
	})), op)
	if cfg.Appearance.LoginSplash.BlurPx != 12 {
		t.Errorf("appearance %+v", cfg.Appearance)
	}
	adminConfig(t, f.admin.Do(http.MethodPatch, path, map[string]any{}), op)

	spectest.Check(t, f.admin.Do(http.MethodPatch, path,
		map[string]any{"loginSplash": map[string]any{"blurPx": 100}}), op).ExpectIssue(t, "loginSplash.blurPx")
}

func TestUpdateAdminTranscodingConfig(t *testing.T) {
	f := newFixture(t)
	const op = "updateAdminTranscodingConfig"
	path := "/api/v1/admin/config/transcoding"

	// Clients may still send the quality, which only the environment sets.
	cfg := adminConfig(t, f.admin.Do(http.MethodPatch, path,
		spectest.Request(t, op, map[string]any{"audioBitrateKbps": 192, "quality": 30})), op)
	if cfg.Transcoding.AudioBitrateKbps != 192 || f.hookRuns.Load() != 1 {
		t.Errorf("transcoding %+v, hook runs %d", cfg.Transcoding, f.hookRuns.Load())
	}

	spectest.Check(t, f.admin.Do(http.MethodPatch, path, map[string]any{"videoCodec": "mpeg2"}), op).ExpectIssue(t, "videoCodec")
	if f.hookRuns.Load() != 1 {
		t.Error("hook ran for a refused save")
	}
}

func TestGetAdminTranscodingCapabilities(t *testing.T) {
	f := newFixture(t)
	const op = "getAdminTranscodingCapabilities"
	// A binary that cannot be started still answers: no version, every
	// encoder missing. Probing a real ffmpeg is the media package's test.
	tools := &media.Tools{FFmpeg: "/nonexistent/ffmpeg", FFprobe: "/nonexistent/ffprobe", Logger: logx.Discard()}
	deps := f.deps
	deps.Media = tools
	router := httpx.NewRouter("/api/v1")
	deps.Register(router)
	client := testutil.ServeSite(t, f.Pool, router).SignedIn(f.adminID)

	for _, query := range []string{"", "?refresh=true", "?refresh=yes"} {
		res := spectest.Check(t, client.Get("/api/v1/admin/transcoding/capabilities"+query).Expect(t, http.StatusOK), op)
		var body struct {
			FFmpegPath string  `json:"ffmpegPath"`
			Version    *string `json:"version"`
			Encoders   []struct {
				Status string `json:"status"`
			} `json:"encoders"`
		}
		res.JSON(t, &body)
		if body.FFmpegPath != tools.FFmpeg || body.Version != nil || len(body.Encoders) != 15 {
			t.Fatalf("capabilities %s", res.Body)
		}
		for _, encoder := range body.Encoders {
			if encoder.Status != media.EncoderMissing {
				t.Fatalf("encoder status %q", encoder.Status)
			}
		}
	}
}
