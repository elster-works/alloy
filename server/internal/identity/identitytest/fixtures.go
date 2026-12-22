// Package identitytest supplies settings and credentials for identity and API tests.
package identitytest

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// Settings lets tests change sign-in options while requests are in flight.
type Settings struct {
	pool   *pgxpool.Pool
	mu     sync.Mutex
	values Values
}

type Values struct {
	config.Auth
	OIDC          config.OIDC
	Secret        string
	SetupComplete bool
	Appearance    config.Appearance
	DefaultQuota  *int64
}

// Issuer is the provider's issuer in NewSettings, and of the identities Link
// stores.
const Issuer = "https://idp.example.com"

// NewSettings starts with setup complete, passkeys enabled and OIDC off.
func NewSettings(pool *pgxpool.Pool) *Settings {
	return &Settings{pool: pool, values: Values{
		Auth:          config.Auth{PasskeyEnabled: true, RequireAuthToBrowse: true},
		SetupComplete: true,
		OIDC: config.OIDC{
			DisplayName: "SSO", IssuerURL: Issuer, Scopes: []string{"openid"},
			UIDClaim: "sub", UsernameClaim: "preferred_username",
		},
		Secret: "test-secret",
	}}
}

func (s *Settings) Update(change func(*Values)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.values)
}

func (s *Settings) current() Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values
}

func (s *Settings) SetPasskeys(enabled bool) {
	s.Update(func(v *Values) { v.PasskeyEnabled = enabled })
}
func (s *Settings) OpenRegistrations() bool   { return s.current().OpenRegistrations }
func (s *Settings) PasskeyEnabled() bool      { return s.current().PasskeyEnabled }
func (s *Settings) RequireAuthToBrowse() bool { return s.current().RequireAuthToBrowse }
func (s *Settings) OIDCUsable() bool {
	v := s.current()
	return v.OIDC.Enabled && v.Secret != ""
}
func (s *Settings) OIDC() config.OIDC             { return s.current().OIDC.Clone() }
func (s *Settings) OIDCClientSecret() string      { return s.current().Secret }
func (s *Settings) Appearance() config.Appearance { return s.current().Appearance }
func (s *Settings) Limits() config.Limits {
	return config.Limits{DefaultStorageQuotaBytes: s.current().DefaultQuota, UploadTTLSec: 900}
}
func (s *Settings) SetupComplete() bool { return s.current().SetupComplete }
func (s *Settings) CompleteSetup(ctx context.Context, create func(pgx.Tx) error) error {
	if err := db.Tx(ctx, s.pool, create); err != nil {
		return err
	}
	s.Update(func(v *Values) { v.SetupComplete = true })
	return nil
}
func (s *Settings) Subscribe(func(config.Section)) func() { return func() {} }

func Credential(t testing.TB) webauthn.Registration {
	t.Helper()
	a := testutil.NewAuthenticator(t, "")
	return webauthn.Registration{
		CredentialID: a.ID(), PublicKey: a.COSEKey(), DeviceType: webauthn.DeviceMulti,
		BackedUp: true, Transports: []string{"internal", "hybrid"},
		AAGUID: "00000000-0000-0000-0000-000000000000",
	}
}

// Link links an identity of Issuer to the user and returns the link's id.
func Link(t testing.TB, pool *pgxpool.Pool, userID, accountID string) string {
	t.Helper()
	return LinkFrom(t, pool, userID, Issuer, accountID)
}

// LinkFrom links an identity of any issuer. With "" the link has none, as one
// made before issuers were stored.
func LinkFrom(t testing.TB, pool *pgxpool.Pool, userID, issuer, accountID string) string {
	t.Helper()
	return testutil.Value[string](t, pool, `
		insert into auth_account (user_id, provider_id, issuer, provider_account_id, account_label)
		values ($1, 'oidc', nullif($2, ''), $3, $3) returning id`, userID, issuer, accountID)
}

// Session contains the fields checked by session and passkey tests.
type Session struct {
	Session struct {
		UserID string `json:"userId"`
	} `json:"session"`
	User struct {
		ID          string   `json:"id"`
		Username    string   `json:"username"`
		Permissions []string `json:"permissions"`
		Groups      []struct {
			ID   string `json:"id"`
			Slug string `json:"slug"`
			Name string `json:"name"`
		} `json:"groups"`
		Status string `json:"status"`
	} `json:"user"`
}

// CurrentSession reads the browser's session, or nil when signed out.
func CurrentSession(t testing.TB, c *testutil.Client) *Session {
	t.Helper()
	res := spectest.Check(t, c.Get("/api/v1/auth/session").Expect(t, 200), "getSession")
	return testutil.ReadJSON[*Session](t, res)
}

// SignUp completes both steps of a passkey sign-up.
func SignUp(t testing.TB, c *testutil.Client, a *testutil.Authenticator, username string) *testutil.Response {
	t.Helper()
	opts := testutil.ReadCeremony(t, spectest.Check(t, c.Do("POST", "/api/v1/auth/passkey/sign-up/options",
		map[string]any{"username": username}).Expect(t, 200), "startPasskeySignUp"))
	body := spectest.Request(t, "finishPasskeySignUp", a.Register(opts))
	return spectest.Check(t, c.Do("POST", "/api/v1/auth/passkey/sign-up/verify", body).Expect(t, 200), "finishPasskeySignUp")
}

func StartSignIn(t testing.TB, c *testutil.Client) testutil.Ceremony {
	t.Helper()
	res := c.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil).Expect(t, 200)
	return testutil.ReadCeremony(t, spectest.Check(t, res, "startPasskeySignIn"))
}
