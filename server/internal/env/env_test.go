package env

import (
	"maps"
	"strings"
	"testing"
	"time"
)

func parseTest(overrides map[string]string) (*Env, error) {
	vars := map[string]string{
		"DATABASE_URL":      "postgres://localhost/unused",
		"PUBLIC_SERVER_URL": "https://EXAMPLE.org:443/",
	}
	maps.Copy(vars, overrides)
	return Parse(func(name string) (string, bool) {
		value, ok := vars[name]
		return value, ok
	})
}

func TestMLTimeout(t *testing.T) {
	for value, want := range map[string]time.Duration{
		" ": 10 * time.Second, " 2500 ": 2500 * time.Millisecond,
		"1000": time.Second, "60000": time.Minute,
	} {
		e, err := parseTest(map[string]string{"FUNKBILD_ML_TIMEOUT_MS": value})
		if err != nil || e.MLTimeout != want {
			t.Errorf("timeout %q: %v, %v, want %v", value, e, err, want)
		}
	}
	const problem = "FUNKBILD_ML_TIMEOUT_MS expected an integer from 1000 to 60000"
	for _, value := range []string{"999", "60001", "1.5e3"} {
		if _, err := parseTest(map[string]string{"FUNKBILD_ML_TIMEOUT_MS": value}); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("timeout %q: %v, want %q", value, err, problem)
		}
	}
}

func TestProductionDefault(t *testing.T) {
	// Model and URL are admin settings validated separately by internal/config.
	e, err := parseTest(map[string]string{"FUNKBILD_ML_URL": "not a url", "FUNKBILD_ML_MODEL": "not a model!"})
	if err != nil || e.MLTimeout != 10*time.Second || !e.Production || e.PublicServerURL != "https://example.org" || e.SteamGridDBAPIKey != "" {
		t.Fatalf("production defaults: %v, %v", e, err)
	}
}

func TestOriginValidation(t *testing.T) {
	for _, key := range []string{"PUBLIC_SERVER_URL", "TRUSTED_ORIGINS"} {
		for _, value := range []string{"https://user@a", "https://a/path", "https://a?", "https://a#", "https://a:", "https://a:65536", "https://a/%2F", "https://:443", "ftp://a"} {
			if _, err := parseTest(map[string]string{"FUNKBILD_ENV": "development", key: value}); err == nil {
				t.Errorf("%s accepted %q", key, value)
			}
		}
	}
	e, err := parseTest(map[string]string{"FUNKBILD_ENV": "development", "PUBLIC_SERVER_URL": "http://[::1]:80/", "TRUSTED_ORIGINS": "http://[::1],https://B:8443/"})
	if err != nil || strings.Join(e.TrustedOrigins, ",") != "http://[::1],https://b:8443" {
		t.Fatalf("origins: %v, %v", e, err)
	}
}
