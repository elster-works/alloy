package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	logs *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{t: t, pool: testutil.DB(t), logs: &bytes.Buffer{}}
}

// load builds a store on the fixture's database with the given FUNKBILD_*
// variables, as a server restart would.
func (f *fixture) load(vars map[string]string) *Store {
	f.t.Helper()
	f.logs.Reset()
	e := testutil.Env(f.t, fakeDatabaseURL, vars)
	s, err := Load(context.Background(), f.pool, e, logx.NewWriter(f.logs, false))
	if err != nil {
		f.t.Fatalf("load: %v", err)
	}
	return s
}

// row returns the stored JSON of a key, or "" when there is no row.
func (f *fixture) row(key string) string {
	f.t.Helper()
	var value []byte
	err := f.pool.QueryRow(context.Background(), `select value from instance_setting where key = $1`, key).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	testutil.NoError(f.t, err)
	return compactJSON(f.t, value)
}

func (f *fixture) setRow(key, value string) {
	f.t.Helper()
	testutil.NoError(f.t, writeSetting(context.Background(), f.pool, key, json.RawMessage(value)))
}

// compactJSON normalizes key order and spacing for comparisons.
func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	parsed, err := decodeTree(raw)
	testutil.NoError(t, err)
	return string(marshalJSON(parsed))
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

func wantAPIError(t *testing.T, err error, status int, code string) *httpx.Error {
	t.Helper()
	apiErr, ok := httpx.AsError(err)
	if !ok || apiErr.Status != status || apiErr.Code != code {
		t.Fatalf("err = %v, want %d %s", err, status, code)
	}
	return apiErr
}

func issuePaths(t *testing.T, err error) []string {
	t.Helper()
	apiErr := wantAPIError(t, err, 400, "validation_failed")
	var paths []string
	for _, issue := range apiErr.Details.(map[string]any)["issues"].([]httpx.Issue) {
		paths = append(paths, issue.Path)
	}
	return paths
}

func TestLoadEmptyDatabase(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	if !reflect.DeepEqual(s.Values(), builtinValues()) {
		t.Fatalf("values = %+v", s.Values())
	}
	if !s.PasskeyEnabled() || s.OpenRegistrations() || !s.RequireAuthToBrowse() || s.OIDCUsable() || s.SetupComplete() {
		t.Fatal("unexpected built-in getters")
	}
}

func TestOverrideLayering(t *testing.T) {
	f := newFixture(t)
	vars := map[string]string{"FUNKBILD_UPLOAD_TTL_SEC": "1200", "FUNKBILD_LOGIN_SPLASH_BLUR_PX": "10"}
	s := f.load(vars)
	if s.Limits().UploadTTLSec != 1200 {
		t.Fatalf("env default not applied: %d", s.Limits().UploadTTLSec)
	}

	if _, err := s.ReplaceLimits(context.Background(), decode[LimitsRequest](t, `{"uploadTtlSec":300}`)); err != nil {
		t.Fatal(err)
	}
	if s.Limits().UploadTTLSec != 300 || s.Defaults().Limits.UploadTTLSec != 1200 {
		t.Fatalf("saved value must win over env: %d / %d", s.Limits().UploadTTLSec, s.Defaults().Limits.UploadTTLSec)
	}
	if got := f.row("limits"); got != `{"uploadTtlSec":300}` {
		t.Fatalf("row = %s", got)
	}

	// Saved values survive a restart and are reported as overriding env.
	s = f.load(vars)
	if s.Limits().UploadTTLSec != 300 {
		t.Fatalf("after reload = %d", s.Limits().UploadTTLSec)
	}
	if !strings.Contains(f.logs.String(), "FUNKBILD_UPLOAD_TTL_SEC is set, but a value saved in the admin settings overrides it.") {
		t.Fatalf("missing override log: %s", f.logs.String())
	}
	if strings.Contains(f.logs.String(), "FUNKBILD_LOGIN_SPLASH_BLUR_PX") {
		t.Fatalf("logged a variable nothing overrides: %s", f.logs.String())
	}

	// Without the env variable the saved value still applies over the
	// built-in.
	s = f.load(nil)
	if s.Limits().UploadTTLSec != 300 || s.Defaults().Limits.UploadTTLSec != 900 {
		t.Fatalf("without env = %d / %d", s.Limits().UploadTTLSec, s.Defaults().Limits.UploadTTLSec)
	}
}

func TestPutResetsOmittedFields(t *testing.T) {
	f := newFixture(t)
	s := f.load(map[string]string{"FUNKBILD_UPLOAD_AVATAR_MAX_BYTES": "1000"})
	ctx := context.Background()

	if _, err := s.ReplaceUploadLimits(ctx, decode[UploadLimitsRequest](t, `{"avatarMaxBytes":2000,"bannerMaxBytes":3000}`)); err != nil {
		t.Fatal(err)
	}
	if got := f.row("uploadLimits"); got != `{"avatarMaxBytes":2000,"bannerMaxBytes":3000}` {
		t.Fatalf("row = %s", got)
	}
	// A field left out of a PUT goes back to its default (env, else
	// built-in).
	cfg, err := s.ReplaceUploadLimits(ctx, decode[UploadLimitsRequest](t, `{"bannerMaxBytes":3000}`))
	testutil.NoError(t, err)
	if cfg.UploadLimits.AvatarMaxBytes != 1000 || cfg.UploadLimits.BannerMaxBytes != 3000 {
		t.Fatalf("limits = %+v", cfg.UploadLimits)
	}
	if got := f.row("uploadLimits"); got != `{"bannerMaxBytes":3000}` {
		t.Fatalf("row = %s", got)
	}

	// Limits: null is a value (unlimited), absent resets.
	s2 := f.load(map[string]string{"FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES": "5000"})
	if _, err := s2.ReplaceLimits(ctx, decode[LimitsRequest](t, `{"defaultStorageQuotaBytes":null}`)); err != nil {
		t.Fatal(err)
	}
	if s2.Limits().DefaultStorageQuotaBytes != nil || f.row("limits") != `{"defaultStorageQuotaBytes":null}` {
		t.Fatalf("quota = %v, row = %s", s2.Limits().DefaultStorageQuotaBytes, f.row("limits"))
	}
	if _, err := s2.ReplaceLimits(ctx, decode[LimitsRequest](t, `{}`)); err != nil {
		t.Fatal(err)
	}
	if q := s2.Limits().DefaultStorageQuotaBytes; q == nil || *q != 5000 || f.row("limits") != "" {
		t.Fatalf("quota = %v, row = %s", q, f.row("limits"))
	}
}

func TestPatchKeepsOmittedFields(t *testing.T) {
	f := newFixture(t)
	f.setRow("appearance", `{"accentColors":{"dark":"#abcdef"},"loginSplash":{"blurPx":10}}`)
	s := f.load(nil)
	if got := f.row("appearance"); got != `{"loginSplash":{"blurPx":10}}` {
		t.Fatalf("appearance after loading legacy overrides = %s", got)
	}
	ctx := context.Background()

	cfg, err := s.UpdateAppearance(ctx, decode[AppearanceRequest](t, `{"loginSplash":{"enabled":true}}`))
	testutil.NoError(t, err)
	want := Appearance{
		LoginSplash: LoginSplash{Enabled: true, BlurPx: 10, DarkenOpacity: 0.8},
	}
	if !reflect.DeepEqual(cfg.Appearance, want) {
		t.Fatalf("appearance = %+v", cfg.Appearance)
	}
	if got := f.row("appearance"); got != `{"loginSplash":{"blurPx":10,"enabled":true}}` {
		t.Fatalf("row = %s", got)
	}

	// An empty body changes nothing.
	before := s.Appearance()
	if _, err := s.UpdateAppearance(ctx, decode[AppearanceRequest](t, `{}`)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, s.Appearance()) {
		t.Fatal("empty patch changed appearance")
	}

	// Transcoding: tiers replace the whole ladder; other fields stay.
	if _, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"audioBitrateKbps":192}`), nil); err != nil {
		t.Fatal(err)
	}
	tc, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"tiers":[{"height":720,"maxFps":60,"maxrateKbps":4000}],"vaapiDevice":"  "}`), nil)
	testutil.NoError(t, err)
	if tc.Transcoding.AudioBitrateKbps != 192 || len(tc.Transcoding.Tiers) != 1 || tc.Transcoding.VAAPIDevice != DefaultVAAPIDevice {
		t.Fatalf("transcoding = %+v", tc.Transcoding)
	}
	if got := f.row("transcoding"); got != `{"audioBitrateKbps":192,"tiers":[{"height":720,"maxFps":60,"maxrateKbps":4000}]}` {
		t.Fatalf("row = %s", got)
	}
}

func TestSavingDefaultRemovesOverride(t *testing.T) {
	f := newFixture(t)
	vars := map[string]string{"FUNKBILD_OPEN_REGISTRATIONS": "true", "FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS": "160"}
	s := f.load(vars)
	ctx := context.Background()

	if _, err := s.UpdateAuth(ctx, decode[AuthRequest](t, `{"openRegistrations":false}`), nil); err != nil {
		t.Fatal(err)
	}
	if f.row("auth") != `{"openRegistrations":false}` || s.OpenRegistrations() {
		t.Fatalf("row = %s", f.row("auth"))
	}
	// Sending the defaults value deletes the row and hands the setting back
	// to the environment.
	if _, err := s.UpdateAuth(ctx, decode[AuthRequest](t, `{"openRegistrations":true}`), nil); err != nil {
		t.Fatal(err)
	}
	if f.row("auth") != "" || !s.OpenRegistrations() {
		t.Fatalf("row = %s", f.row("auth"))
	}

	if _, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"audioBitrateKbps":192}`), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"audioBitrateKbps":160}`), nil); err != nil {
		t.Fatal(err)
	}
	if f.row("transcoding") != "" {
		t.Fatalf("row = %s", f.row("transcoding"))
	}
	// So a later environment change takes effect.
	s = f.load(map[string]string{"FUNKBILD_OPEN_REGISTRATIONS": "false", "FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS": "128"})
	if s.OpenRegistrations() || s.Transcoding().AudioBitrateKbps != 128 {
		t.Fatal("environment change did not apply")
	}
}

func TestLoadDropsStaleOverrides(t *testing.T) {
	f := newFixture(t)
	f.setRow("limits", `{"uploadTtlSec":1200,"defaultStorageQuotaBytes":5000}`)
	f.setRow("uploadLimits", `{"avatarMaxBytes":1000}`)
	// Fails validation: ignored at startup but kept for a later environment.
	f.setRow("transcoding", `{"audioBitrateKbps":5}`)
	// Not an object: treated as no overrides and removed.
	f.setRow("auth", `"garbage"`)
	f.setRow("oidcClientSecret", `"same-secret"`)

	s := f.load(map[string]string{
		"FUNKBILD_UPLOAD_TTL_SEC":          "1200",
		"FUNKBILD_UPLOAD_AVATAR_MAX_BYTES": "1000",
		"FUNKBILD_OIDC_CLIENT_SECRET":      "same-secret",
	})

	if got := f.row("limits"); got != `{"defaultStorageQuotaBytes":5000}` {
		t.Fatalf("limits row = %s", got)
	}
	if got := f.row("uploadLimits"); got != "" {
		t.Fatalf("uploadLimits row = %s", got)
	}
	if got := f.row("transcoding"); got != `{"audioBitrateKbps":5}` {
		t.Fatalf("invalid row must be kept, got %s", got)
	}
	if got := f.row("auth"); got != "" {
		t.Fatalf("auth row = %s", got)
	}
	if got := f.row("oidcClientSecret"); got != "" {
		t.Fatalf("secret equal to env must be dropped, row = %s", got)
	}
	if s.Transcoding().AudioBitrateKbps != 128 {
		t.Fatalf("invalid saved transcoding must fall back to defaults, audio bitrate = %d", s.Transcoding().AudioBitrateKbps)
	}
	if !strings.Contains(f.logs.String(), "Ignoring the saved transcoding settings") {
		t.Fatalf("missing log: %s", f.logs.String())
	}
	if q := s.Limits().DefaultStorageQuotaBytes; q == nil || *q != 5000 || s.Limits().UploadTTLSec != 1200 {
		t.Fatalf("limits = %+v", s.Limits())
	}
	if s.AdminConfig().OIDC.ClientSecretSource != SecretFromEnvironment {
		t.Fatalf("source = %q", s.AdminConfig().OIDC.ClientSecretSource)
	}
}

func TestGameIdentificationLayers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	update := func(s *Store, body string) AdminConfig {
		t.Helper()
		cfg, err := s.UpdateGameIdentification(ctx, decode[GameIdentificationRequest](t, body))
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return cfg
	}

	// Built in: on, but without a classifier, and the published model.
	s := f.load(nil)
	builtin := GameIdentification{Enabled: true, Model: "elster-works/funkbild-game-classifier-v1"}
	if got := s.GameIdentification(); !reflect.DeepEqual(got, builtin) || got.Active() {
		t.Fatalf("built-in = %+v, active %v", got, got.Active())
	}

	// The environment sets the defaults.
	vars := map[string]string{"FUNKBILD_ML_URL": " http://ml.internal:3003/ ", "FUNKBILD_ML_MODEL": "local-bundle"}
	s = f.load(vars)
	fromEnv := GameIdentification{Enabled: true, URL: new("http://ml.internal:3003"), Model: "local-bundle"}
	if got := s.GameIdentification(); !reflect.DeepEqual(got, fromEnv) || !got.Active() || f.row("gameIdentification") != "" {
		t.Fatalf("from environment = %+v, row = %s", got, f.row("gameIdentification"))
	}

	// A saved value wins; fields left out of the PATCH stay.
	update(s, `{"model":" owner/name@main "}`)
	cfg := update(s, `{"enabled":false}`)
	saved := GameIdentification{Enabled: false, URL: new("http://ml.internal:3003"), Model: "owner/name@main"}
	if !reflect.DeepEqual(cfg.GameIdentification, saved) || !reflect.DeepEqual(cfg.Defaults.GameIdentification, fromEnv) ||
		s.GameIdentification().Active() {
		t.Fatalf("saved = %+v, defaults = %+v", cfg.GameIdentification, cfg.Defaults.GameIdentification)
	}
	if got := f.row("gameIdentification"); got != `{"enabled":false,"model":"owner/name@main"}` {
		t.Fatalf("row = %s", got)
	}

	// Saved values survive a restart and are reported as overriding env.
	s = f.load(vars)
	if !reflect.DeepEqual(s.GameIdentification(), saved) {
		t.Fatalf("after reload = %+v", s.GameIdentification())
	}
	if logs := f.logs.String(); !strings.Contains(logs, "FUNKBILD_ML_MODEL is set, but a value saved in the admin settings overrides it.") ||
		strings.Contains(logs, "FUNKBILD_ML_URL") {
		t.Fatalf("override log: %s", logs)
	}

	// Removing the URL the environment sets is itself a saved value, whether
	// it is sent as null or as a blank string.
	for _, body := range []string{`{"url":null}`, `{"url":"  "}`} {
		update(s, `{"url":"http://elsewhere:3003"}`)
		if cfg := update(s, body); cfg.GameIdentification.URL != nil || !strings.Contains(f.row("gameIdentification"), `"url":null`) {
			t.Fatalf("%s: url = %v, row = %s", body, cfg.GameIdentification.URL, f.row("gameIdentification"))
		}
	}

	// Saving a default hands that field back to the environment, and the
	// last one deletes the row.
	update(s, `{"url":"http://ml.internal:3003/"}`)
	if got := f.row("gameIdentification"); got != `{"enabled":false,"model":"owner/name@main"}` {
		t.Fatalf("row after resetting the url = %s", got)
	}
	update(s, `{"enabled":true,"model":"local-bundle"}`)
	if got := f.row("gameIdentification"); got != "" || !reflect.DeepEqual(s.GameIdentification(), fromEnv) {
		t.Fatalf("row after resetting everything = %s, settings = %+v", got, s.GameIdentification())
	}
	// So a later environment change takes effect.
	s = f.load(map[string]string{"FUNKBILD_ML_MODEL": "other-bundle"})
	if got := s.GameIdentification(); got.URL != nil || got.Model != "other-bundle" {
		t.Fatalf("after an environment change = %+v", got)
	}

	// Without the variables a saved value still applies over the built-in.
	update(s, `{"url":"https://ml.example.com/classifier"}`)
	s = f.load(nil)
	want := GameIdentification{Enabled: true, URL: new("https://ml.example.com/classifier"), Model: builtin.Model}
	if !reflect.DeepEqual(s.GameIdentification(), want) || !reflect.DeepEqual(s.Defaults().GameIdentification, builtin) {
		t.Fatalf("without env = %+v", s.GameIdentification())
	}
}

func TestGameIdentificationIgnoresInvalidSavedValues(t *testing.T) {
	f := newFixture(t)
	vars := map[string]string{"FUNKBILD_ML_URL": "http://ml.internal:3003"}
	fromEnv := GameIdentification{Enabled: true, URL: new("http://ml.internal:3003"), Model: "elster-works/funkbild-game-classifier-v1"}

	// A value the rules refuse, a value of the wrong type, and a row that is
	// valid once normalized.
	for _, row := range []string{
		`{"enabled":false,"url":"ftp://ml.internal"}`,
		`{"enabled":false,"model":"owner/name/extra"}`,
		`{"enabled":false,"model":7}`,
	} {
		f.setRow("gameIdentification", row)
		s := f.load(vars)
		// The whole section falls back to its defaults, valid fields included,
		// and the row is kept for an environment that makes it valid again.
		if got := s.GameIdentification(); !reflect.DeepEqual(got, fromEnv) {
			t.Fatalf("%s: settings = %+v", row, got)
		}
		if got := f.row("gameIdentification"); got != compactJSON(t, []byte(row)) {
			t.Fatalf("%s: row = %s", row, got)
		}
		if !strings.Contains(f.logs.String(), "Ignoring the saved gameIdentification settings") {
			t.Fatalf("%s: missing log: %s", row, f.logs.String())
		}
	}

	// The next save starts from the defaults and replaces the row.
	s := f.load(vars)
	if _, err := s.UpdateGameIdentification(context.Background(), decode[GameIdentificationRequest](t, `{"model":"fixed"}`)); err != nil {
		t.Fatal(err)
	}
	if got := f.row("gameIdentification"); got != `{"model":"fixed"}` || !s.GameIdentification().Enabled {
		t.Fatalf("row = %s, settings = %+v", got, s.GameIdentification())
	}

	// Stored values are normalized like sent ones, and the row is rewritten
	// without what equals a default.
	f.setRow("gameIdentification", `{"url":" http://ml.internal:3003/ ","model":" bundle ","legacyField":1}`)
	s = f.load(vars)
	if got := s.GameIdentification(); got.Model != "bundle" || *got.URL != "http://ml.internal:3003" || f.row("gameIdentification") != `{"model":"bundle"}` {
		t.Fatalf("settings = %+v, row = %s", got, f.row("gameIdentification"))
	}
}

func TestGameIdentificationValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.load(nil)
	longModel := strings.Repeat("m", 96) + "/" + strings.Repeat("n", 96)

	accepted := []struct {
		body string
		want GameIdentification
	}{
		{`{"url":" http://127.0.0.1:3003/ "}`, GameIdentification{Enabled: true, URL: new("http://127.0.0.1:3003")}},
		{`{"url":"https://ml.example.com/classifier//"}`, GameIdentification{Enabled: true, URL: new("https://ml.example.com/classifier")}},
		{`{"url":"http://[::1]:3003"}`, GameIdentification{Enabled: true, URL: new("http://[::1]:3003")}},
		{`{"url":""}`, GameIdentification{Enabled: true}},
		{`{"url":null,"enabled":false}`, GameIdentification{}},
		{`{"enabled":true,"model":" local-bundle "}`, GameIdentification{Enabled: true, Model: "local-bundle"}},
		{`{"model":"owner/name"}`, GameIdentification{Enabled: true, Model: "owner/name"}},
		{`{"model":"Owner-1/name_2.x@v1.0"}`, GameIdentification{Enabled: true, Model: "Owner-1/name_2.x@v1.0"}},
		{`{"model":"bundle@0123abc"}`, GameIdentification{Enabled: true, Model: "bundle@0123abc"}},
		{`{"model":"` + longModel + `@main"}`, GameIdentification{Enabled: true, Model: longModel + "@main"}},
		// Unknown fields are ignored, as everywhere.
		{`{"model":"m","timeoutMs":5}`, GameIdentification{Enabled: true, Model: "m"}},
	}
	for _, tt := range accepted {
		cfg, err := s.UpdateGameIdentification(ctx, decode[GameIdentificationRequest](t, tt.body))
		if err != nil {
			t.Fatalf("%s: %v", tt.body, err)
		}
		if tt.want.Model == "" {
			tt.want.Model = cfg.GameIdentification.Model
		}
		if !reflect.DeepEqual(cfg.GameIdentification, tt.want) {
			t.Errorf("%s: saved %+v, want %+v", tt.body, cfg.GameIdentification, tt.want)
		}
	}

	before, row := s.GameIdentification(), f.row("gameIdentification")
	refused := []struct {
		body  string
		paths []string
	}{
		{`{"url":"127.0.0.1:3003"}`, []string{"url"}},
		{`{"url":"ml.internal"}`, []string{"url"}},
		{`{"url":"/classifier"}`, []string{"url"}},
		{`{"url":"//ml.internal:3003"}`, []string{"url"}},
		{`{"url":"ftp://ml.internal"}`, []string{"url"}},
		{`{"url":"unix:///run/funkbild-ml.sock"}`, []string{"url"}},
		{`{"url":"http://"}`, []string{"url"}},
		{`{"url":"http://:3003"}`, []string{"url"}},
		{`{"url":"http:ml.internal"}`, []string{"url"}},
		{`{"url":"http://user@ml.internal"}`, []string{"url"}},
		{`{"url":"http://user:secret@ml.internal"}`, []string{"url"}},
		{`{"url":"http://ml.internal/?model=x"}`, []string{"url"}},
		{`{"url":"http://ml.internal?"}`, []string{"url"}},
		{`{"url":"http://ml.internal/#top"}`, []string{"url"}},
		{`{"url":"http://ml.internal#"}`, []string{"url"}},
		{`{"url":"http://ml internal"}`, []string{"url"}},
		{`{"url":"http://ml.internal/a\nb"}`, []string{"url"}},
		{`{"url":"http://ml.internal:port"}`, []string{"url"}},
		{`{"url":"http://ml.internal/` + strings.Repeat("a", 2048) + `"}`, []string{"url"}},
		{`{"model":""}`, []string{"model"}},
		{`{"model":"   "}`, []string{"model"}},
		{`{"model":null}`, []string{"model"}},
		{`{"model":"owner/name/extra"}`, []string{"model"}},
		{`{"model":"/name"}`, []string{"model"}},
		{`{"model":"owner/"}`, []string{"model"}},
		{`{"model":"owner/name@"}`, []string{"model"}},
		{`{"model":"owner/name@a@b"}`, []string{"model"}},
		{`{"model":".hidden"}`, []string{"model"}},
		{`{"model":"../escape"}`, []string{"model"}},
		{`{"model":"owner name"}`, []string{"model"}},
		{`{"model":"owner/näme"}`, []string{"model"}},
		{`{"model":"https://huggingface.co/owner/name"}`, []string{"model"}},
		{`{"model":"owner\nname"}`, []string{"model"}},
		{`{"model":"` + strings.Repeat("m", 97) + `"}`, []string{"model"}},
		{`{"model":"owner/name@` + strings.Repeat("r", 65) + `"}`, []string{"model"}},
		// Within the pattern, over the length limit.
		{`{"model":"` + longModel + `@` + strings.Repeat("r", 7) + `"}`, []string{"model"}},
		{`{"enabled":null}`, []string{"enabled"}},
		{`{"enabled":null,"url":"nope","model":"a b"}`, []string{"enabled", "url", "model"}},
	}
	for _, tt := range refused {
		_, err := s.UpdateGameIdentification(ctx, decode[GameIdentificationRequest](t, tt.body))
		if err == nil {
			t.Errorf("%s: saved", tt.body)
		} else if paths := issuePaths(t, err); !reflect.DeepEqual(paths, tt.paths) {
			t.Errorf("%s: issues = %v, want %v", tt.body, paths, tt.paths)
		}
	}
	for _, body := range []string{`{}`, `{"timeoutMs":5}`} {
		_, err := s.UpdateGameIdentification(ctx, decode[GameIdentificationRequest](t, body))
		if apiErr := wantAPIError(t, err, 400, "validation_failed"); !strings.Contains(apiErr.Message, "No updates provided") {
			t.Errorf("%s: message = %s", body, apiErr.Message)
		}
	}
	if !reflect.DeepEqual(s.GameIdentification(), before) || f.row("gameIdentification") != row {
		t.Fatalf("a refused save was applied: %+v, row = %s", s.GameIdentification(), f.row("gameIdentification"))
	}
}

func TestLoadDropsUnknownKeys(t *testing.T) {
	f := newFixture(t)
	f.setRow("auth", `{"passkeyEnabled":false,"legacyField":1}`)
	s := f.load(nil)
	if s.PasskeyEnabled() || f.row("auth") != `{"passkeyEnabled":false}` {
		t.Fatalf("passkey = %v, row = %s", s.PasskeyEnabled(), f.row("auth"))
	}
}

func TestOIDCClientSecretRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	replace := func(s *Store, body string) AdminConfig {
		t.Helper()
		cfg, err := s.ReplaceOIDC(ctx, decode[OIDCRequest](t, body), nil)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return cfg
	}

	s := f.load(map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET": "env-secret"})
	if s.OIDCClientSecret() != "env-secret" || s.AdminConfig().OIDC.ClientSecretSource != SecretFromEnvironment {
		t.Fatal("env secret not in use")
	}

	cfg := replace(s, `{"clientSecret":"  saved  "}`)
	if s.OIDCClientSecret() != "saved" || cfg.OIDC.ClientSecretSource != SecretFromSettings || f.row("oidcClientSecret") != `"saved"` {
		t.Fatalf("saved: secret = %q, source = %q, row = %s", s.OIDCClientSecret(), cfg.OIDC.ClientSecretSource, f.row("oidcClientSecret"))
	}
	// Absent, empty and blank keep the saved secret.
	for _, body := range []string{`{}`, `{"clientSecret":""}`, `{"clientSecret":"   "}`} {
		replace(s, body)
		if s.OIDCClientSecret() != "saved" || f.row("oidcClientSecret") != `"saved"` {
			t.Fatalf("%s dropped the secret", body)
		}
	}
	// null drops the saved secret; the environment's applies again.
	cfg = replace(s, `{"clientSecret":null}`)
	if s.OIDCClientSecret() != "env-secret" || cfg.OIDC.ClientSecretSource != SecretFromEnvironment || f.row("oidcClientSecret") != "" {
		t.Fatal("null did not clear the saved secret")
	}
	// A secret equal to the environment's is stored as no override.
	replace(s, `{"clientSecret":"env-secret"}`)
	if f.row("oidcClientSecret") != "" || s.AdminConfig().OIDC.ClientSecretSource != SecretFromEnvironment {
		t.Fatalf("row = %s", f.row("oidcClientSecret"))
	}

	// Without an env secret, null leaves none at all.
	s = f.load(nil)
	replace(s, `{"clientSecret":"abc"}`)
	cfg = replace(s, `{"clientSecret":null}`)
	if s.OIDCClientSecret() != "" || cfg.OIDC.ClientSecretSource != SecretNone {
		t.Fatal("secret survived null")
	}
	// The secret is never serialized.
	raw, _ := json.Marshal(s.AdminConfig())
	if strings.Contains(string(raw), "abc") || !strings.Contains(string(raw), `"clientSecretSource":null`) {
		t.Fatalf("admin config = %s", raw)
	}
}

func TestOIDCValidationAndMerge(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.load(map[string]string{
		"FUNKBILD_OIDC_ISSUER_URL":  "https://env.example.com",
		"FUNKBILD_OIDC_AUTH_PARAMS": `{"prompt":"consent"}`,
	})

	_, err := s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"enabled":true,"clientSecret":"x"}`), nil)
	if got := issuePaths(t, err); !reflect.DeepEqual(got, []string{"clientId"}) {
		t.Fatalf("issues = %v", got)
	}
	_, err = s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"tokenUrl":"","displayName":"  ","scopes":[" "]}`), nil)
	if got := issuePaths(t, err); !reflect.DeepEqual(got, []string{"tokenUrl", "displayName", "scopes.0"}) {
		t.Fatalf("issues = %v", got)
	}
	_, err = s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"enabled":null}`), nil)
	if got := issuePaths(t, err); !reflect.DeepEqual(got, []string{"enabled"}) {
		t.Fatalf("issues = %v", got)
	}

	cfg, err := s.ReplaceOIDC(ctx, decode[OIDCRequest](t,
		`{"enabled":true,"clientId":" client ","displayName":" Pocket ID ","clientSecret":"x","authParams":{"evil":"1"}}`), nil)
	testutil.NoError(t, err)
	// The environment's issuer applies (admins cannot clear it), auth params
	// come from the environment only, and strings are trimmed.
	if cfg.OIDC.IssuerURL != "https://env.example.com" || cfg.OIDC.ClientID != "client" || cfg.OIDC.DisplayName != "Pocket ID" ||
		!reflect.DeepEqual(cfg.OIDC.AuthParams, map[string]string{"prompt": "consent"}) {
		t.Fatalf("oidc = %+v", cfg.OIDC)
	}
	if !s.OIDCUsable() {
		t.Fatal("provider should be usable")
	}
	if got := f.row("oidc"); got != `{"clientId":"client","displayName":"Pocket ID","enabled":true}` {
		t.Fatalf("row = %s", got)
	}

	// Manual endpoints without an issuer, user info off.
	s = f.load(nil)
	if _, err := s.ReplaceOIDC(ctx, decode[OIDCRequest](t,
		`{"enabled":true,"clientId":"c","authorizationUrl":"https://a/auth","tokenUrl":"https://a/token","fetchUserInfo":false}`), nil); err != nil {
		t.Fatal(err)
	}
	_, err = s.ReplaceOIDC(ctx, decode[OIDCRequest](t,
		`{"enabled":true,"clientId":"c","authorizationUrl":"https://a/auth","tokenUrl":"https://a/token"}`), nil)
	if got := issuePaths(t, err); !reflect.DeepEqual(got, []string{"issuerUrl"}) {
		t.Fatalf("issues = %v", got)
	}
}

// A save must not turn on a provider that can never complete a sign-in.
func TestReplaceOIDCRefusesAProviderThatCannotSignIn(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	manual := `"authorizationUrl":"https://a/auth","tokenUrl":"https://a/token"`
	cases := []struct {
		body string
		want []string
	}{
		{`{"enabled":true,"clientId":"c","issuerUrl":"https://i","scopes":["profile","email"]}`, []string{"scopes"}},
		{`{"enabled":true,"clientId":"c","issuerUrl":"https://i","scopes":["OpenID"]}`, []string{"scopes"}},
		{`{"enabled":true,"clientId":"c","issuerUrl":"https://i","scopes":["profile openid"]}`, nil},
		{`{"enabled":true,"clientId":"c","issuerUrl":"urn:idp"}`, []string{"issuerUrl"}},
		{`{"enabled":true,"clientId":"c","issuerUrl":"https:///realm"}`, []string{"issuerUrl"}},
		{`{"enabled":true,"clientId":"c","authorizationUrl":"ftp://a/auth","tokenUrl":"idp:token","userInfoUrl":"ldap://a"}`,
			[]string{"authorizationUrl", "tokenUrl", "userInfoUrl"}},
		{`{"enabled":true,"clientId":"c",` + manual + `,"userInfoUrl":"ldap://a","fetchUserInfo":false}`, nil},
		// Sign-in ignores the endpoints while there is an issuer.
		{`{"enabled":true,"clientId":"c","issuerUrl":"https://i","tokenUrl":"idp:token"}`, nil},
		// A provider that is off may be half filled in.
		{`{"clientId":"c","issuerUrl":"urn:idp","scopes":["profile"]}`, nil},
	}
	for _, tc := range cases {
		_, err := s.ReplaceOIDC(context.Background(), decode[OIDCRequest](t, tc.body), nil)
		if tc.want == nil {
			if err != nil {
				t.Errorf("%s: %v", tc.body, err)
			}
			continue
		}
		if got := issuePaths(t, err); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: issues %v, want %v", tc.body, got, tc.want)
		}
	}
}

// Settings from before that rule, saved or in the environment, stay in effect
// and must not keep the server from starting.
func TestLoadReportsAProviderThatCannotSignIn(t *testing.T) {
	const warning = "Single sign-on is enabled, but its settings cannot sign anyone in."
	f := newFixture(t)
	f.setRow("oidc", `{"clientId":"c","enabled":true,"issuerUrl":"https://i","scopes":["profile"]}`)
	s := f.load(nil)
	if got := s.OIDC(); !got.Enabled || !reflect.DeepEqual(got.Scopes, []string{"profile"}) {
		t.Fatalf("saved provider was dropped: %+v", got)
	}
	if logs := f.logs.String(); !strings.Contains(logs, warning) || !strings.Contains(logs, "oidc.scopes") {
		t.Fatalf("logs = %s", logs)
	}

	f.setRow("oidc", `{}`)
	s = f.load(map[string]string{
		"FUNKBILD_OIDC_ENABLED": "true", "FUNKBILD_OIDC_CLIENT_ID": "c",
		"FUNKBILD_OIDC_ISSUER_URL": "https://i", "FUNKBILD_OIDC_SCOPES": "profile email",
	})
	if !s.OIDC().Enabled || !strings.Contains(f.logs.String(), warning) {
		t.Fatalf("environment provider: %+v, logs %s", s.OIDC(), f.logs)
	}

	f.load(map[string]string{
		"FUNKBILD_OIDC_ENABLED": "true", "FUNKBILD_OIDC_CLIENT_ID": "c", "FUNKBILD_OIDC_ISSUER_URL": "https://i",
	})
	if strings.Contains(f.logs.String(), warning) {
		t.Fatalf("warned about a working provider: %s", f.logs)
	}
}

func TestLockoutChecks(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.load(nil)

	// No OIDC: turning passkeys off would leave no sign-in method.
	called := false
	_, err := s.UpdateAuth(ctx, decode[AuthRequest](t, `{"passkeyEnabled":false}`), func(context.Context, SignInMethods) error {
		called = true
		return nil
	})
	wantAPIError(t, err, 409, "sign_in_method_required")
	if called || !s.PasskeyEnabled() {
		t.Fatal("refused save must not reach the hook or change config")
	}

	// The check sees the would-be state and runs on every save; its error
	// aborts the save and passes through unchanged.
	var seen []SignInMethods
	refuse := func(_ context.Context, next SignInMethods) error {
		seen = append(seen, next)
		return AdminSignInMethodRequired()
	}
	_, err = s.UpdateAuth(ctx, decode[AuthRequest](t, `{"openRegistrations":true}`), refuse)
	wantAPIError(t, err, 409, "admin_sign_in_method_required")
	if s.OpenRegistrations() || f.row("auth") != "" {
		t.Fatal("refused save was applied")
	}

	// Enable OIDC with a secret; the check sees it as usable.
	_, err = s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"enabled":true,"clientId":"c","issuerUrl":"https://i","clientSecret":"s"}`), refuse)
	wantAPIError(t, err, 409, "admin_sign_in_method_required")
	if s.OIDC().Enabled || f.row("oidc") != "" || f.row("oidcClientSecret") != "" {
		t.Fatal("refused oidc save was applied")
	}
	want := []SignInMethods{{PasskeyEnabled: true}, {PasskeyEnabled: true, OIDCUsable: true, OIDCIssuerURL: "https://i", OIDCUIDClaim: "sub", OIDCOpenID: true}}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("checks saw %+v", seen)
	}

	allow := func(context.Context, SignInMethods) error { return nil }
	if _, err := s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"enabled":true,"clientId":"c","issuerUrl":"https://i","clientSecret":"s"}`), allow); err != nil {
		t.Fatal(err)
	}
	// With OIDC usable, passkeys may go.
	if _, err := s.UpdateAuth(ctx, decode[AuthRequest](t, `{"passkeyEnabled":false}`), allow); err != nil {
		t.Fatal(err)
	}
	// Now dropping the secret would make OIDC unusable with passkeys off.
	_, err = s.ReplaceOIDC(ctx, decode[OIDCRequest](t, `{"enabled":true,"clientId":"c","issuerUrl":"https://i","clientSecret":null}`), allow)
	wantAPIError(t, err, 409, "sign_in_method_required")
	if s.OIDCClientSecret() != "s" {
		t.Fatal("refused save dropped the secret")
	}

	_, err = s.UpdateAuth(ctx, decode[AuthRequest](t, `{}`), allow)
	apiErr := wantAPIError(t, err, 400, "validation_failed")
	if !strings.Contains(apiErr.Message, "No updates provided") {
		t.Fatalf("message = %s", apiErr.Message)
	}
}

func TestTranscodingHook(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s := f.load(nil)

	var got Transcoding
	hook := func(ctx context.Context, tx pgx.Tx, next Transcoding) error {
		got = next
		// Writes in the hook share the save's transaction.
		return writeSetting(ctx, tx, "mediaEncodeGeneration", json.RawMessage(`{"signature":"`+next.MediaSignature()+`"}`))
	}
	if _, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"videoCodec":"hevc"}`), hook); err != nil {
		t.Fatal(err)
	}
	if got.VideoCodec != CodecHEVC || len(got.Tiers) != 3 {
		t.Fatalf("hook saw %+v", got)
	}
	signature := s.Transcoding().MediaSignature()
	if !strings.Contains(f.row("mediaEncodeGeneration"), signature) {
		t.Fatal("hook did not commit the active signature")
	}
	tier := got.Clone()
	tier.Tiers[0].MaxrateKbps++
	if tier.MediaSignature() == signature {
		t.Fatal("changing a tier's bitrate must change the media signature")
	}

	// A failing hook rolls back the whole save.
	boom := errors.New("boom")
	_, err := s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"audioBitrateKbps":192}`), func(ctx context.Context, tx pgx.Tx, next Transcoding) error {
		if err := writeSetting(ctx, tx, "mediaEncodeGeneration", json.RawMessage(`{"signature":"rolled-back"}`)); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if s.Transcoding().AudioBitrateKbps != 128 || f.row("transcoding") != `{"videoCodec":"hevc"}` || strings.Contains(f.row("mediaEncodeGeneration"), "rolled-back") {
		t.Fatal("failed hook did not roll back")
	}

	// Ladder rules apply to the merged section.
	_, err = s.UpdateTranscoding(ctx, decode[TranscodingRequest](t,
		`{"tiers":[{"height":720,"maxFps":30,"maxrateKbps":3000,"og":true},{"height":480,"maxFps":30,"maxrateKbps":2000,"og":true}]}`), hook)
	if paths := issuePaths(t, err); !reflect.DeepEqual(paths, []string{"tiers"}) {
		t.Fatalf("issues = %v", paths)
	}
}

func TestSubscribe(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	var sections []Section
	unsubscribe := s.Subscribe(func(section Section) { sections = append(sections, section) })
	ctx := context.Background()
	if _, err := s.UpdateAppearance(ctx, decode[AppearanceRequest](t, `{"loginSplash":{"enabled":true}}`)); err != nil {
		t.Fatal(err)
	}
	// A refused save notifies nobody.
	_, _ = s.ReplaceLimits(ctx, decode[LimitsRequest](t, `{"uploadTtlSec":1}`))
	unsubscribe()
	if _, err := s.ReplaceLimits(ctx, decode[LimitsRequest](t, `{"uploadTtlSec":120}`)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sections, []Section{SectionAppearance}) {
		t.Fatalf("notified %v", sections)
	}
}

func TestGettersReturnCopies(t *testing.T) {
	f := newFixture(t)
	s := f.load(map[string]string{
		"FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES": "10", "FUNKBILD_ML_URL": "http://ml.internal:3003",
	})

	tc := s.Transcoding()
	tc.Tiers[0].Height = 1
	*tc.Tiers[0].OG = false
	oidc := s.OIDC()
	oidc.Scopes[0] = "mutated"
	oidc.AuthParams["x"] = "y"
	lim := s.Limits()
	*lim.DefaultStorageQuotaBytes = 99
	gi := s.GameIdentification()
	*gi.URL = "http://mutated"
	cfg := s.AdminConfig()
	cfg.Transcoding.Tiers[1].Height = 2
	cfg.Defaults.OIDC.Scopes[0] = "mutated"
	*cfg.GameIdentification.URL = "http://mutated"
	*cfg.Defaults.GameIdentification.URL = "http://mutated"

	if s.Transcoding().Tiers[0].Height != 1080 || !s.Transcoding().Tiers[0].IsOG() || s.Transcoding().Tiers[1].Height != 720 ||
		s.OIDC().Scopes[0] != "openid" || len(s.OIDC().AuthParams) != 0 || s.Defaults().OIDC.Scopes[0] != "openid" ||
		*s.Limits().DefaultStorageQuotaBytes != 10 ||
		*s.GameIdentification().URL != "http://ml.internal:3003" || *s.Defaults().GameIdentification.URL != "http://ml.internal:3003" {
		t.Fatal("a getter leaked shared state")
	}
}

func TestAdminConfigJSON(t *testing.T) {
	f := newFixture(t)
	s := f.load(map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET": "x", "FUNKBILD_UPLOAD_TTL_SEC": "1200"})
	raw, err := json.Marshal(s.AdminConfig())
	testutil.NoError(t, err)
	var got map[string]any
	testutil.NoError(t, json.Unmarshal(raw, &got))
	for _, key := range []string{"openRegistrations", "passkeyEnabled", "requireAuthToBrowse", "oidc", "limits",
		"uploadLimits", "storage", "appearance", "transcoding", "gameIdentification", "defaults", "authBaseURL"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	oidc := got["oidc"].(map[string]any)
	for _, key := range []string{"issuerUrl", "authorizationUrl", "tokenUrl", "userInfoUrl"} {
		if _, ok := oidc[key]; ok {
			t.Errorf("unset %s must be omitted", key)
		}
	}
	if oidc["clientSecretSource"] != "environment" || !reflect.DeepEqual(oidc["authParams"], map[string]any{}) {
		t.Errorf("oidc = %v", oidc)
	}
	defaults := got["defaults"].(map[string]any)
	if defaults["oidc"].(map[string]any)["clientSecretSource"] != "environment" {
		t.Errorf("defaults.oidc = %v", defaults["oidc"])
	}
	if defaults["limits"].(map[string]any)["uploadTtlSec"] != float64(1200) {
		t.Errorf("defaults.limits = %v", defaults["limits"])
	}
	tiers := got["transcoding"].(map[string]any)["tiers"].([]any)
	if !reflect.DeepEqual(tiers[0], map[string]any{"height": float64(1080), "maxFps": float64(60), "maxrateKbps": float64(8000), "og": true}) ||
		!reflect.DeepEqual(tiers[1], map[string]any{"height": float64(720), "maxFps": float64(60), "maxrateKbps": float64(5000)}) {
		t.Errorf("tiers = %v", tiers)
	}
	for _, section := range []map[string]any{got, defaults} {
		if appearance := section["appearance"].(map[string]any); len(appearance) != 1 || appearance["loginSplash"] == nil {
			t.Errorf("appearance = %v", appearance)
		}
	}
	if v, ok := got["limits"].(map[string]any)["defaultStorageQuotaBytes"]; !ok || v != nil {
		t.Errorf("limits = %v", got["limits"])
	}
	// No classifier is a null url, not a missing one.
	identification := map[string]any{"enabled": true, "url": nil, "model": "elster-works/funkbild-game-classifier-v1"}
	if !reflect.DeepEqual(got["gameIdentification"], identification) || !reflect.DeepEqual(defaults["gameIdentification"], identification) {
		t.Errorf("gameIdentification = %v, defaults = %v", got["gameIdentification"], defaults["gameIdentification"])
	}
	if got["authBaseURL"] != "http://localhost:2552" {
		t.Errorf("authBaseURL = %v", got["authBaseURL"])
	}
}

func TestValidationIssues(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	ctx := context.Background()
	_, err := s.ReplaceUploadLimits(ctx, decode[UploadLimitsRequest](t, `{"avatarMaxBytes":0,"screenshotMaxPixels":256000001,"bannerMaxBytes":null}`))
	if paths := issuePaths(t, err); !reflect.DeepEqual(paths, []string{"bannerMaxBytes", "screenshotMaxPixels", "avatarMaxBytes"}) {
		t.Fatalf("issues = %v", paths)
	}
	_, err = s.UpdateAppearance(ctx, decode[AppearanceRequest](t, `{"loginSplash":{"blurPx":49,"darkenOpacity":2}}`))
	if paths := issuePaths(t, err); !reflect.DeepEqual(paths, []string{"loginSplash.blurPx", "loginSplash.darkenOpacity"}) {
		t.Fatalf("issues = %v", paths)
	}
	_, err = s.UpdateTranscoding(ctx, decode[TranscodingRequest](t, `{"videoCodec":"vp9","tiers":[]}`), nil)
	if paths := issuePaths(t, err); !reflect.DeepEqual(paths, []string{"videoCodec", "tiers"}) {
		t.Fatalf("issues = %v", paths)
	}
}

func TestCompleteSetup(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	boom := errors.New("boom")
	if err := s.CompleteSetup(context.Background(), func(pgx.Tx) error { return boom }); !errors.Is(err, boom) || s.SetupComplete() {
		t.Fatal("failed create must not complete setup")
	}
	if err := s.CompleteSetup(context.Background(), func(pgx.Tx) error { return nil }); err != nil || !s.SetupComplete() {
		t.Fatal(err)
	}
	if !f.load(nil).SetupComplete() {
		t.Fatal("setup flag not persisted")
	}
}

func TestConcurrentReadsDuringSaves(t *testing.T) {
	f := newFixture(t)
	s := f.load(nil)
	ctx := context.Background()

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 8 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				tc := s.Transcoding()
				// Every snapshot is internally consistent.
				if tc.AudioBitrateKbps != 128 && tc.AudioBitrateKbps != 192 {
					t.Errorf("torn read: audio bitrate %d", tc.AudioBitrateKbps)
				}
				tc.Tiers[0].Height++
				_ = s.RequireAuthToBrowse()
				_ = s.UploadLimits()
				_ = s.Appearance()
				_ = s.OIDCUsable()
				cfg := s.AdminConfig()
				cfg.OIDC.Scopes[0] = "x"
			}
		})
	}

	appearance := decode[AppearanceRequest](t, `{"loginSplash":{"enabled":true}}`)
	var writers sync.WaitGroup
	for i := range 4 {
		writers.Go(func() {
			for j := range 5 {
				bitrate := 128
				if (i+j)%2 == 0 {
					bitrate = 192
				}
				req := TranscodingRequest{AudioBitrateKbps: httpx.Optional[int]{Set: true, Value: bitrate}}
				if _, err := s.UpdateTranscoding(ctx, req, nil); err != nil {
					t.Error(err)
				}
				if _, err := s.UpdateAppearance(ctx, appearance); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writers.Wait()
	close(stop)
	readers.Wait()

	if s.Transcoding().Tiers[0].Height != 1080 {
		t.Fatal("readers mutated the snapshot")
	}
}

// Values returns a copy of every section.
func (s *Store) Values() Values { return s.current().values.Clone() }

// Defaults returns a copy of what every section resolves to without saved
// values.
func (s *Store) Defaults() Values { return s.defaults.Clone() }
