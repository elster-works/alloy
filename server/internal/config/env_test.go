package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

const fakeDatabaseURL = "postgres://localhost/unused"

func parseTestEnv(t *testing.T, vars map[string]string) (envDefaults, error) {
	t.Helper()
	return parseEnv(testutil.Env(t, fakeDatabaseURL, vars))
}

func TestEnvDefaults(t *testing.T) {
	// A blank variable must not count as an environment override.
	blank, err := parseTestEnv(t, map[string]string{"FUNKBILD_TRANSCODE_VAAPI_DEVICE": "   "})
	testutil.NoError(t, err)
	if len(blank.set) != 0 || blank.oidcClientSecret != "" || !reflect.DeepEqual(blank.values, builtinValues()) {
		t.Fatalf("unexpected defaults: %+v", blank)
	}

	tests := map[string]struct {
		value string
		check func(v Values) bool
	}{
		"FUNKBILD_OPEN_REGISTRATIONS":     {"yes", func(v Values) bool { return v.Auth.OpenRegistrations }},
		"FUNKBILD_PASSKEY_ENABLED":        {"off", func(v Values) bool { return !v.Auth.PasskeyEnabled }},
		"FUNKBILD_REQUIRE_AUTH_TO_BROWSE": {"0", func(v Values) bool { return !v.Auth.RequireAuthToBrowse }},
		"FUNKBILD_OIDC_ENABLED":           {"false", func(v Values) bool { return !v.OIDC.Enabled }},
		"FUNKBILD_OIDC_DISPLAY_NAME":      {"  Pocket ID  ", func(v Values) bool { return v.OIDC.DisplayName == "Pocket ID" }},
		"FUNKBILD_OIDC_CLIENT_ID":         {"client", func(v Values) bool { return v.OIDC.ClientID == "client" }},
		"FUNKBILD_OIDC_ISSUER_URL":        {"https://auth.example.com", func(v Values) bool { return v.OIDC.IssuerURL == "https://auth.example.com" }},
		"FUNKBILD_OIDC_AUTHORIZATION_URL": {"https://a.example/auth", func(v Values) bool { return v.OIDC.AuthorizationURL == "https://a.example/auth" }},
		"FUNKBILD_OIDC_TOKEN_URL":         {"https://a.example/token", func(v Values) bool { return v.OIDC.TokenURL == "https://a.example/token" }},
		"FUNKBILD_OIDC_USERINFO_URL":      {"https://a.example/me", func(v Values) bool { return v.OIDC.UserInfoURL == "https://a.example/me" }},
		"FUNKBILD_OIDC_SCOPES": {"openid, profile  email", func(v Values) bool {
			return reflect.DeepEqual(v.OIDC.Scopes, []string{"openid", "profile", "email"})
		}},
		"FUNKBILD_OIDC_ALLOW_SIGN_UP":     {"true", func(v Values) bool { return v.OIDC.AllowSignUp }},
		"FUNKBILD_OIDC_MANAGE_USERNAMES":  {"on", func(v Values) bool { return v.OIDC.ManageUsernames }},
		"FUNKBILD_OIDC_MANAGE_GROUPS":     {"on", func(v Values) bool { return v.OIDC.ManageGroups }},
		"FUNKBILD_OIDC_MANAGE_QUOTAS":     {"on", func(v Values) bool { return v.OIDC.ManageQuotas }},
		"FUNKBILD_OIDC_PKCE":              {"no", func(v Values) bool { return !v.OIDC.PKCE }},
		"FUNKBILD_OIDC_TOKEN_AUTH_METHOD": {"client_secret_basic", func(v Values) bool { return v.OIDC.TokenAuthMethod == TokenAuthClientSecretBasic }},
		"FUNKBILD_OIDC_FETCH_USERINFO":    {"false", func(v Values) bool { return !v.OIDC.FetchUserInfo }},
		"FUNKBILD_OIDC_AUTH_PARAMS": {`{"prompt":"consent","max_age":1.0,"x":true}`, func(v Values) bool {
			return reflect.DeepEqual(v.OIDC.AuthParams, map[string]string{"prompt": "consent", "max_age": "1", "x": "true"})
		}},
		"FUNKBILD_OIDC_UID_CLAIM":                  {"oid", func(v Values) bool { return v.OIDC.UIDClaim == "oid" }},
		"FUNKBILD_OIDC_USERNAME_CLAIM":             {"name", func(v Values) bool { return v.OIDC.UsernameClaim == "name" }},
		"FUNKBILD_OIDC_AVATAR_CLAIM":               {"avatar", func(v Values) bool { return v.OIDC.AvatarClaim == "avatar" }},
		"FUNKBILD_OIDC_QUOTA_CLAIM":                {"quota", func(v Values) bool { return v.OIDC.QuotaClaim == "quota" }},
		"FUNKBILD_OIDC_GROUPS_CLAIM":               {"groups", func(v Values) bool { return v.OIDC.GroupsClaim == "groups" }},
		"FUNKBILD_LOGIN_SPLASH_ENABLED":            {"true", func(v Values) bool { return v.Appearance.LoginSplash.Enabled }},
		"FUNKBILD_LOGIN_SPLASH_BLUR_PX":            {"12.5", func(v Values) bool { return v.Appearance.LoginSplash.BlurPx == 12.5 }},
		"FUNKBILD_LOGIN_SPLASH_DARKEN_OPACITY":     {"0.5", func(v Values) bool { return v.Appearance.LoginSplash.DarkenOpacity == 0.5 }},
		"FUNKBILD_TRANSCODE_VIDEO_CODEC":           {"hevc", func(v Values) bool { return v.Transcoding.VideoCodec == CodecHEVC }},
		"FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION": {"vaapi", func(v Values) bool { return v.Transcoding.HardwareAcceleration == HWAccelVAAPI }},
		"FUNKBILD_TRANSCODE_VAAPI_DEVICE":          {"/dev/dri/renderD129", func(v Values) bool { return v.Transcoding.VAAPIDevice == "/dev/dri/renderD129" }},
		"FUNKBILD_TRANSCODE_QUALITY":               {"30", func(v Values) bool { return v.Transcoding.Quality == 30 }},
		"FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS":    {"192", func(v Values) bool { return v.Transcoding.AudioBitrateKbps == 192 }},
		"FUNKBILD_TRANSCODE_TIERS": {`[{"height":720,"maxFps":30,"maxrateKbps":3000,"codec":"av1","og":true}]`, func(v Values) bool {
			return reflect.DeepEqual(v.Transcoding.Tiers, []RenditionTier{{Height: 720, MaxFps: 30, MaxrateKbps: 3000, Codec: CodecAV1, OG: new(true)}})
		}},
		"FUNKBILD_UPLOAD_SCREENSHOT_MAX_BYTES":  {"1000", func(v Values) bool { return v.UploadLimits.ScreenshotMaxBytes == 1000 }},
		"FUNKBILD_UPLOAD_SCREENSHOT_MAX_PIXELS": {"2000", func(v Values) bool { return v.UploadLimits.ScreenshotMaxPixels == 2000 }},
		"FUNKBILD_UPLOAD_AVATAR_MAX_BYTES":      {"3000", func(v Values) bool { return v.UploadLimits.AvatarMaxBytes == 3000 }},
		"FUNKBILD_UPLOAD_BANNER_MAX_BYTES":      {"4000", func(v Values) bool { return v.UploadLimits.BannerMaxBytes == 4000 }},
		"FUNKBILD_UPLOAD_GAME_ASSET_MAX_BYTES":  {"5000", func(v Values) bool { return v.UploadLimits.GameAssetMaxBytes == 5000 }},
		"FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES": {"1073741824", func(v Values) bool {
			return v.Limits.DefaultStorageQuotaBytes != nil && *v.Limits.DefaultStorageQuotaBytes == 1<<30
		}},
		"FUNKBILD_UPLOAD_TTL_SEC": {"3600", func(v Values) bool { return v.Limits.UploadTTLSec == 3600 }},
		"FUNKBILD_ML_URL": {"HTTP://ml.internal:3003/classifier/", func(v Values) bool {
			return v.GameIdentification.URL != nil && *v.GameIdentification.URL == "HTTP://ml.internal:3003/classifier"
		}},
		"FUNKBILD_ML_MODEL": {"owner/name@v2", func(v Values) bool { return v.GameIdentification.Model == "owner/name@v2" }},
	}
	if len(tests) != len(envSettings) {
		t.Errorf("%d cases for %d environment settings", len(tests), len(envSettings))
	}
	for _, setting := range envSettings {
		t.Run(setting.name, func(t *testing.T) {
			tt, ok := tests[setting.name]
			if !ok {
				t.Fatal("no test for", setting.name)
			}
			got, err := parseTestEnv(t, map[string]string{setting.name: tt.value})
			testutil.NoError(t, err)
			if !tt.check(got.values) {
				t.Fatalf("%s=%q not applied: %+v", setting.name, tt.value, got.values)
			}
			if set := got.set[setting.section]; len(got.set) != 1 || len(set) != 1 || set[0].name != setting.name {
				t.Fatalf("set variables = %+v", got.set)
			}
		})
	}
}

func TestEnvDefaultsInvalid(t *testing.T) {
	tests := []struct {
		vars    map[string]string
		message string
	}{
		{map[string]string{"FUNKBILD_PASSKEY_ENABLED": "maybe"}, "Invalid FUNKBILD_PASSKEY_ENABLED: Expected true or false"},
		{map[string]string{"FUNKBILD_UPLOAD_TTL_SEC": "15m"}, "Invalid FUNKBILD_UPLOAD_TTL_SEC: Expected a whole number"},
		// A parsing failure must not mask validation errors in other sections.
		{map[string]string{"FUNKBILD_PASSKEY_ENABLED": "maybe", "FUNKBILD_UPLOAD_TTL_SEC": "30"},
			"Invalid FUNKBILD_PASSKEY_ENABLED: Expected true or false\n  Invalid FUNKBILD_UPLOAD_TTL_SEC: Must be between 60 and 86400"},
		{map[string]string{"FUNKBILD_UPLOAD_TTL_SEC": "1.5"}, "Invalid FUNKBILD_UPLOAD_TTL_SEC: Expected a whole number"},
		{map[string]string{"FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES": "0"}, "Invalid FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES"},
		{map[string]string{"FUNKBILD_UPLOAD_AVATAR_MAX_BYTES": "2147483648"}, "Invalid FUNKBILD_UPLOAD_AVATAR_MAX_BYTES"},
		{map[string]string{"FUNKBILD_UPLOAD_SCREENSHOT_MAX_PIXELS": "300000000"}, "Invalid FUNKBILD_UPLOAD_SCREENSHOT_MAX_PIXELS"},
		{map[string]string{"FUNKBILD_LOGIN_SPLASH_BLUR_PX": "wide"}, "Invalid FUNKBILD_LOGIN_SPLASH_BLUR_PX: Expected a number"},
		{map[string]string{"FUNKBILD_LOGIN_SPLASH_BLUR_PX": "NaN"}, "Invalid FUNKBILD_LOGIN_SPLASH_BLUR_PX: Expected a number"},
		{map[string]string{"FUNKBILD_LOGIN_SPLASH_BLUR_PX": "49"}, "Invalid FUNKBILD_LOGIN_SPLASH_BLUR_PX: Must be between 0 and 48"},
		{map[string]string{"FUNKBILD_LOGIN_SPLASH_DARKEN_OPACITY": "1.5"}, "Invalid FUNKBILD_LOGIN_SPLASH_DARKEN_OPACITY"},
		{map[string]string{"FUNKBILD_TRANSCODE_VIDEO_CODEC": "vp9"}, "Invalid FUNKBILD_TRANSCODE_VIDEO_CODEC"},
		{map[string]string{"FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION": "cuda"}, "Invalid FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION"},
		{map[string]string{"FUNKBILD_TRANSCODE_QUALITY": "60"}, "Invalid FUNKBILD_TRANSCODE_QUALITY"},
		{map[string]string{"FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS": "32"}, "Invalid FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS"},
		{map[string]string{"FUNKBILD_TRANSCODE_TIERS": "1080p"}, "Invalid FUNKBILD_TRANSCODE_TIERS: Expected a JSON array"},
		{map[string]string{"FUNKBILD_TRANSCODE_TIERS": "[]"}, "Invalid FUNKBILD_TRANSCODE_TIERS: Expected 1 to 6 tiers"},
		{map[string]string{"FUNKBILD_TRANSCODE_TIERS": `[{"height":721,"maxFps":30,"maxrateKbps":3000}]`}, "Invalid FUNKBILD_TRANSCODE_TIERS: Must be a multiple of 2"},
		{map[string]string{"FUNKBILD_TRANSCODE_TIERS": `[{"height":720,"maxFps":30,"maxrateKbps":3000},{"height":720,"maxFps":30,"maxrateKbps":2000}]`},
			"Invalid FUNKBILD_TRANSCODE_TIERS: tiers must differ in height, max FPS, or codec"},
		{map[string]string{"FUNKBILD_TRANSCODE_TIERS": `[{"height":720,"maxFps":30,"maxrateKbps":3000,"og":true},{"height":480,"maxFps":30,"maxrateKbps":2000,"og":true}]`},
			"Invalid FUNKBILD_TRANSCODE_TIERS: only one tier can be the link preview tier"},
		{map[string]string{"FUNKBILD_OIDC_TOKEN_AUTH_METHOD": "private_key_jwt"}, "Invalid FUNKBILD_OIDC_TOKEN_AUTH_METHOD"},
		{map[string]string{"FUNKBILD_OIDC_ISSUER_URL": "not a url"}, "Invalid FUNKBILD_OIDC_ISSUER_URL: Expected a URL"},
		{map[string]string{"FUNKBILD_OIDC_DISPLAY_NAME": strings.Repeat("x", 65)}, "Invalid FUNKBILD_OIDC_DISPLAY_NAME"},
		{map[string]string{"FUNKBILD_OIDC_AUTH_PARAMS": `["prompt"]`}, "Invalid FUNKBILD_OIDC_AUTH_PARAMS: Expected a JSON object"},
		{map[string]string{"FUNKBILD_OIDC_AUTH_PARAMS": `{"prompt":null}`}, "Invalid FUNKBILD_OIDC_AUTH_PARAMS: Expected a string, number, or boolean for prompt"},
		{map[string]string{"FUNKBILD_OIDC_AUTH_PARAMS": `{`}, "Invalid FUNKBILD_OIDC_AUTH_PARAMS: Expected JSON"},
		{map[string]string{"FUNKBILD_ML_URL": "127.0.0.1:3003"}, "Invalid FUNKBILD_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"FUNKBILD_ML_URL": "ftp://ml.internal"}, "Invalid FUNKBILD_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"FUNKBILD_ML_URL": "http://"}, "Invalid FUNKBILD_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"FUNKBILD_ML_URL": "http://ml.internal:3003/?x=1"}, "Invalid FUNKBILD_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"FUNKBILD_ML_URL": "http://user:secret@ml.internal:3003"}, "Invalid FUNKBILD_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"FUNKBILD_ML_MODEL": "owner/name/extra"}, "Invalid FUNKBILD_ML_MODEL: Expected a Hugging Face repository"},
		{map[string]string{"FUNKBILD_ML_MODEL": strings.Repeat("m", 96) + "/" + strings.Repeat("n", 96) + "@" + strings.Repeat("r", 7)},
			"Invalid FUNKBILD_ML_MODEL: Must be at most 200 characters"},
		// A cross-field rule names every variable of the section.
		{map[string]string{"FUNKBILD_OIDC_ENABLED": "true", "FUNKBILD_OIDC_ISSUER_URL": "https://auth.example.com"},
			"Invalid FUNKBILD_OIDC_ENABLED, FUNKBILD_OIDC_ISSUER_URL: Enter a client ID before enabling sign-in."},
		{map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET": "a", "FUNKBILD_OIDC_CLIENT_SECRET_FILE": "/nonexistent"},
			"Set only one of FUNKBILD_OIDC_CLIENT_SECRET and FUNKBILD_OIDC_CLIENT_SECRET_FILE."},
		{map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET_FILE": "/nonexistent/secret"}, "FUNKBILD_OIDC_CLIENT_SECRET_FILE could not be read"},
	}
	for _, tt := range tests {
		t.Run(tt.message, func(t *testing.T) {
			_, err := parseTestEnv(t, tt.vars)
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.message)
			}
		})
	}
}

func TestEnvClientSecret(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "secret")
	testutil.NoError(t, os.WriteFile(file, []byte("  from-file\n"), 0o600))
	empty := filepath.Join(dir, "empty")
	testutil.NoError(t, os.WriteFile(empty, []byte("\n"), 0o600))

	got, err := parseTestEnv(t, map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET": " plain "})
	if err != nil || got.oidcClientSecret != "plain" {
		t.Fatalf("plain secret = %q, %v", got.oidcClientSecret, err)
	}
	got, err = parseTestEnv(t, map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET_FILE": file})
	if err != nil || got.oidcClientSecret != "from-file" {
		t.Fatalf("file secret = %q, %v", got.oidcClientSecret, err)
	}
	if _, err := parseTestEnv(t, map[string]string{"FUNKBILD_OIDC_CLIENT_SECRET_FILE": empty}); err == nil ||
		!strings.Contains(err.Error(), "FUNKBILD_OIDC_CLIENT_SECRET_FILE is empty.") {
		t.Fatalf("empty file err = %v", err)
	}
}
