package webauthn

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestChallengeContext(t *testing.T) {
	trusted := []string{"https://funkbild.example", "https://clips.funkbild.example", "https://other.example", "http://localhost:5173", "http://127.0.0.1:8080"}
	cases := []struct {
		public, origin string
		want           Context
	}{
		// No or untrusted Origin: the public origin and host.
		{"https://funkbild.example", "", Context{"https://funkbild.example", "funkbild.example"}},
		{"https://funkbild.example/", "https://evil.example", Context{"https://funkbild.example", "funkbild.example"}},
		{"https://funkbild.example", "null", Context{"https://funkbild.example", "funkbild.example"}},
		// A trusted subdomain keeps the public RP ID, so its passkeys work on
		// the main site.
		{"https://funkbild.example", "https://clips.funkbild.example", Context{"https://clips.funkbild.example", "funkbild.example"}},
		// Normalization: case, default port, path.
		{"https://Funkbild.Example:443/app", "HTTPS://CLIPS.funkbild.example:443/x?y#z", Context{"https://clips.funkbild.example", "funkbild.example"}},
		{"https://Funkbild.Example:443/app", "", Context{"https://funkbild.example", "funkbild.example"}},
		// An unrelated trusted origin gets its own RP ID.
		{"https://funkbild.example", "https://other.example", Context{"https://other.example", "other.example"}},
		// Loopback and IP hosts never share an RP ID by suffix.
		{"http://localhost:2552", "http://localhost:5173", Context{"http://localhost:5173", "localhost"}},
		{"http://localhost:2552", "http://127.0.0.1:8080", Context{"http://127.0.0.1:8080", "127.0.0.1"}},
		// User info never matches a trusted origin.
		{"https://funkbild.example", "https://u:p@clips.funkbild.example", Context{"https://funkbild.example", "funkbild.example"}},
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
		{"funkbild.example", "funkbild.example", true},
		{"funkbild.example", "a.b.funkbild.example", true},
		{"FUNKBILD.example", "clips.funkbild.EXAMPLE", true},
		{"funkbild.example", "evilfunkbild.example", false},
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
	transports := "usb, nfc,laser, internal ,hybrid"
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
		"rp": {"name": "Funkbild", "id": "funkbild.example"},
		"user": {"id": "MDE5MGYzYTQtdXNlcg", "name": "zoe", "displayName": "zoe"},
		"pubKeyCredParams": [{"alg": -8, "type": "public-key"}, {"alg": -7, "type": "public-key"}, {"alg": -257, "type": "public-key"}],
		"timeout": 60000,
		"attestation": "none",
		"excludeCredentials": [
			{"id": "Y3JlZA", "transports": ["usb", "nfc", "internal", "hybrid"], "type": "public-key"},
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
	if len(got) != 4 || got["rpId"] != "funkbild.example" || got["timeout"] != float64(60000) ||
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
	in := RegistrationPayload{AccountID: &userID, FirstAdmin: &yes, Username: &username, Context: testCtx}
	raw, _ := json.Marshal(in)
	if string(raw) != `{"accountId":"`+userID+`","firstAdmin":true,"username":"zoe","webAuthnOrigin":"https://funkbild.example","webAuthnRpId":"funkbild.example"}` {
		t.Fatalf("payload %s", raw)
	}
	out, err := ParseRegistrationPayload(raw)
	if err != nil || *out.AccountID != userID || *out.FirstAdmin != true || *out.Username != "zoe" || out.UserID != nil || out.Context != testCtx {
		t.Fatalf("%+v %v", out, err)
	}
	// Registering with a passkey link uses the account and link IDs.
	link := `{"userId":"` + userID + `","linkId":"l","webAuthnOrigin":"https://funkbild.example","webAuthnRpId":"funkbild.example"}`
	out, err = ParseRegistrationPayload([]byte(link))
	if err != nil || *out.UserID != userID || *out.LinkID != "l" || out.AccountID != nil {
		t.Fatalf("%+v %v", out, err)
	}
	for _, bad := range []string{`{}`, `{"webAuthnOrigin":"o"}`, `{"webAuthnOrigin":1,"webAuthnRpId":"r"}`,
		`{"webAuthnOrigin":"o","webAuthnRpId":"r","userId":5}`, `{"webAuthnOrigin":"o","webAuthnRpId":"r","accountId":5}`,
		`{"webAuthnOrigin":"o","webAuthnRpId":"r","firstAdmin":"yes"}`,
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
