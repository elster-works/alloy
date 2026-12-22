package authapi

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/identity/identitytest"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

const (
	publicURL    = "http://localhost:2552"
	publicOrigin = "http://localhost:2552"
	rpID         = "localhost"
	setupToken   = "0123456789abcdef0123456789abcdef"
)

type fixture struct {
	testutil.Site
	ctx      context.Context
	settings *identitytest.Settings
	identity *identity.Service
	sessions *auth.Sessions
}

// newFixture serves the package on a fresh database: setup complete,
// passkeys on, registrations open, OIDC off.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, testutil.Sessions)
}

// newFixtureWith builds the fixture with a session store of its own.
func newFixtureWith(t *testing.T, newSessions func(*pgxpool.Pool) *auth.Sessions) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	settings := identitytest.NewSettings(pool)
	settings.Update(func(s *identitytest.Values) {
		s.OpenRegistrations = true
		s.RequireAuthToBrowse = false
		s.Secret = ""
		s.OIDC = config.OIDC{
			DisplayName: "SSO", AllowSignUp: true, Scopes: []string{"openid", "profile"},
			TokenAuthMethod: string(oidc.ClientSecretPost), UIDClaim: "sub",
			UsernameClaim: "preferred_username", AvatarClaim: "picture", GroupsClaim: "funkbild_groups",
			QuotaClaim: "funkbild_quota", AuthParams: map[string]string{},
		}
	})
	sessions := newSessions(pool)
	svc := identity.New(identity.Options{
		Pool: pool, Settings: settings, Sessions: sessions,
		PublicServerURL: publicURL, Production: true, SetupToken: setupToken,
	})
	router := httpx.NewRouter("/api/v1")
	API{
		Pool:            pool,
		Sessions:        sessions,
		RateLimits:      auth.NewRateLimits(sessions),
		Identity:        svc,
		Settings:        settings,
		Challenges:      webauthn.NewChallenges(nil),
		PublicServerURL: publicURL,
		TrustedOrigins:  []string{"http://trusted.example"},
	}.Register(router)
	return &fixture{
		ctx: context.Background(), settings: settings, identity: svc,
		sessions: sessions,
		Site:     testutil.ServeSite(t, pool, sessions.Attach(router)),
	}
}

func (f *fixture) user(opts testutil.UserOptions) auth.User {
	f.T.Helper()
	return testutil.CreateUser(f.T, f.Pool, opts)
}

// suspend disables an account as an administrator would.
func (f *fixture) suspend(userID string) {
	f.Exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, userID)
}

// selfDisable disables an account as its owner would.
func (f *fixture) selfDisable(userID string) {
	f.Exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = null where id = $1`, userID)
}

// expectCookie checks that res set (maxAge > 0) or cleared (maxAge < 0)
// cookie name with path.
func expectCookie(t testing.TB, res *testutil.Response, name, path string, maxAge int, httpOnly bool) *http.Cookie {
	t.Helper()
	c := res.Cookie(name)
	if c == nil {
		t.Fatalf("%s %s: no Set-Cookie for %s (got %v)", res.Request.Method, res.Request.URL.Path, name, res.Header.Values("Set-Cookie"))
	}
	if c.Path != path || c.HttpOnly != httpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie %s: path %q httpOnly %v sameSite %v, want %q %v Lax", name, c.Path, c.HttpOnly, c.SameSite, path, httpOnly)
	}
	switch {
	case maxAge < 0 && (c.MaxAge >= 0 || c.Value != ""):
		t.Errorf("cookie %s: want cleared, got value %q maxAge %d", name, c.Value, c.MaxAge)
	case maxAge > 0 && c.MaxAge != maxAge:
		t.Errorf("cookie %s: maxAge %d, want %d", name, c.MaxAge, maxAge)
	}
	return c
}

func newAuthenticator(t *testing.T) *testutil.Authenticator {
	t.Helper()
	return testutil.NewAuthenticator(t, publicOrigin)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *fixture) signUp(browser *testutil.Client, a *testutil.Authenticator, username string) identitytest.Session {
	f.T.Helper()
	return testutil.ReadJSON[identitytest.Session](f.T, identitytest.SignUp(f.T, browser, a, username))
}

// Fake OpenID provider.

const (
	idpClientID = "funkbild-client"
	idpSecret   = "s3cret"
	idpCode     = "the-code"
)

var (
	idpKeyOnce sync.Once
	idpKey     *rsa.PrivateKey
)

type fakeIdP struct {
	srv *httptest.Server

	mu sync.Mutex
	// claims are the ID token claims; nonce and codeChallenge are what the
	// authorization request carried.
	claims        map[string]any
	nonce         string
	codeChallenge string
	tokenError    string
	tokenHits     int
}

func newIdP(t *testing.T) *fakeIdP {
	t.Helper()
	idpKeyOnce.Do(func() {
		var err error
		if idpKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	idp := &fakeIdP{claims: map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		base := idp.srv.URL
		writeJSON(w, 200, map[string]any{
			"issuer":                                base,
			"authorization_endpoint":                base + "/authorize",
			"token_endpoint":                        base + "/token",
			"jwks_uri":                              base + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		pub := idpKey.PublicKey
		writeJSON(w, 200, map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", idp.token)
	idp.srv = httptest.NewServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func (idp *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.tokenHits++
	if err := r.ParseForm(); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid_request"})
		return
	}
	f := r.PostForm
	if f.Get("client_id") != idpClientID || f.Get("client_secret") != idpSecret {
		writeJSON(w, 401, map[string]any{"error": "invalid_client"})
		return
	}
	if idp.tokenError != "" {
		writeJSON(w, 400, map[string]any{"error": idp.tokenError, "error_description": "denied by test"})
		return
	}
	verifier := f.Get("code_verifier")
	if f.Get("code") != idpCode || f.Get("redirect_uri") != oidc.CallbackURL(publicURL) ||
		verifier == "" || oidc.CodeChallenge(verifier) != idp.codeChallenge {
		writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
		return
	}
	now := time.Now().Unix()
	claims := map[string]any{"iss": idp.srv.URL, "aud": idpClientID, "exp": now + 300, "iat": now, "nonce": idp.nonce}
	for k, v := range idp.claims {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	writeJSON(w, 200, map[string]any{
		"access_token": "access", "token_type": "Bearer", "expires_in": 3600,
		"id_token": signRS256(map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"}, claims),
	})
}

func signRS256(header, claims map[string]any) string {
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := b64(h) + "." + b64(c)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, idpKey, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return input + "." + b64(sig)
}

// as sets the identity the next token response carries.
func (idp *fakeIdP) as(claims map[string]any) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.claims = claims
}

// authorized records what an authorization URL asked for, as the provider's
// authorization endpoint would, and returns its state.
func (idp *fakeIdP) authorized(t testing.TB, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil || !strings.HasPrefix(rawURL, idp.srv.URL+"/authorize?") {
		t.Fatalf("authorization URL %q is not the provider's", rawURL)
	}
	q := u.Query()
	if q.Get("redirect_uri") != oidc.CallbackURL(publicURL) || q.Get("client_id") != idpClientID ||
		q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" {
		t.Fatalf("authorization URL %q lacks the expected parameters", rawURL)
	}
	if q.Get("nonce") == "" {
		t.Fatalf("authorization URL %q carries no nonce", rawURL)
	}
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.nonce = q.Get("nonce")
	idp.codeChallenge = q.Get("code_challenge")
	return q.Get("state")
}

// enableOIDC points the settings at idp.
func (f *fixture) enableOIDC(idp *fakeIdP) {
	f.settings.Update(func(s *identitytest.Values) {
		s.Secret = idpSecret
		s.OIDC.Enabled = true
		s.OIDC.ClientID = idpClientID
		s.OIDC.IssuerURL = idp.srv.URL
		s.OIDC.PKCE = true
	})
}

// oauthStart starts an OIDC flow at path from browser and returns the state
// after the provider "authorized" it.
func (f *fixture) oauthStart(idp *fakeIdP, browser *testutil.Client, op, path string, body any) string {
	f.T.Helper()
	res := spectest.Check(f.T, browser.Do("POST", path, body).Expect(f.T, 200), op)
	expectCookie(f.T, res, auth.OAuthStateCookie, oidc.CallbackPath, int(oidc.StateTTL/time.Second), true)
	var out struct {
		URL string `json:"url"`
	}
	res.JSON(f.T, &out)
	return idp.authorized(f.T, out.URL)
}

// callback sends browser back from the provider and returns the redirect
// target.
func callback(t testing.TB, browser *testutil.Client, query url.Values) (*testutil.Response, *url.URL) {
	t.Helper()
	res := browser.Get(oidc.CallbackPath + "?" + query.Encode())
	spectest.Check(t, res, "handleOAuthCallback")
	res.Expect(t, http.StatusFound)
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("Location %q: %v", res.Header.Get("Location"), err)
	}
	return res, loc
}

func codeQuery(state string) url.Values {
	return url.Values{"code": {idpCode}, "state": {state}}
}

// call sends a request from c and checks the response against the spec.
func (f *fixture) call(c *testutil.Client, op, method, path string, body any) *testutil.Response {
	f.T.Helper()
	return spectest.Check(f.T, c.Do(method, path, body), op)
}
