package securityapi_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

type passkey struct {
	ID         string  `json:"id"`
	Name       *string `json:"name"`
	DeviceType string  `json:"deviceType"`
}

func (m member) listPasskeys(t *testing.T) []passkey {
	t.Helper()
	res := spectest.Check(t, m.client.Get("/api/v1/me/passkeys").Expect(t, 200), "listMyPasskeys")
	return testutil.ReadItems[passkey](t, res)
}

func TestListMyPasskeys(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	if got := m.listPasskeys(t); len(got) != 0 {
		t.Fatalf("passkeys %+v, want none", got)
	}
	first := f.storedPasskey(m.user.ID)
	second := f.storedPasskey(m.user.ID)
	f.storedPasskey(f.member().user.ID)
	// Listed while passkeys are off too.
	f.settings.SetPasskeys(false)
	got := m.listPasskeys(t)
	if len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Fatalf("passkeys %+v, want the caller's two, oldest first", got)
	}
	spectest.Check(t, f.Client.Get("/api/v1/me/passkeys"), "listMyPasskeys").ExpectError(t, 401, "unauthorized")
}

func TestAddPasskeyEndToEnd(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	existing := f.storedPasskey(m.user.ID)
	var existingCredential string
	testutil.NoError(t, f.Pool.QueryRow(f.ctx, `select credential_id from user_passkey where id = $1`, existing.ID).
		Scan(&existingCredential))
	// Registration does not depend on passkey sign-in being on.
	f.settings.SetPasskeys(false)

	started := m.startRegistration(t)
	opts := started.Options
	if opts.RP.ID != "localhost" || opts.RP.Name != "Funkbild" {
		t.Fatalf("rp %+v", opts.RP)
	}
	if opts.User.ID != base64.RawURLEncoding.EncodeToString([]byte(m.user.ID)) || opts.User.Name != m.user.Username || opts.User.DisplayName != m.user.Username {
		t.Fatalf("user %+v", opts.User)
	}
	if len(opts.ExcludeCredentials) != 1 || opts.ExcludeCredentials[0].ID != existingCredential ||
		opts.ExcludeCredentials[0].Transports == nil || strings.Join(*opts.ExcludeCredentials[0].Transports, ",") != "internal,hybrid" {
		t.Fatalf("excludeCredentials %+v", opts.ExcludeCredentials)
	}
	if opts.AuthenticatorSelection.ResidentKey != "required" || opts.AuthenticatorSelection.UserVerification != "required" || opts.Attestation != "none" {
		t.Fatalf("options %+v", opts)
	}
	// The challenge is tied to the account and marks the add-a-passkey flow:
	// only a user id, so sign-up (needs a username) and enroll (needs a link
	// id) refuse it.
	var owner string
	var payload []byte
	testutil.NoError(t, f.Pool.QueryRow(f.ctx, `select user_id::text, payload from auth_challenge where id = $1`, started.ChallengeID).
		Scan(&owner, &payload))
	parsed, err := webauthn.ParseRegistrationPayload(payload)
	testutil.NoError(t, err)
	if owner != m.user.ID || parsed.UserID == nil || *parsed.UserID != m.user.ID ||
		parsed.Username != nil || parsed.LinkID != nil || parsed.RecoveryHash != nil || parsed.FirstAdmin != nil ||
		parsed.Origin != publicServerURL || parsed.RPID != "localhost" {
		t.Fatalf("challenge owner %s payload %s", owner, payload)
	}

	authn := testutil.NewAuthenticator(t, publicServerURL)
	body := map[string]any{
		"challengeId": started.ChallengeID,
		"response":    platformResponse(authn, &opts),
		"name":        "  Laptop  ",
	}
	res := m.client.Do("POST", "/api/v1/me/passkeys", spectest.Request(t, "createMyPasskey", body))
	spectest.Check(t, res.Expect(t, 201), "createMyPasskey")
	created := testutil.ReadJSON[passkey](t, res)
	if created.Name == nil || *created.Name != "Laptop" || created.DeviceType != webauthn.DeviceMulti {
		t.Fatalf("created %+v", created)
	}
	var storedCredential, transports string
	testutil.NoError(t, f.Pool.QueryRow(f.ctx, `select credential_id, transports from user_passkey where id = $1`, created.ID).
		Scan(&storedCredential, &transports))
	if storedCredential != authn.ID() || transports != "internal,hybrid" {
		t.Fatalf("stored credential %q transports %q, want %q", storedCredential, transports, authn.ID())
	}
	list := m.listPasskeys(t)
	if len(list) != 2 || list[1].ID != created.ID {
		t.Fatalf("list %+v, want the new passkey last", list)
	}

	// The challenge was used up.
	res = m.client.Do("POST", "/api/v1/me/passkeys", body)
	spectest.Check(t, res, "createMyPasskey").ExpectError(t, 400, "passkey_challenge_expired")

	// The next registration excludes the new credential too.
	again := m.startRegistration(t)
	if len(again.Options.ExcludeCredentials) != 2 || again.Options.ExcludeCredentials[1].ID != authn.ID() {
		t.Fatalf("excludeCredentials %+v", again.Options.ExcludeCredentials)
	}
}

func TestAddPasskeyFromTrustedOrigin(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	started := m.startRegistration(t, "Origin", "https://app.example.com")
	if started.Options.RP.ID != "app.example.com" {
		t.Fatalf("rp id %q", started.Options.RP.ID)
	}
	body := map[string]any{
		"challengeId": strings.ToUpper(started.ChallengeID),
		"response":    platformResponse(testutil.NewAuthenticator(t, "https://app.example.com"), &started.Options),
	}
	res := m.client.Do("POST", "/api/v1/me/passkeys", body)
	spectest.Check(t, res.Expect(t, 201), "createMyPasskey")
	created := testutil.ReadJSON[passkey](t, res)
	if created.Name != nil {
		t.Fatalf("name %q, want unnamed", *created.Name)
	}
}

func TestCreateMyPasskeyErrors(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	other := f.member()

	t.Run("verification failure uses the challenge up", func(t *testing.T) {
		started := m.startRegistration(t)
		body := map[string]any{
			"challengeId": started.ChallengeID,
			"response":    platformResponse(testutil.NewAuthenticator(t, "https://evil.example"), &started.Options),
		}
		res := m.client.Do("POST", "/api/v1/me/passkeys", body)
		spectest.Check(t, res, "createMyPasskey").ExpectError(t, 400, "passkey_verification_failed")
		if n := f.Count(`select count(*) from auth_challenge where id = $1`, started.ChallengeID); n != 0 {
			t.Fatal("challenge survived a failed verification")
		}
	})

	t.Run("validation runs before the challenge is used", func(t *testing.T) {
		started := m.startRegistration(t)
		cases := []map[string]any{
			{},
			{"challengeId": "nope", "response": map[string]any{}},
			{"challengeId": started.ChallengeID, "response": map[string]any{"id": "x"}},
			{"challengeId": started.ChallengeID,
				"response": platformResponse(testutil.NewAuthenticator(t, publicServerURL), &started.Options),
				"name":     strings.Repeat("a", 65)},
			{"challengeId": started.ChallengeID,
				"response": platformResponse(testutil.NewAuthenticator(t, publicServerURL), &started.Options),
				"name":     7},
		}
		for _, body := range cases {
			res := m.client.Do("POST", "/api/v1/me/passkeys", body)
			spectest.Check(t, res, "createMyPasskey").ExpectError(t, 400, "validation_failed")
		}
		if n := f.Count(`select count(*) from auth_challenge where id = $1`, started.ChallengeID); n != 1 {
			t.Fatal("a malformed request used the challenge up")
		}
	})

	t.Run("challenges of other flows and accounts", func(t *testing.T) {
		ceremony := webauthn.Context{Origin: publicServerURL, RPID: "localhost"}
		str := func(s string) *string { return &s }
		yes := true
		payloads := map[string]webauthn.RegistrationPayload{
			"sign-up":         {Username: str("newbie"), Context: ceremony},
			"first admin":     {Username: str("root"), FirstAdmin: &yes, Context: ceremony},
			"enroll":          {UserID: str(m.user.ID), LinkID: str("3f0f7f8e-6a52-4c39-9f1f-6f3b8e3c2a10"), Context: ceremony},
			"recovery":        {UserID: str(m.user.ID), RecoveryHash: str("hash"), Context: ceremony},
			"another account": {UserID: str(other.user.ID), Context: ceremony},
		}
		for name, payload := range payloads {
			t.Run(name, func(t *testing.T) {
				options, err := webauthn.NewRegistrationOptions(ceremony, webauthn.User{ID: m.user.ID, Username: m.user.Username}, nil)
				testutil.NoError(t, err)
				id, err := f.challenges.Insert(f.ctx, f.Pool, webauthn.NewChallengeRow{
					Purpose: webauthn.PurposeRegistration, Identifier: m.user.ID,
					Challenge: options.Challenge, Payload: payload, TTL: webauthn.RegistrationTTL,
				})
				testutil.NoError(t, err)
				body := map[string]any{"challengeId": id, "response": platformResponse(testutil.NewAuthenticator(t, publicServerURL), options)}
				res := m.client.Do("POST", "/api/v1/me/passkeys", body)
				spectest.Check(t, res, "createMyPasskey").ExpectError(t, 400, "invalid_passkey_registration")
				if n := f.Count(`select count(*) from auth_challenge where id = $1`, id); n != 0 {
					t.Fatal("refused challenge was not used up")
				}
			})
		}
		if got := m.listPasskeys(t); len(got) != 0 {
			t.Fatalf("passkeys %+v, want none added", got)
		}
	})

	t.Run("a sign-in challenge is not a registration challenge", func(t *testing.T) {
		id, err := f.challenges.Insert(f.ctx, f.Pool, webauthn.NewChallengeRow{
			Purpose: webauthn.PurposeAuthentication, Identifier: webauthn.DiscoverableIdentifier,
			Challenge: webauthn.NewChallenge(), Payload: webauthn.Context{Origin: publicServerURL, RPID: "localhost"},
			TTL: webauthn.AuthenticationTTL,
		})
		testutil.NoError(t, err)
		started := m.startRegistration(t)
		body := map[string]any{"challengeId": id, "response": platformResponse(testutil.NewAuthenticator(t, publicServerURL), &started.Options)}
		spectest.Check(t, m.client.Do("POST", "/api/v1/me/passkeys", body), "createMyPasskey").ExpectError(t, 400, "passkey_challenge_expired")
	})

	t.Run("signed out", func(t *testing.T) {
		res := f.Client.Do("POST", "/api/v1/me/passkeys", map[string]any{})
		spectest.Check(t, res, "createMyPasskey").ExpectError(t, 401, "unauthorized")
		res = f.Client.Do("POST", "/api/v1/me/passkeys/options", nil)
		spectest.Check(t, res, "startMyPasskeyRegistration").ExpectError(t, 401, "unauthorized")
	})
}

func TestUpdateMyPasskey(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	p := f.storedPasskey(m.user.ID)
	foreign := f.storedPasskey(f.member().user.ID)
	path := "/api/v1/me/passkeys/" + p.ID

	rename := func(t *testing.T, body any) *passkey {
		t.Helper()
		res := m.client.Do("PATCH", path, body)
		spectest.Check(t, res.Expect(t, 200), "updateMyPasskey")
		out := testutil.ReadJSON[passkey](t, res)
		return &out
	}
	if got := rename(t, map[string]any{"name": "  Phone "}); got.Name == nil || *got.Name != "Phone" {
		t.Fatalf("renamed %+v", got)
	}
	if got := rename(t, map[string]any{"name": "   "}); got.Name != nil {
		t.Fatalf("blank name kept %q", *got.Name)
	}
	rename(t, map[string]any{"name": "Phone"})
	if got := rename(t, json.RawMessage(`{"name":null}`)); got.Name != nil {
		t.Fatalf("null name kept %q", *got.Name)
	}
	// Matched case-insensitively.
	res := m.client.Do("PATCH", "/api/v1/me/passkeys/"+strings.ToUpper(p.ID), map[string]any{"name": "Key"})
	spectest.Check(t, res.Expect(t, 200), "updateMyPasskey")

	for _, body := range []any{map[string]any{}, map[string]any{"name": strings.Repeat("é", 65)}, map[string]any{"name": 1}} {
		spectest.Check(t, m.client.Do("PATCH", path, body), "updateMyPasskey").ExpectError(t, 400, "validation_failed")
	}
	spectest.Check(t, m.client.Do("PATCH", "/api/v1/me/passkeys/nope", map[string]any{"name": "x"}), "updateMyPasskey").ExpectIssue(t, "passkeyId")
	// The path is checked before the body.
	spectest.Check(t, m.client.Do("PATCH", "/api/v1/me/passkeys/nope", map[string]any{"name": 1}), "updateMyPasskey").ExpectIssue(t, "passkeyId")
	spectest.Check(t, m.client.Do("PATCH", "/api/v1/me/passkeys/"+foreign.ID, map[string]any{"name": "x"}), "updateMyPasskey").ExpectError(t, 404, "not_found")
	spectest.Check(t, m.client.Do("PATCH", "/api/v1/me/passkeys/00000000-0000-4000-8000-000000000000", map[string]any{"name": "x"}), "updateMyPasskey").ExpectError(t, 404, "not_found")
	spectest.Check(t, f.Client.Do("PATCH", path, map[string]any{"name": "x"}), "updateMyPasskey").ExpectError(t, 401, "unauthorized")
}

func TestDeleteMyPasskey(t *testing.T) {
	f := newFixture(t)

	t.Run("the last sign-in method stays", func(t *testing.T) {
		m := f.member()
		p := f.storedPasskey(m.user.ID)
		res := m.client.Do("DELETE", "/api/v1/me/passkeys/"+p.ID, nil)
		spectest.Check(t, res, "deleteMyPasskey").ExpectError(t, 400, "last_sign_in_method")
		// The method check runs before the existence check: a user with no
		// method is refused even for an unknown id, while this one keeps
		// the passkey and gets a 404.
		unknown := "/api/v1/me/passkeys/00000000-0000-4000-8000-000000000000"
		spectest.Check(t, m.client.Do("DELETE", unknown, nil), "deleteMyPasskey").ExpectError(t, 404, "not_found")
		spectest.Check(t, f.member().client.Do("DELETE", unknown, nil), "deleteMyPasskey").ExpectError(t, 400, "last_sign_in_method")
		// A malformed id is refused before the sign-in-method check, which
		// the spec orders only before the existence check.
		spectest.Check(t, f.member().client.Do("DELETE", "/api/v1/me/passkeys/nope", nil), "deleteMyPasskey").ExpectIssue(t, "passkeyId")
		// A linked account does not count while the provider is off.
		f.link(m.user.ID, "sub-"+m.user.ID)
		res = m.client.Do("DELETE", "/api/v1/me/passkeys/"+p.ID, nil)
		spectest.Check(t, res, "deleteMyPasskey").ExpectError(t, 400, "last_sign_in_method")
		if got := m.listPasskeys(t); len(got) != 1 {
			t.Fatalf("passkeys %+v", got)
		}
	})

	t.Run("a linked account keeps sign-in", func(t *testing.T) {
		f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
		defer f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = false })
		m := f.member()
		p := f.storedPasskey(m.user.ID)
		f.link(m.user.ID, "sub-"+m.user.ID)
		res := m.client.Do("DELETE", "/api/v1/me/passkeys/"+p.ID, nil)
		spectest.Check(t, res.Expect(t, 204), "deleteMyPasskey")
		if got := m.listPasskeys(t); len(got) != 0 {
			t.Fatalf("passkeys %+v", got)
		}
	})

	t.Run("another passkey keeps sign-in", func(t *testing.T) {
		m := f.member()
		first := f.storedPasskey(m.user.ID)
		second := f.storedPasskey(m.user.ID)
		foreign := f.storedPasskey(f.member().user.ID)
		res := m.client.Do("DELETE", "/api/v1/me/passkeys/"+foreign.ID, nil)
		spectest.Check(t, res, "deleteMyPasskey").ExpectError(t, 404, "not_found")
		res = m.client.Do("DELETE", "/api/v1/me/passkeys/"+strings.ToUpper(first.ID), nil)
		spectest.Check(t, res.Expect(t, 204), "deleteMyPasskey")
		if got := m.listPasskeys(t); len(got) != 1 || got[0].ID != second.ID {
			t.Fatalf("passkeys %+v", got)
		}
		res = m.client.Do("DELETE", "/api/v1/me/passkeys/nope", nil)
		spectest.Check(t, res, "deleteMyPasskey").ExpectIssue(t, "passkeyId")
	})

	t.Run("signed out", func(t *testing.T) {
		res := f.Client.Do("DELETE", "/api/v1/me/passkeys/00000000-0000-4000-8000-000000000000", nil)
		spectest.Check(t, res, "deleteMyPasskey").ExpectError(t, 401, "unauthorized")
	})
}
