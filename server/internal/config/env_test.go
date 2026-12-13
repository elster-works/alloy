package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zekurio/alloy/server/internal/testutil"
)

const fakeDatabaseURL = "postgres://localhost/unused"

func ptr[T any](v T) *T { return &v }

func parseTestEnv(t *testing.T, vars map[string]string) (envDefaults, error) {
	t.Helper()
	return parseEnv(testutil.Env(t, fakeDatabaseURL, vars))
}

func TestBuiltinDefaults(t *testing.T) {
	got, err := parseTestEnv(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.values, builtinValues()) {
		t.Fatalf("defaults without env = %+v, want built-ins", got.values)
	}
	if got.oidcClientSecret != "" || len(got.set) != 0 {
		t.Fatalf("unexpected env state: %+v", got)
	}
}

func TestEnvDefaults(t *testing.T) {
	tests := []struct {
		name, value string
		check       func(v Values) bool
	}{
		{"ALLOY_OPEN_REGISTRATIONS", "yes", func(v Values) bool { return v.Auth.OpenRegistrations }},
		{"ALLOY_PASSKEY_ENABLED", "off", func(v Values) bool { return !v.Auth.PasskeyEnabled }},
		{"ALLOY_REQUIRE_AUTH_TO_BROWSE", "0", func(v Values) bool { return !v.Auth.RequireAuthToBrowse }},
		{"ALLOY_OIDC_ENABLED", "false", func(v Values) bool { return !v.OIDC.Enabled }},
		{"ALLOY_OIDC_DISPLAY_NAME", "Pocket ID", func(v Values) bool { return v.OIDC.DisplayName == "Pocket ID" }},
		{"ALLOY_OIDC_CLIENT_ID", "client", func(v Values) bool { return v.OIDC.ClientID == "client" }},
		{"ALLOY_OIDC_ISSUER_URL", "https://auth.example.com", func(v Values) bool { return v.OIDC.IssuerURL == "https://auth.example.com" }},
		{"ALLOY_OIDC_AUTHORIZATION_URL", "https://a.example/auth", func(v Values) bool { return v.OIDC.AuthorizationURL == "https://a.example/auth" }},
		{"ALLOY_OIDC_TOKEN_URL", "https://a.example/token", func(v Values) bool { return v.OIDC.TokenURL == "https://a.example/token" }},
		{"ALLOY_OIDC_USERINFO_URL", "https://a.example/me", func(v Values) bool { return v.OIDC.UserInfoURL == "https://a.example/me" }},
		{"ALLOY_OIDC_SCOPES", "openid, profile  email", func(v Values) bool {
			return reflect.DeepEqual(v.OIDC.Scopes, []string{"openid", "profile", "email"})
		}},
		{"ALLOY_OIDC_ALLOW_SIGN_UP", "true", func(v Values) bool { return v.OIDC.AllowSignUp }},
		{"ALLOY_OIDC_MANAGE_USERNAMES", "on", func(v Values) bool { return v.OIDC.ManageUsernames }},
		{"ALLOY_OIDC_PKCE", "no", func(v Values) bool { return !v.OIDC.PKCE }},
		{"ALLOY_OIDC_TOKEN_AUTH_METHOD", "client_secret_basic", func(v Values) bool { return v.OIDC.TokenAuthMethod == TokenAuthClientSecretBasic }},
		{"ALLOY_OIDC_FETCH_USERINFO", "false", func(v Values) bool { return !v.OIDC.FetchUserInfo }},
		{"ALLOY_OIDC_AUTH_PARAMS", `{"prompt":"consent","max_age":1.0,"x":true}`, func(v Values) bool {
			return reflect.DeepEqual(v.OIDC.AuthParams, map[string]string{"prompt": "consent", "max_age": "1", "x": "true"})
		}},
		{"ALLOY_OIDC_UID_CLAIM", "oid", func(v Values) bool { return v.OIDC.UIDClaim == "oid" }},
		{"ALLOY_OIDC_USERNAME_CLAIM", "name", func(v Values) bool { return v.OIDC.UsernameClaim == "name" }},
		{"ALLOY_OIDC_AVATAR_CLAIM", "avatar", func(v Values) bool { return v.OIDC.AvatarClaim == "avatar" }},
		{"ALLOY_OIDC_QUOTA_CLAIM", "quota", func(v Values) bool { return v.OIDC.QuotaClaim == "quota" }},
		{"ALLOY_OIDC_ROLE_CLAIM", "role", func(v Values) bool { return v.OIDC.RoleClaim == "role" }},
		{"ALLOY_ACCENT_COLOR_LIGHT", "3B5BDB", func(v Values) bool { return *v.Appearance.AccentColors.Light == "#3b5bdb" }},
		{"ALLOY_ACCENT_COLOR_DARK", "#6d8cf5", func(v Values) bool { return *v.Appearance.AccentColors.Dark == "#6d8cf5" }},
		{"ALLOY_LOGIN_SPLASH_ENABLED", "true", func(v Values) bool { return v.Appearance.LoginSplash.Enabled }},
		{"ALLOY_LOGIN_SPLASH_BLUR_PX", "12.5", func(v Values) bool { return v.Appearance.LoginSplash.BlurPx == 12.5 }},
		{"ALLOY_LOGIN_SPLASH_DARKEN_OPACITY", "0.5", func(v Values) bool { return v.Appearance.LoginSplash.DarkenOpacity == 0.5 }},
		{"ALLOY_TRANSCODE_VIDEO_CODEC", "hevc", func(v Values) bool { return v.Transcoding.VideoCodec == CodecHEVC }},
		{"ALLOY_TRANSCODE_HARDWARE_ACCELERATION", "vaapi", func(v Values) bool { return v.Transcoding.HardwareAcceleration == HWAccelVAAPI }},
		{"ALLOY_TRANSCODE_VAAPI_DEVICE", "/dev/dri/renderD129", func(v Values) bool { return v.Transcoding.VAAPIDevice == "/dev/dri/renderD129" }},
		{"ALLOY_TRANSCODE_QUALITY", "30", func(v Values) bool { return v.Transcoding.Quality == 30 }},
		{"ALLOY_TRANSCODE_AUDIO_BITRATE_KBPS", "192", func(v Values) bool { return v.Transcoding.AudioBitrateKbps == 192 }},
		{"ALLOY_TRANSCODE_TIERS", `[{"height":720,"maxFps":30,"maxrateKbps":3000,"codec":"av1","og":true}]`, func(v Values) bool {
			return reflect.DeepEqual(v.Transcoding.Tiers, []RenditionTier{{Height: 720, MaxFps: 30, MaxrateKbps: 3000, Codec: CodecAV1, OG: ptr(true)}})
		}},
		{"ALLOY_UPLOAD_SCREENSHOT_MAX_BYTES", "1000", func(v Values) bool { return v.UploadLimits.ScreenshotMaxBytes == 1000 }},
		{"ALLOY_UPLOAD_SCREENSHOT_MAX_PIXELS", "2000", func(v Values) bool { return v.UploadLimits.ScreenshotMaxPixels == 2000 }},
		{"ALLOY_UPLOAD_AVATAR_MAX_BYTES", "3000", func(v Values) bool { return v.UploadLimits.AvatarMaxBytes == 3000 }},
		{"ALLOY_UPLOAD_BANNER_MAX_BYTES", "4000", func(v Values) bool { return v.UploadLimits.BannerMaxBytes == 4000 }},
		{"ALLOY_UPLOAD_GAME_ASSET_MAX_BYTES", "5000", func(v Values) bool { return v.UploadLimits.GameAssetMaxBytes == 5000 }},
		{"ALLOY_DEFAULT_STORAGE_QUOTA_BYTES", "1073741824", func(v Values) bool {
			return v.Limits.DefaultStorageQuotaBytes != nil && *v.Limits.DefaultStorageQuotaBytes == 1<<30
		}},
		{"ALLOY_UPLOAD_TTL_SEC", "3600", func(v Values) bool { return v.Limits.UploadTTLSec == 3600 }},
		{"ALLOY_ML_URL", "HTTP://ml.internal:3003/classifier/", func(v Values) bool {
			return v.GameIdentification.URL != nil && *v.GameIdentification.URL == "HTTP://ml.internal:3003/classifier"
		}},
		{"ALLOY_ML_MODEL", "owner/name@v2", func(v Values) bool { return v.GameIdentification.Model == "owner/name@v2" }},
	}
	covered := map[string]bool{}
	for _, tt := range tests {
		covered[tt.name] = true
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTestEnv(t, map[string]string{tt.name: tt.value})
			if err != nil {
				t.Fatal(err)
			}
			if !tt.check(got.values) {
				t.Fatalf("%s=%q not applied: %+v", tt.name, tt.value, got.values)
			}
			var section Section
			for _, s := range envSettings {
				if s.name == tt.name {
					section = s.section
				}
			}
			if set := got.set[section]; len(set) != 1 || set[0].name != tt.name {
				t.Fatalf("set variables = %+v", set)
			}
		})
	}
	for _, s := range envSettings {
		if !covered[s.name] {
			t.Errorf("no test for %s", s.name)
		}
	}
}

func TestEnvDefaultsInvalid(t *testing.T) {
	tests := []struct {
		vars    map[string]string
		message string
	}{
		{map[string]string{"ALLOY_PASSKEY_ENABLED": "maybe"}, "Invalid ALLOY_PASSKEY_ENABLED: Expected true or false"},
		{map[string]string{"ALLOY_UPLOAD_TTL_SEC": "15m"}, "Invalid ALLOY_UPLOAD_TTL_SEC: Expected a whole number"},
		{map[string]string{"ALLOY_UPLOAD_TTL_SEC": "30"}, "Invalid ALLOY_UPLOAD_TTL_SEC: Must be between 60 and 86400"},
		{map[string]string{"ALLOY_UPLOAD_TTL_SEC": "1.5"}, "Invalid ALLOY_UPLOAD_TTL_SEC: Expected a whole number"},
		{map[string]string{"ALLOY_DEFAULT_STORAGE_QUOTA_BYTES": "0"}, "Invalid ALLOY_DEFAULT_STORAGE_QUOTA_BYTES"},
		{map[string]string{"ALLOY_UPLOAD_AVATAR_MAX_BYTES": "2147483648"}, "Invalid ALLOY_UPLOAD_AVATAR_MAX_BYTES"},
		{map[string]string{"ALLOY_UPLOAD_SCREENSHOT_MAX_PIXELS": "300000000"}, "Invalid ALLOY_UPLOAD_SCREENSHOT_MAX_PIXELS"},
		{map[string]string{"ALLOY_LOGIN_SPLASH_BLUR_PX": "wide"}, "Invalid ALLOY_LOGIN_SPLASH_BLUR_PX: Expected a number"},
		{map[string]string{"ALLOY_LOGIN_SPLASH_BLUR_PX": "NaN"}, "Invalid ALLOY_LOGIN_SPLASH_BLUR_PX: Expected a number"},
		{map[string]string{"ALLOY_LOGIN_SPLASH_BLUR_PX": "49"}, "Invalid ALLOY_LOGIN_SPLASH_BLUR_PX: Must be between 0 and 48"},
		{map[string]string{"ALLOY_LOGIN_SPLASH_DARKEN_OPACITY": "1.5"}, "Invalid ALLOY_LOGIN_SPLASH_DARKEN_OPACITY"},
		{map[string]string{"ALLOY_ACCENT_COLOR_LIGHT": "blue"}, "Invalid ALLOY_ACCENT_COLOR_LIGHT"},
		{map[string]string{"ALLOY_TRANSCODE_VIDEO_CODEC": "vp9"}, "Invalid ALLOY_TRANSCODE_VIDEO_CODEC"},
		{map[string]string{"ALLOY_TRANSCODE_HARDWARE_ACCELERATION": "cuda"}, "Invalid ALLOY_TRANSCODE_HARDWARE_ACCELERATION"},
		{map[string]string{"ALLOY_TRANSCODE_QUALITY": "60"}, "Invalid ALLOY_TRANSCODE_QUALITY"},
		{map[string]string{"ALLOY_TRANSCODE_AUDIO_BITRATE_KBPS": "32"}, "Invalid ALLOY_TRANSCODE_AUDIO_BITRATE_KBPS"},
		{map[string]string{"ALLOY_TRANSCODE_TIERS": "1080p"}, "Invalid ALLOY_TRANSCODE_TIERS: Expected a JSON array"},
		{map[string]string{"ALLOY_TRANSCODE_TIERS": "[]"}, "Invalid ALLOY_TRANSCODE_TIERS: Expected 1 to 6 tiers"},
		{map[string]string{"ALLOY_TRANSCODE_TIERS": `[{"height":721,"maxFps":30,"maxrateKbps":3000}]`}, "Invalid ALLOY_TRANSCODE_TIERS: Must be a multiple of 2"},
		{map[string]string{"ALLOY_TRANSCODE_TIERS": `[{"height":720,"maxFps":30,"maxrateKbps":3000},{"height":720,"maxFps":30,"maxrateKbps":2000}]`},
			"Invalid ALLOY_TRANSCODE_TIERS: tiers must differ in height, max FPS, or codec"},
		{map[string]string{"ALLOY_TRANSCODE_TIERS": `[{"height":720,"maxFps":30,"maxrateKbps":3000,"og":true},{"height":480,"maxFps":30,"maxrateKbps":2000,"og":true}]`},
			"Invalid ALLOY_TRANSCODE_TIERS: only one tier can be the link preview tier"},
		{map[string]string{"ALLOY_OIDC_TOKEN_AUTH_METHOD": "private_key_jwt"}, "Invalid ALLOY_OIDC_TOKEN_AUTH_METHOD"},
		{map[string]string{"ALLOY_OIDC_ISSUER_URL": "not a url"}, "Invalid ALLOY_OIDC_ISSUER_URL: Expected a URL"},
		{map[string]string{"ALLOY_OIDC_DISPLAY_NAME": strings.Repeat("x", 65)}, "Invalid ALLOY_OIDC_DISPLAY_NAME"},
		{map[string]string{"ALLOY_OIDC_AUTH_PARAMS": `["prompt"]`}, "Invalid ALLOY_OIDC_AUTH_PARAMS: Expected a JSON object"},
		{map[string]string{"ALLOY_OIDC_AUTH_PARAMS": `{"prompt":null}`}, "Invalid ALLOY_OIDC_AUTH_PARAMS: Expected a string, number, or boolean for prompt"},
		{map[string]string{"ALLOY_OIDC_AUTH_PARAMS": `{`}, "Invalid ALLOY_OIDC_AUTH_PARAMS: Expected JSON"},
		{map[string]string{"ALLOY_ML_URL": "127.0.0.1:3003"}, "Invalid ALLOY_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"ALLOY_ML_URL": "ftp://ml.internal"}, "Invalid ALLOY_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"ALLOY_ML_URL": "http://"}, "Invalid ALLOY_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"ALLOY_ML_URL": "http://ml.internal:3003/?x=1"}, "Invalid ALLOY_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"ALLOY_ML_URL": "http://user:secret@ml.internal:3003"}, "Invalid ALLOY_ML_URL: Expected an absolute http or https URL"},
		{map[string]string{"ALLOY_ML_MODEL": "owner/name/extra"}, "Invalid ALLOY_ML_MODEL: Expected a Hugging Face repository"},
		{map[string]string{"ALLOY_ML_MODEL": strings.Repeat("m", 96) + "/" + strings.Repeat("n", 96) + "@" + strings.Repeat("r", 7)},
			"Invalid ALLOY_ML_MODEL: Must be at most 200 characters"},
		// A cross-field rule names every variable of the section.
		{map[string]string{"ALLOY_OIDC_ENABLED": "true", "ALLOY_OIDC_ISSUER_URL": "https://auth.example.com"},
			"Invalid ALLOY_OIDC_ENABLED, ALLOY_OIDC_ISSUER_URL: Enter a client ID before enabling sign-in."},
		{map[string]string{"ALLOY_OIDC_CLIENT_SECRET": "a", "ALLOY_OIDC_CLIENT_SECRET_FILE": "/nonexistent"},
			"Set only one of ALLOY_OIDC_CLIENT_SECRET and ALLOY_OIDC_CLIENT_SECRET_FILE."},
		{map[string]string{"ALLOY_OIDC_CLIENT_SECRET_FILE": "/nonexistent/secret"}, "ALLOY_OIDC_CLIENT_SECRET_FILE could not be read"},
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

func TestEnvReportsEveryInvalidVariable(t *testing.T) {
	_, err := parseTestEnv(t, map[string]string{"ALLOY_PASSKEY_ENABLED": "maybe", "ALLOY_UPLOAD_TTL_SEC": "5"})
	if err == nil || !strings.Contains(err.Error(), "ALLOY_PASSKEY_ENABLED") || !strings.Contains(err.Error(), "ALLOY_UPLOAD_TTL_SEC") {
		t.Fatalf("err = %v", err)
	}
}

func TestEnvClientSecret(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "secret")
	if err := os.WriteFile(file, []byte("  from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := parseTestEnv(t, map[string]string{"ALLOY_OIDC_CLIENT_SECRET": " plain "})
	if err != nil || got.oidcClientSecret != "plain" {
		t.Fatalf("plain secret = %q, %v", got.oidcClientSecret, err)
	}
	got, err = parseTestEnv(t, map[string]string{"ALLOY_OIDC_CLIENT_SECRET_FILE": file})
	if err != nil || got.oidcClientSecret != "from-file" {
		t.Fatalf("file secret = %q, %v", got.oidcClientSecret, err)
	}
	if _, err := parseTestEnv(t, map[string]string{"ALLOY_OIDC_CLIENT_SECRET_FILE": empty}); err == nil ||
		!strings.Contains(err.Error(), "ALLOY_OIDC_CLIENT_SECRET_FILE is empty.") {
		t.Fatalf("empty file err = %v", err)
	}
}

func TestEnvTrimsAndFallsBack(t *testing.T) {
	got, err := parseTestEnv(t, map[string]string{
		"ALLOY_OIDC_DISPLAY_NAME":      "  Pocket ID  ",
		"ALLOY_TRANSCODE_VAAPI_DEVICE": "   ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.values.OIDC.DisplayName != "Pocket ID" {
		t.Fatalf("display name = %q", got.values.OIDC.DisplayName)
	}
	// A blank variable counts as unset.
	if got.values.Transcoding.VAAPIDevice != DefaultVAAPIDevice || len(got.set[SectionTranscoding]) != 0 {
		t.Fatalf("vaapi = %q, set = %v", got.values.Transcoding.VAAPIDevice, got.set[SectionTranscoding])
	}
}

func TestMediaSignature(t *testing.T) {
	settings := builtinValues().Transcoding
	signature := settings.MediaSignature()
	copy := settings.Clone()
	if signature != copy.MediaSignature() {
		t.Fatal("same settings changed signature")
	}
	copy.Tiers[0].MaxrateKbps++
	if signature == copy.MediaSignature() {
		t.Fatal("tier change missed")
	}
	copy = settings.Clone()
	copy.Quality++
	if signature == copy.MediaSignature() {
		t.Fatal("quality change missed")
	}
}
