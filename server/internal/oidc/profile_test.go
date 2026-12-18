package oidc

import (
	"slices"
	"testing"
)

func TestProfileFromClaims(t *testing.T) {
	s := Settings{UIDClaim: "sub", UsernameClaim: "preferred_username", AvatarClaim: "picture", QuotaClaim: "alloy_quota", GroupsClaim: "alloy_groups"}
	p, err := ProfileFromClaims(map[string]any{"sub": "  ", "id": " 7 ", "preferred_username": "\u00a0bob\u0085", "picture": "ftp://x/y.png"}, s)
	if err != nil {
		t.Fatal(err)
	}
	if p.ProviderAccountID != "7" || p.UsernameHint != "bob" || p.AvatarURL != "" {
		t.Fatalf("profile = %+v", p)
	}
	if _, err := ProfileFromClaims(map[string]any{"id": 7.0}, s); PublicMessage(err) != msgMissingSubject {
		t.Fatalf("numeric id accepted: %v", err)
	}
	// A provider still set up for the role claim keeps working while the
	// groups claim is left at its default, and the groups claim wins.
	legacy := map[string]any{"sub": "7", "alloy_role": "admin"}
	if p, _ := ProfileFromClaims(legacy, s); !slices.Equal(p.Groups, []string{"admin"}) {
		t.Fatalf("legacy role claim: groups = %v", p.Groups)
	}
	legacy["alloy_groups"] = []any{"member"}
	if p, _ := ProfileFromClaims(legacy, s); !slices.Equal(p.Groups, []string{"member"}) {
		t.Fatalf("groups claim over legacy role claim: groups = %v", p.Groups)
	}
	delete(legacy, "alloy_groups")
	custom := s
	custom.GroupsClaim = "groups"
	if p, _ := ProfileFromClaims(legacy, custom); p.Groups != nil {
		t.Fatalf("legacy role claim read with a custom groups claim: groups = %v", p.Groups)
	}
	// The id fallback only applies to the sub UID claim.
	s.UIDClaim = "oid"
	if _, err := ProfileFromClaims(map[string]any{"id": "7"}, s); PublicMessage(err) != msgMissingSubject {
		t.Fatalf("id fallback with a custom UID claim: %v", err)
	}
}

func TestGroupsFromClaim(t *testing.T) {
	cases := []struct {
		value any
		want  []string
	}{
		{" ADMIN ", []string{"ADMIN"}},
		{"member", []string{"member"}},
		{"   ", nil},
		{[]any{"user", "admin", "Admin"}, []string{"user", "admin"}},
		{[]any{"owner", 3.0, " User "}, []string{"owner", "User"}},
		{[]any{"  "}, []string{}},
		{true, nil},
		{nil, nil},
	}
	for _, tc := range cases {
		if got := groupsFromClaim(tc.value); !slices.Equal(got, tc.want) {
			t.Errorf("groupsFromClaim(%#v) = %#v, want %#v", tc.value, got, tc.want)
		}
	}
}

func TestQuotaFromClaim(t *testing.T) {
	cases := []struct {
		value     any
		wantState QuotaClaimState
		wantBytes int64
	}{
		{1.0, QuotaClaimLimit, 1 << 30},
		{"2", QuotaClaimLimit, 2 << 30},
		{" 0.5 ", QuotaClaimLimit, 1 << 29},
		{"0x2", QuotaClaimLimit, 2 << 30},
		{"1e1", QuotaClaimLimit, 10 << 30},
		{"unlimited", QuotaClaimUnlimited, 0},
		{" UNLIMITED ", QuotaClaimUnlimited, 0},
		{"", QuotaClaimAbsent, 0},
		{"   ", QuotaClaimAbsent, 0},
		{nil, QuotaClaimAbsent, 0},
		{0.0, QuotaClaimInvalid, 0},
		{-1.0, QuotaClaimInvalid, 0},
		{"abc", QuotaClaimInvalid, 0},
		{"Infinity", QuotaClaimInvalid, 0},
		{"-0x2", QuotaClaimInvalid, 0},
		{"1_000", QuotaClaimInvalid, 0},
		{true, QuotaClaimInvalid, 0},
		{9e6, QuotaClaimInvalid, 0}, // beyond 2^53 bytes
	}
	for _, tc := range cases {
		state, got := quotaFromClaim(map[string]any{"alloy_quota": tc.value}, "alloy_quota")
		if state != tc.wantState {
			t.Errorf("quotaFromClaim(%#v) state = %q, want %q", tc.value, state, tc.wantState)
		}
		switch {
		case tc.wantBytes == 0 && got != nil:
			t.Errorf("quotaFromClaim(%#v) = %d, want nil", tc.value, *got)
		case tc.wantBytes != 0 && (got == nil || *got != tc.wantBytes):
			t.Errorf("quotaFromClaim(%#v) = %v, want %d", tc.value, got, tc.wantBytes)
		}
	}
	if state, got := quotaFromClaim(map[string]any{}, "alloy_quota"); state != QuotaClaimAbsent || got != nil {
		t.Errorf("missing claim = (%q, %v), want absent", state, got)
	}
}

func TestHTTPURLClaim(t *testing.T) {
	cases := map[string]string{
		"https://CDN.example.com/a.png?x=1": "https://cdn.example.com/a.png?x=1",
		"http://example.com:80":             "http://example.com/",
		"http://example.com:8080/a":         "http://example.com:8080/a",
		"javascript:alert(1)":               "",
		"/relative.png":                     "",
		"http:no-host":                      "",
	}
	for in, want := range cases {
		if got := httpURLClaim(map[string]any{"picture": in}, "picture"); got != want {
			t.Errorf("httpURLClaim(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChallengePayload(t *testing.T) {
	p, err := ParseChallengePayload([]byte(`{"browserNonce":"b","callbackURL":"https://a/","codeVerifier":"v","mode":"link","userId":"u","nonce":"n"}`))
	if err != nil || p.BrowserNonce != "b" || p.Mode != ModeLink || p.UserID != "u" || p.CodeVerifier != "v" {
		t.Fatalf("payload = %+v, %v", p, err)
	}
	for _, raw := range []string{
		`{"callbackURL":"x","mode":"sign-in"}`,
		`{"browserNonce":"b","callbackURL":"x","mode":"other","nonce":"n"}`,
		`{"browserNonce":"b","callbackURL":"x","mode":"sign-in","nonce":""}`,
		`{"browserNonce":"b","callbackURL":"x","mode":"sign-in"}`,
		`{"nonce":"n","browserNonce":1,"callbackURL":"x","mode":"sign-in"}`,
		`[]`,
		`null`,
	} {
		if _, err := ParseChallengePayload([]byte(raw)); err != ErrInvalidChallengePayload {
			t.Errorf("ParseChallengePayload(%s) = %v", raw, err)
		}
	}
	if !BrowserNonceMatches("abc", "abc") || BrowserNonceMatches("", "") || BrowserNonceMatches("abd", "abc") {
		t.Fatal("BrowserNonceMatches")
	}
}

func TestRedirectURLs(t *testing.T) {
	const public = "https://alloy.example.com"
	trusted := []string{"https://app.example.com"}
	cases := []struct {
		in, want string
		err      bool
	}{
		{"", public, false},
		{"/clips/1?x=y#frag", "https://alloy.example.com/clips/1?x=y", false},
		{"https://app.example.com/feed", "https://app.example.com/feed", false},
		{"https://ALLOY.example.com:443", "https://alloy.example.com/", false},
		{"https://evil.example.com/", "", true},
		{"//evil.example.com/x", "", true},
	}
	for _, tc := range cases {
		got, err := NormalizeCallbackURL(tc.in, public, trusted)
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("NormalizeCallbackURL(%q) = %q, %v", tc.in, got, err)
		}
		if err != nil && PublicMessage(err) != "OAuth callback URL is not trusted." {
			t.Errorf("message %q", PublicMessage(err))
		}
	}
	checks := map[string]string{
		CallbackURLWithError("https://a.example.com/s?tab=1", "No way."): "https://a.example.com/s?oauth_error=No+way.&tab=1",
		LoginURLWithError("https://a.example.com/s?tab=1#x", "No way."):  "https://a.example.com/login?oauth_error=No+way.",
		FallbackErrorRedirect(public, GenericMessage):                    "https://alloy.example.com/login?oauth_error=OAuth+sign-in+failed.",
		CallbackURLWithWelcome("https://a.example.com/"):                 "https://a.example.com/?welcome=true",
		LoginURLWithLink("https://a.example.com/clips?id=2"):             "https://a.example.com/login?link=true&redirect=%2Fclips%3Fid%3D2",
		LoginURLWithLink("https://a.example.com/"):                       "https://a.example.com/login?link=true",
		LoginURLWithAccountReactivation("https://a.example.com/x"):       "https://a.example.com/login?reactivate=true&redirect=%2Fx",
	}
	for got, want := range checks {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if CallbackURL(public) != public+"/api/v1/auth/oauth/callback/oidc" {
		t.Error("CallbackURL")
	}
}
