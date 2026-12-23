package securityapi_test

import (
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestRecoveryKey(t *testing.T) {
	f := newFixture(t)
	m := f.member()

	status := func(t *testing.T) *string {
		t.Helper()
		res := spectest.Check(t, m.client.Get("/api/v1/me/recovery-key").Expect(t, 200), "getMyRecoveryKey")
		var body struct {
			CreatedAt *string `json:"createdAt"`
		}
		res.JSON(t, &body)
		return body.CreatedAt
	}
	type newKey struct {
		RecoveryKey string `json:"recoveryKey"`
		CreatedAt   string `json:"createdAt"`
	}
	rotate := func(t *testing.T) newKey {
		t.Helper()
		res := spectest.Check(t, m.client.Do("POST", "/api/v1/me/recovery-key", nil).Expect(t, 200), "rotateMyRecoveryKey")
		var key newKey
		res.JSON(t, &key)
		return key
	}

	if got := status(t); got != nil {
		t.Fatalf("createdAt %q without a key", *got)
	}
	old := rotate(t)
	if got := status(t); got == nil || *got != old.CreatedAt {
		t.Fatalf("createdAt %v, want %s", got, old.CreatedAt)
	}
	if _, err := f.identity.StartRecovery(f.ctx, m.user.Username, old.RecoveryKey); err != nil {
		t.Fatalf("first key does not open the account: %v", err)
	}

	time.Sleep(2 * time.Millisecond)
	current := rotate(t)
	if current.RecoveryKey == old.RecoveryKey {
		t.Fatal("rotation kept the key")
	}
	if got := status(t); got == nil || *got != current.CreatedAt {
		t.Fatalf("createdAt %v, want %s", got, current.CreatedAt)
	}
	if _, err := f.identity.StartRecovery(f.ctx, m.user.Username, old.RecoveryKey); err == nil {
		t.Fatal("the replaced key still opens the account")
	}
	if _, err := f.identity.StartRecovery(f.ctx, m.user.Username, current.RecoveryKey); err != nil {
		t.Fatalf("the new key does not open the account: %v", err)
	}

	// Listed regardless, refused to rotate while passkeys are off.
	f.settings.SetPasskeys(false)
	status(t)
	res := m.client.Do("POST", "/api/v1/me/recovery-key", nil)
	spectest.Check(t, res, "rotateMyRecoveryKey").ExpectError(t, 400, "passkeys_disabled")

	spectest.Check(t, f.Client.Get("/api/v1/me/recovery-key"), "getMyRecoveryKey").ExpectError(t, 401, "unauthorized")
	spectest.Check(t, f.Client.Do("POST", "/api/v1/me/recovery-key", nil), "rotateMyRecoveryKey").ExpectError(t, 401, "unauthorized")
}

type linkedAccount struct {
	ID        string `json:"id"`
	AccountID string `json:"accountId"`
	Usable    bool   `json:"usable"`
}

func (m member) linkedAccounts(t *testing.T) []linkedAccount {
	t.Helper()
	res := spectest.Check(t, m.client.Get("/api/v1/me/accounts").Expect(t, 200), "listMyLinkedAccounts")
	return testutil.ReadItems[linkedAccount](t, res)
}

func TestListMyLinkedAccounts(t *testing.T) {
	f := newFixture(t)
	m := f.member()
	if got := m.linkedAccounts(t); len(got) != 0 {
		t.Fatalf("accounts %+v", got)
	}
	f.link(m.user.ID, "first")
	f.link(m.user.ID, "second")
	f.link(f.member().user.ID, "foreign")
	identitytest.LinkFrom(t, f.Pool, m.user.ID, "https://old.example.com", "elsewhere")
	// Listed while the provider is off.
	for _, enabled := range []bool{false, true} {
		f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = enabled })
		got := m.linkedAccounts(t)
		if len(got) != 3 || got[0].AccountID != "first" || got[1].AccountID != "second" || got[2].AccountID != "elsewhere" {
			t.Fatalf("accounts %+v", got)
		}
		if got[0].Usable != enabled || got[1].Usable != enabled || got[2].Usable {
			t.Fatalf("usable with the provider on: %t: %+v", enabled, got)
		}
	}
	spectest.Check(t, f.Client.Get("/api/v1/me/accounts"), "listMyLinkedAccounts").ExpectError(t, 401, "unauthorized")
}

func TestUnlinkMyAccount(t *testing.T) {
	f := newFixture(t)
	f.settings.Update(func(s *identitytest.Values) { s.OIDC.Enabled = true })
	m := f.member()
	const accounts = "/api/v1/me/accounts/"
	unknown := accounts + "00000000-0000-4000-8000-000000000000"
	path := accounts + f.link(m.user.ID, "user|42 /x")

	// The only sign-in method stays. The check runs before the existence
	// check, so a user with no method is refused even for an unknown id.
	spectest.Check(t, m.client.Do("DELETE", path, nil), "unlinkMyAccount").ExpectError(t, 400, "last_sign_in_method")
	spectest.Check(t, f.member().client.Do("DELETE", unknown, nil), "unlinkMyAccount").ExpectError(t, 400, "last_sign_in_method")
	// A passkey counts only while passkeys are on.
	f.storedPasskey(m.user.ID)
	f.settings.SetPasskeys(false)
	spectest.Check(t, m.client.Do("DELETE", path, nil), "unlinkMyAccount").ExpectError(t, 400, "last_sign_in_method")
	f.settings.SetPasskeys(true)

	spectest.Check(t, m.client.Do("DELETE", unknown, nil), "unlinkMyAccount").ExpectError(t, 404, "not_found")
	spectest.Check(t, m.client.Do("DELETE", accounts+"user%7C42", nil), "unlinkMyAccount").ExpectIssue(t, "linkId")

	// The same subject at another issuer is another link.
	elsewhere := identitytest.LinkFrom(t, f.Pool, m.user.ID, "https://old.example.com", "user|42 /x")
	spectest.Check(t, m.client.Do("DELETE", path, nil).Expect(t, 204), "unlinkMyAccount")
	if got := m.linkedAccounts(t); len(got) != 1 || got[0].ID != elsewhere {
		t.Fatalf("accounts %+v", got)
	}

	// Another user's identity is not found and stays linked.
	other := f.member()
	theirs := accounts + f.link(other.user.ID, "theirs")
	spectest.Check(t, m.client.Do("DELETE", theirs, nil), "unlinkMyAccount").ExpectError(t, 404, "not_found")
	if got := other.linkedAccounts(t); len(got) != 1 {
		t.Fatalf("other's accounts %+v", got)
	}

	spectest.Check(t, f.Client.Do("DELETE", path, nil), "unlinkMyAccount").ExpectError(t, 401, "unauthorized")
}
