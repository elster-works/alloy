package webauthn

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestChallengeContext(t *testing.T) {
	trusted := []string{"https://alloy.example", "https://clips.alloy.example", "https://other.example", "http://localhost:5173", "http://127.0.0.1:8080"}
	cases := []struct {
		public, origin string
		want           Context
	}{
		// No or untrusted Origin: the public origin and host.
		{"https://alloy.example", "", Context{"https://alloy.example", "alloy.example"}},
		{"https://alloy.example/", "https://evil.example", Context{"https://alloy.example", "alloy.example"}},
		{"https://alloy.example", "null", Context{"https://alloy.example", "alloy.example"}},
		// A trusted subdomain keeps the public RP ID, so its passkeys work on
		// the main site.
		{"https://alloy.example", "https://clips.alloy.example", Context{"https://clips.alloy.example", "alloy.example"}},
		// Normalization: case, default port, path.
		{"https://Alloy.Example:443/app", "HTTPS://CLIPS.alloy.example:443/x?y#z", Context{"https://clips.alloy.example", "alloy.example"}},
		{"https://Alloy.Example:443/app", "", Context{"https://alloy.example", "alloy.example"}},
		// An unrelated trusted origin gets its own RP ID.
		{"https://alloy.example", "https://other.example", Context{"https://other.example", "other.example"}},
		// Loopback and IP hosts never share an RP ID by suffix.
		{"http://localhost:2552", "http://localhost:5173", Context{"http://localhost:5173", "localhost"}},
		{"http://localhost:2552", "http://127.0.0.1:8080", Context{"http://127.0.0.1:8080", "127.0.0.1"}},
		// User info never matches a trusted origin.
		{"https://alloy.example", "https://u:p@clips.alloy.example", Context{"https://alloy.example", "alloy.example"}},
	}
	for _, tc := range cases {
		got, err := ChallengeContext(tc.public, tc.origin, trusted)
		if err != nil || got != tc.want {
			t.Fatalf("ChallengeContext(%q, %q) = %+v, %v; want %+v", tc.public, tc.origin, got, err, tc.want)
		}
	}
}

func TestCanUseRPIDWithOrigin(t *testing.T) {
	cases := []struct {
		rpID, host string
		ok         bool
	}{
		{"alloy.example", "alloy.example", true},
		{"alloy.example", "a.b.alloy.example", true},
		{"ALLOY.example", "clips.alloy.EXAMPLE", true},
		{"alloy.example", "evilalloy.example", false},
		{"localhost", "app.localhost", false},
		{"1.2.3.4", "5.1.2.3.4", false},
		{"[::1]", "[::1]", true},
		{"example", "a.example", true},
		{"0001.2.3.4", "x.0001.2.3.4", false}, // Number("0001") is 1: still an IPv4 address
		{"256.2.3.4", "x.256.2.3.4", true},    // not an address
	}
	for _, tc := range cases {
		if got := canUseRPIDWithOrigin(tc.rpID, tc.host); got != tc.ok {
			t.Fatalf("canUseRPIDWithOrigin(%q, %q) = %v", tc.rpID, tc.host, got)
		}
	}
}

func TestRegistrationOptionsShape(t *testing.T) {
	transports := "usb, nfc,laser"
	unknown := "laser"
	empty := ""
	opts, err := NewRegistrationOptions(testCtx, User{ID: "0190f3a4-user", Username: "zoe"}, []ExistingCredential{
		{ID: "Y3JlZA", Transports: &transports},
		{ID: "b3RoZXI", Transports: nil},
		{ID: "dGhpcmQ", Transports: &unknown},
		{ID: "Zm91cnRo", Transports: &empty},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.Challenge) != 43 {
		t.Fatalf("challenge %q", opts.Challenge)
	}
	raw, _ := json.Marshal(opts)
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	delete(got, "challenge")
	wantJSON := `{
		"rp": {"name": "alloy", "id": "alloy.example"},
		"user": {"id": "MDE5MGYzYTQtdXNlcg", "name": "zoe", "displayName": "zoe"},
		"pubKeyCredParams": [{"alg": -8, "type": "public-key"}, {"alg": -7, "type": "public-key"}, {"alg": -257, "type": "public-key"}],
		"timeout": 60000,
		"attestation": "none",
		"excludeCredentials": [
			{"id": "Y3JlZA", "transports": ["usb", "nfc"], "type": "public-key"},
			{"id": "b3RoZXI", "type": "public-key"},
			{"id": "dGhpcmQ", "transports": [], "type": "public-key"},
			{"id": "Zm91cnRo", "type": "public-key"}
		],
		"authenticatorSelection": {"residentKey": "required", "requireResidentKey": true, "userVerification": "required"},
		"extensions": {"credProps": true},
		"hints": []
	}`
	var want map[string]any
	_ = json.Unmarshal([]byte(wantJSON), &want)
	gotJSON, _ := json.Marshal(got)
	wantNorm, _ := json.Marshal(want)
	if string(gotJSON) != string(wantNorm) {
		t.Fatalf("options\n got %s\nwant %s", gotJSON, wantNorm)
	}

	if _, err := NewRegistrationOptions(testCtx, User{}, []ExistingCredential{{ID: "a+b"}}); err == nil {
		t.Fatal("invalid exclude id accepted")
	}
	empty0, _ := NewRegistrationOptions(testCtx, User{ID: "u", Username: "u"}, nil)
	raw, _ = json.Marshal(empty0)
	if !strings.Contains(string(raw), `"excludeCredentials":[]`) {
		t.Fatalf("exclude list must encode as []: %s", raw)
	}
}

func TestAuthenticationOptionsShape(t *testing.T) {
	opts := NewAuthenticationOptions(testCtx)
	raw, _ := json.Marshal(opts)
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if len(got) != 4 || got["rpId"] != "alloy.example" || got["timeout"] != float64(60000) ||
		got["userVerification"] != "required" || len(opts.Challenge) != 43 {
		t.Fatalf("options %s", raw)
	}
	if NewAuthenticationOptions(testCtx).Challenge == opts.Challenge {
		t.Fatal("challenges repeat")
	}
}

func TestPayloads(t *testing.T) {
	username, userID := "zoe", "0190f3a4-0000-7000-8000-000000000000"
	yes := true
	in := RegistrationPayload{FirstAdmin: &yes, Username: &username, Context: testCtx}
	raw, _ := json.Marshal(in)
	if string(raw) != `{"firstAdmin":true,"username":"zoe","webAuthnOrigin":"https://alloy.example","webAuthnRpId":"alloy.example"}` {
		t.Fatalf("payload %s", raw)
	}
	out, err := ParseRegistrationPayload(raw)
	if err != nil || *out.FirstAdmin != true || *out.Username != "zoe" || out.UserID != nil || out.Context != testCtx {
		t.Fatalf("%+v %v", out, err)
	}
	// Registering with a passkey link uses the account and link IDs.
	link := `{"userId":"` + userID + `","linkId":"l","webAuthnOrigin":"https://alloy.example","webAuthnRpId":"alloy.example"}`
	out, err = ParseRegistrationPayload([]byte(link))
	if err != nil || *out.UserID != userID || *out.LinkID != "l" {
		t.Fatalf("%+v %v", out, err)
	}
	for _, bad := range []string{`{}`, `{"webAuthnOrigin":"o"}`, `{"webAuthnOrigin":1,"webAuthnRpId":"r"}`,
		`{"webAuthnOrigin":"o","webAuthnRpId":"r","userId":5}`, `{"webAuthnOrigin":"o","webAuthnRpId":"r","firstAdmin":"yes"}`,
		`{"webAuthnOrigin":"o","webAuthnRpId":"r","firstAdmin":null}`, `[]`, `null`} {
		if _, err := ParseRegistrationPayload([]byte(bad)); !errors.Is(err, ErrInvalidChallengePayload) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	ctx, err := ParseContext([]byte(`{"webAuthnOrigin":"o","webAuthnRpId":"r","extra":1}`))
	if err != nil || ctx != (Context{"o", "r"}) {
		t.Fatalf("%+v %v", ctx, err)
	}
}

func TestParseStoredTransports(t *testing.T) {
	s := " internal ,hybrid,bogus"
	got := ParseStoredTransports(&s)
	if got == nil || strings.Join(*got, ",") != "internal,hybrid" {
		t.Fatalf("%v", got)
	}
	if ParseStoredTransports(nil) != nil {
		t.Fatal("nil column")
	}
}
