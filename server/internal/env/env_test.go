package env

import (
	"strings"
	"testing"
	"time"
)

func parseTest(t *testing.T, overrides map[string]string) (*Env, error) {
	t.Helper()
	vars := map[string]string{
		"DATABASE_URL": "postgres://localhost/unused",
		"ALLOY_ENV":    "development",
	}
	for name, value := range overrides {
		vars[name] = value
	}
	return Parse(func(name string) (string, bool) {
		value, ok := vars[name]
		return value, ok
	})
}

// ALLOY_ML_URL and ALLOY_ML_MODEL are admin-setting defaults, read by
// internal/config; only the timeout is deploy-time.
func TestMLTimeout(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want time.Duration
	}{
		{"unset", nil, 10 * time.Second},
		{"blank", map[string]string{"ALLOY_ML_TIMEOUT_MS": " "}, 10 * time.Second},
		{"set", map[string]string{"ALLOY_ML_TIMEOUT_MS": " 2500 "}, 2500 * time.Millisecond},
		{"lower bound", map[string]string{"ALLOY_ML_TIMEOUT_MS": "1000"}, time.Second},
		{"upper bound", map[string]string{"ALLOY_ML_TIMEOUT_MS": "60000"}, time.Minute},
		// Not validated here: internal/config owns these two.
		{"other variables", map[string]string{"ALLOY_ML_URL": "not a url", "ALLOY_ML_MODEL": "not a model!"}, 10 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := parseTest(t, tt.vars)
			if err != nil {
				t.Fatal(err)
			}
			if e.MLTimeout != tt.want {
				t.Fatalf("MLTimeout = %v, want %v", e.MLTimeout, tt.want)
			}
		})
	}
}

func TestMLTimeoutInvalid(t *testing.T) {
	const problem = "ALLOY_ML_TIMEOUT_MS expected an integer from 1000 to 60000"
	for _, value := range []string{"999", "60001", "1.5e3"} {
		t.Run(value, func(t *testing.T) {
			_, err := parseTest(t, map[string]string{"ALLOY_ML_TIMEOUT_MS": value})
			if err == nil || !strings.Contains(err.Error(), problem) {
				t.Fatalf("error = %v, want %q", err, problem)
			}
		})
	}
}

func TestProductionDefault(t *testing.T) {
	e, err := Parse(func(key string) (string, bool) {
		v, ok := map[string]string{"DATABASE_URL": "postgres://localhost/alloy", "PUBLIC_SERVER_URL": "https://EXAMPLE.org:443/"}[key]
		return v, ok
	})
	if err != nil || !e.Production || e.PublicServerURL != "https://example.org" || e.SteamGridDBAPIKey != "" {
		t.Fatalf("production defaults: %v, %v", e, err)
	}
}

func TestOriginValidation(t *testing.T) {
	for _, key := range []string{"PUBLIC_SERVER_URL", "TRUSTED_ORIGINS"} {
		for _, value := range []string{"https://user@a", "https://a/path", "https://a?", "https://a#", "https://a:", "https://a:65536", "https://a/%2F", "https://:443", "ftp://a"} {
			if _, err := parseTest(t, map[string]string{key: value}); err == nil {
				t.Errorf("%s accepted %q", key, value)
			}
		}
	}
	e, err := parseTest(t, map[string]string{"PUBLIC_SERVER_URL": "http://[::1]:80/", "TRUSTED_ORIGINS": "http://[::1],https://B:8443/"})
	if err != nil || strings.Join(e.TrustedOrigins, ",") != "http://[::1],https://b:8443" {
		t.Fatalf("origins: %v, %v", e, err)
	}
}
