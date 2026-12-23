package securityapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/elster-works/funkbild/server/internal/api/securityapi"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

const publicServerURL = "http://localhost:2552"

type fixture struct {
	testutil.Site
	ctx        context.Context
	settings   *identitytest.Settings
	identity   *identity.Service
	challenges *webauthn.Challenges
}

// newFixture serves the package's routes on a fresh database: passkeys on,
// OIDC off.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	f := &fixture{
		ctx:        context.Background(),
		settings:   identitytest.NewSettings(pool),
		challenges: webauthn.NewChallenges(nil),
	}
	sessions := testutil.Sessions(pool)
	f.identity = identity.New(identity.Options{
		Pool:            pool,
		Settings:        f.settings,
		Sessions:        sessions,
		PublicServerURL: publicServerURL,
		Production:      true,
		SetupToken:      "0123456789abcdef0123456789abcdef",
	})
	router := httpx.NewRouter("/api/v1")
	securityapi.API{
		Pool:            pool,
		Sessions:        sessions,
		RateLimits:      auth.NewRateLimits(sessions),
		Identity:        f.identity,
		Challenges:      f.challenges,
		PublicServerURL: publicServerURL,
		TrustedOrigins:  []string{publicServerURL, "https://app.example.com"},
	}.Register(router)
	f.Site = testutil.ServeSite(t, pool, sessions.Attach(router))
	return f
}

// member is a signed-in user with a client.
type member struct {
	user   auth.User
	client *testutil.Client
	cookie *http.Cookie
}

func (f *fixture) member() member {
	f.T.Helper()
	user := testutil.CreateUser(f.T, f.Pool, testutil.UserOptions{})
	cookie := testutil.SessionCookie(f.T, f.Pool, user.ID)
	return member{user: user, client: f.NewBrowser(cookie), cookie: cookie}
}

// sessionID returns the id of the session a cookie authenticates.
func (f *fixture) sessionID(cookie *http.Cookie) string {
	f.T.Helper()
	return testutil.Value[string](f.T, f.Pool, `select id::text from auth_session where token_hash = $1`, auth.HashToken(cookie.Value))
}

// storedPasskey adds a passkey through the domain, without a ceremony.
func (f *fixture) storedPasskey(userID string) identity.Passkey {
	f.T.Helper()
	p, err := f.identity.AddPasskey(f.ctx, userID, testutil.WebSession(f.T, f.Pool, userID), identitytest.Credential(f.T), nil)
	testutil.NoError(f.T, err)
	return p
}

func (f *fixture) link(userID, providerAccountID string) string {
	f.T.Helper()
	return identitytest.Link(f.T, f.Pool, userID, providerAccountID)
}

func platformResponse(a *testutil.Authenticator, opts *webauthn.RegistrationOptions) map[string]any {
	response := a.RegistrationResponse(opts.RP.ID, opts.Challenge)
	response["authenticatorAttachment"] = "platform"
	return response
}

// startedRegistration is a decoded startMyPasskeyRegistration reply.
type startedRegistration struct {
	ChallengeID string                       `json:"challengeId"`
	Options     webauthn.RegistrationOptions `json:"options"`
}

func (m member) startRegistration(t *testing.T, headers ...string) startedRegistration {
	t.Helper()
	res := m.client.Do("POST", "/api/v1/me/passkeys/options", nil, headers...)
	spectest.Check(t, res.Expect(t, 200), "startMyPasskeyRegistration")
	out := testutil.ReadJSON[startedRegistration](t, res)
	return out
}
