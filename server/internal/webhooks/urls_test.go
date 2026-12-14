package webhooks

import (
	"net/http"
	"testing"
	"time"
)

func TestURLProblem(t *testing.T) {
	cases := []struct {
		provider, url string
		ok            bool
	}{
		{ProviderDiscord, "https://discord.com/api/webhooks/123/abc-DEF_9", true},
		{ProviderDiscord, "https://ptb.discord.com/api/v10/webhooks/123/abc?thread_id=5", true},
		{ProviderDiscord, "https://canary.discord.com/api/webhooks/123/abc", true},
		{ProviderDiscord, "http://discord.com/api/webhooks/123/abc", false},
		{ProviderDiscord, "https://evil.com/api/webhooks/123/abc", false},
		{ProviderDiscord, "https://discord.com/api/webhooks/abc/abc", false},
		{ProviderDiscord, "https://discord.com/api/webhooks/123/abc/extra", false},
		{ProviderFluxer, "https://api.fluxer.app/webhooks/1/tok", true},
		{ProviderFluxer, "https://chat.lan/api/v1/webhooks/1/tok", true},
		{ProviderFluxer, "https://chat.lan/v1/webhooks/1/tok", true},
		{ProviderFluxer, "http://chat.lan/webhooks/1/tok", false},
		{ProviderFluxer, "https://chat.lan/hooks/1/tok", false},
		// Generic endpoints may be private: self-hosted setups post to LAN
		// services on purpose.
		{ProviderGeneric, "http://192.168.1.10:8080/hook", true},
		{ProviderGeneric, "http://localhost/hook", true},
		{ProviderGeneric, "https://example.com", true},
		{ProviderGeneric, "ftp://example.com/hook", false},
		{ProviderGeneric, "example.com/hook", false},
		{ProviderGeneric, "javascript:alert(1)", false},
		{ProviderGeneric, "not a url", false},
	}
	for _, tc := range cases {
		if got := URLProblem(tc.provider, tc.url) == ""; got != tc.ok {
			t.Errorf("URLProblem(%s, %q) ok=%v, want %v", tc.provider, tc.url, got, tc.ok)
		}
	}
}

func TestMaskURL(t *testing.T) {
	cases := []struct{ provider, in, want string }{
		{ProviderDiscord, "https://discord.com/api/webhooks/123/secret-token", "https://discord.com/api/webhooks/123/****"},
		{ProviderDiscord, "https://discord.com/api/webhooks/123/tok?thread_id=9", "https://discord.com/api/webhooks/123/****?thread_id=9"},
		{ProviderFluxer, "https://api.fluxer.app/webhooks/1/tok", "https://api.fluxer.app/webhooks/1/****"},
		{ProviderGeneric, "https://example.com/hook/secretish", "https://example.com/hook/secretish"},
	}
	for _, tc := range cases {
		if got := MaskURL(tc.provider, tc.in); got != tc.want {
			t.Errorf("MaskURL(%s, %q) = %q, want %q", tc.provider, tc.in, got, tc.want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name, header, body string
		want               time.Duration
		ok                 bool
	}{
		{"seconds", "120", "", 120 * time.Second, true},
		{"fractional", " 1.5 ", "", 1500 * time.Millisecond, true},
		{"http date", now.Add(90 * time.Second).Format(http.TimeFormat), "", 90 * time.Second, true},
		{"past date", now.Add(-time.Hour).Format(http.TimeFormat), "", 0, true},
		{"body", "", `{"retry_after":0.25}`, 250 * time.Millisecond, true},
		{"bad header falls back to body", "soon", `{"retry_after":2}`, 2 * time.Second, true},
		{"negative body", "", `{"retry_after":-1}`, 0, false},
		{"none", "", `{"message":"nope"}`, 0, false},
		{"huge", "1e300", "", 24 * time.Hour, true},
	}
	for _, tc := range cases {
		got, ok := retryAfter(tc.header, []byte(tc.body), now)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: retryAfter = %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
