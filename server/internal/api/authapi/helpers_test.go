package authapi

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/oidc"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
	"github.com/zekurio/alloy/server/internal/webauthn"
)

const (
	publicURL    = "http://localhost:2552"
	publicOrigin = "http://localhost:2552"
	rpID         = "localhost"
	setupToken   = "0123456789abcdef0123456789abcdef"
)

// fakeSettings implements identity.Settings and Settings with values a test
// flips directly.
type fakeSettings struct {
	pool *pgxpool.Pool

	mu                sync.Mutex
	openRegistrations bool
	passkeyEnabled    bool
	oidcEnabled       bool
	secret            string
	setupComplete     bool
	oidc              config.OIDC
}

func (f *fakeSettings) lock() func() { f.mu.Lock(); return f.mu.Unlock }

func (f *fakeSettings) OpenRegistrations() bool   { defer f.lock()(); return f.openRegistrations }
func (f *fakeSettings) PasskeyEnabled() bool      { defer f.lock()(); return f.passkeyEnabled }
func (f *fakeSettings) RequireAuthToBrowse() bool { return false }
func (f *fakeSettings) OIDCUsable() bool          { defer f.lock()(); return f.oidcEnabled && f.secret != "" }
func (f *fakeSettings) OIDC() config.OIDC         { defer f.lock()(); return f.oidc.Clone() }
func (f *fakeSettings) OIDCClientSecret() string  { defer f.lock()(); return f.secret }
func (f *fakeSettings) Appearance() config.Appearance {
	return config.Appearance{}
}
func (f *fakeSettings) Limits() config.Limits { return config.Limits{UploadTTLSec: 900} }
func (f *fakeSettings) SetupComplete() bool   { defer f.lock()(); return f.setupComplete }
func (f *fakeSettings) CompleteSetup(ctx context.Context, create func(pgx.Tx) error) error {
	if err := db.Tx(ctx, f.pool, create); err != nil {
		return err
	}
	defer f.lock()()
	f.setupComplete = true
	return nil
}
func (f *fakeSettings) Subscribe(func(config.Section)) func() { return func() {} }

func (f *fakeSettings) set(fn func(f *fakeSettings)) { defer f.lock()(); fn(f) }

var (
	_ identity.Settings = (*fakeSettings)(nil)
	_ Settings          = (*fakeSettings)(nil)
)

// fakeDeletion is an AccountDeletionState with deletions a test starts.
type fakeDeletion struct {
	mu       sync.Mutex
	deleting map[string]bool
}

func (d *fakeDeletion) WithInactive(userID string, op func() error) (bool, error) {
	d.mu.Lock()
	busy := d.deleting[userID]
	d.mu.Unlock()
	if busy {
		return false, nil
	}
	return true, op()
}

type fixture struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	settings *fakeSettings
	identity *identity.Service
	sessions *auth.Sessions
	deletion *fakeDeletion
	router   *httpx.Router
	handler  http.Handler
	// browser is an anonymous client with its own cookie jar.
	browser *testutil.Client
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
	settings := &fakeSettings{
		pool:              pool,
		openRegistrations: true,
		passkeyEnabled:    true,
		setupComplete:     true,
		oidc: config.OIDC{
			DisplayName: "SSO", AllowSignUp: true, Scopes: []string{"openid", "profile"},
			TokenAuthMethod: string(oidc.ClientSecretPost), UIDClaim: "sub",
			UsernameClaim: "preferred_username", AvatarClaim: "picture", RoleClaim: "alloy_role",
			QuotaClaim: "alloy_quota", AuthParams: map[string]string{},
		},
	}
	sessions := newSessions(pool)
	svc := identity.New(identity.Options{
		Pool: pool, Settings: settings, Sessions: sessions,
		PublicServerURL: publicURL, Production: true, SetupToken: setupToken,
	})
	deletion := &fakeDeletion{deleting: map[string]bool{}}
	api := New(Deps{
		Pool:            pool,
		Sessions:        sessions,
		RateLimits:      auth.NewRateLimits(sessions),
		Identity:        svc,
		Settings:        settings,
		Challenges:      webauthn.NewChallenges(nil),
		AccountDeletion: deletion,
		PublicServerURL: publicURL,
		TrustedOrigins:  []string{"http://trusted.example"},
	})
	router := httpx.NewRouter("/api/v1")
	api.Register(router)
	spectest.AssertRoutesInSpec(t, router.Routes())
	handler := sessions.Attach(router)
	return &fixture{
		t: t, ctx: context.Background(), pool: pool, settings: settings, identity: svc,
		sessions: sessions, deletion: deletion, router: router, handler: handler,
		browser: testutil.Serve(t, handler),
	}
}

// newBrowser is another anonymous browser on the same server.
func (f *fixture) newBrowser() *testutil.Client {
	return f.browser.As(&http.Cookie{Name: "unused", Value: "x", Path: "/"})
}

// signedIn is a browser holding a session of user.
func (f *fixture) signedIn(userID string) *testutil.Client {
	return f.browser.As(testutil.SessionCookie(f.t, f.pool, userID))
}

func (f *fixture) user(opts testutil.UserOptions) auth.User {
	f.t.Helper()
	return testutil.CreateUser(f.t, f.pool, opts)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("exec %q: %v", sql, err)
	}
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("count %q: %v", sql, err)
	}
	return n
}

// suspend disables an account as an administrator would.
func (f *fixture) suspend(userID string) {
	f.exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = now() where id = $1`, userID)
}

// selfDisable disables an account as its owner would.
func (f *fixture) selfDisable(userID string) {
	f.exec(`update "user" set status = 'disabled', disabled_at = now(), admin_suspended_at = null where id = $1`, userID)
}

// cookie returns the Set-Cookie of name on res, or nil.
func cookie(res *testutil.Response, name string) *http.Cookie {
	var found *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == name {
			found = c
		}
	}
	return found
}

// expectCookie checks that res set (maxAge > 0) or cleared (maxAge < 0)
// cookie name with path.
func expectCookie(t *testing.T, res *testutil.Response, name, path string, maxAge int, httpOnly bool) *http.Cookie {
	t.Helper()
	c := cookie(res, name)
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

func expectCode(t *testing.T, res *testutil.Response, status int, code string) {
	t.Helper()
	res.Expect(t, status)
	if got := res.ErrorCode(); got != code {
		t.Fatalf("%s %s: error code %q, want %q (%s)", res.Request.Method, res.Request.URL.Path, got, code, res.Body)
	}
}

// errorMessage returns error.message of an API error body.
func errorMessage(res *testutil.Response) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	json.Unmarshal(res.Body, &body) //nolint:errcheck
	return body.Error.Message
}

type sessionBody struct {
	Session struct {
		ID     string `json:"id"`
		UserID string `json:"userId"`
	} `json:"session"`
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
		Status   string `json:"status"`
	} `json:"user"`
}

func sessionOf(t *testing.T, res *testutil.Response) sessionBody {
	t.Helper()
	var s sessionBody
	res.JSON(t, &s)
	return s
}

// whoami reads the session of a browser.
func whoami(t *testing.T, c *testutil.Client) *sessionBody {
	t.Helper()
	res := spectest.Check(t, c.Get("/api/v1/auth/session").Expect(t, 200), "getSession")
	if string(res.Body) == "null\n" {
		return nil
	}
	s := sessionOf(t, res)
	return &s
}

// Software authenticator: ES256, attestation "none", user presence and
// verification, backup eligible and backed up.

type authenticator struct {
	key     *ecdsa.PrivateKey
	credID  []byte
	counter uint32
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id) //nolint:errcheck
	return &authenticator{key: key, credID: id}
}

func (a *authenticator) id() string { return b64(a.credID) }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// cborMap is a CBOR map with keys and values interleaved, in order.
type cborMap []any

func cbor(v any) []byte {
	head := func(major byte, n uint64) []byte {
		m := major << 5
		switch {
		case n < 24:
			return []byte{m | byte(n)}
		case n <= 0xff:
			return []byte{m | 24, byte(n)}
		case n <= 0xffff:
			return binary.BigEndian.AppendUint16([]byte{m | 25}, uint16(n))
		}
		return binary.BigEndian.AppendUint32([]byte{m | 26}, uint32(n))
	}
	switch x := v.(type) {
	case int:
		if x < 0 {
			return head(1, uint64(-x-1))
		}
		return head(0, uint64(x))
	case []byte:
		return append(head(2, uint64(len(x))), x...)
	case string:
		return append(head(3, uint64(len(x))), x...)
	case cborMap:
		out := head(5, uint64(len(x)/2))
		for _, item := range x {
			out = append(out, cbor(item)...)
		}
		return out
	}
	panic("cbor: unsupported type")
}

func (a *authenticator) coseKey() []byte {
	pub := a.key.PublicKey
	return cbor(cborMap{1, 2, 3, -7, -1, 1, -2, pub.X.FillBytes(make([]byte, 32)), -3, pub.Y.FillBytes(make([]byte, 32))})
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagBE = 0x08
	flagBS = 0x10
	flagAT = 0x40
)

func (a *authenticator) authData(rp string, attested bool) []byte {
	hash := sha256.Sum256([]byte(rp))
	flags := byte(flagUP | flagUV | flagBE | flagBS)
	if attested {
		flags |= flagAT
	}
	out := append(append([]byte{}, hash[:]...), flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	if attested {
		out = append(out, make([]byte, 16)...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		out = append(out, a.coseKey()...)
	}
	return out
}

func clientData(typ, challenge, origin string) []byte {
	raw, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return raw
}

// ceremony is a started registration or authentication as the server
// returned it.
type ceremony struct {
	ChallengeID string `json:"challengeId"`
	Options     struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		ExcludeCredentials []struct {
			ID string `json:"id"`
		} `json:"excludeCredentials"`
	} `json:"options"`
}

func ceremonyOf(t *testing.T, res *testutil.Response) ceremony {
	t.Helper()
	var c ceremony
	res.JSON(t, &c)
	if c.ChallengeID == "" || c.Options.Challenge == "" {
		t.Fatalf("no ceremony in %s", res.Body)
	}
	return c
}

// register answers registration options. postedID, when set, replaces the
// id and rawId the client posts (the credential id in the authenticator
// data stays the real one).
func (a *authenticator) register(c ceremony, postedID string) map[string]any {
	attObj := cbor(cborMap{"fmt", "none", "attStmt", cborMap{}, "authData", a.authData(c.Options.RP.ID, true)})
	id := a.id()
	if postedID != "" {
		id = postedID
	}
	return map[string]any{
		"challengeId": c.ChallengeID,
		"response": map[string]any{
			"id": id, "rawId": id, "type": "public-key", "clientExtensionResults": map[string]any{},
			"response": map[string]any{
				"clientDataJSON":    b64(clientData("webauthn.create", c.Options.Challenge, publicOrigin)),
				"attestationObject": b64(attObj),
				"transports":        []string{"internal", "hybrid"},
			},
		},
	}
}

// assert answers authentication options, moving the signature counter on.
func (a *authenticator) assert(t *testing.T, c ceremony) map[string]any {
	t.Helper()
	a.counter++
	authData := a.authData(c.Options.RPID, false)
	clientJSON := clientData("webauthn.get", c.Options.Challenge, publicOrigin)
	clientHash := sha256.Sum256(clientJSON)
	digest := sha256.Sum256(append(append([]byte{}, authData...), clientHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"challengeId": c.ChallengeID,
		"response": map[string]any{
			"id": a.id(), "rawId": a.id(), "type": "public-key", "clientExtensionResults": map[string]any{},
			"response": map[string]any{
				"clientDataJSON":    b64(clientJSON),
				"authenticatorData": b64(authData),
				"signature":         b64(sig),
				"userHandle":        b64([]byte("user")),
			},
		},
	}
}

// signUp runs a whole passkey sign-up in browser and returns the session.
func (f *fixture) signUp(browser *testutil.Client, a *authenticator, username string) sessionBody {
	f.t.Helper()
	opts := ceremonyOf(f.t, browser.Do("POST", "/api/v1/auth/passkey/sign-up/options",
		map[string]any{"username": username}).Expect(f.t, 200))
	res := browser.Do("POST", "/api/v1/auth/passkey/sign-up/verify", a.register(opts, "")).Expect(f.t, 200)
	return sessionOf(f.t, res)
}

// startSignIn starts a passkey sign-in.
func startSignIn(t *testing.T, c *testutil.Client) ceremony {
	t.Helper()
	return ceremonyOf(t, spectest.Check(t, c.Do("POST", "/api/v1/auth/passkey/sign-in/options", nil).Expect(t, 200), "startPasskeySignIn"))
}

// Fake OpenID provider.

const (
	idpClientID = "alloy-client"
	idpSecret   = "s3cret"
	idpCode     = "the-code"
)

var (
	idpKeyOnce sync.Once
	idpKey     *rsa.PrivateKey
)

type fakeIdP struct {
	t   *testing.T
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
	idp := &fakeIdP{t: t, claims: map[string]any{}}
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
func (idp *fakeIdP) authorized(t *testing.T, rawURL string) string {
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
	f.settings.set(func(s *fakeSettings) {
		s.oidcEnabled = true
		s.secret = idpSecret
		s.oidc.Enabled = true
		s.oidc.ClientID = idpClientID
		s.oidc.IssuerURL = idp.srv.URL
		s.oidc.PKCE = true
	})
}

// oauthStart starts an OIDC flow at path from browser and returns the state
// after the provider "authorized" it.
func (f *fixture) oauthStart(idp *fakeIdP, browser *testutil.Client, op, path string, body any) string {
	f.t.Helper()
	res := spectest.Check(f.t, browser.Do("POST", path, body).Expect(f.t, 200), op)
	expectCookie(f.t, res, auth.OAuthStateCookie, oidc.CallbackPath, 600, true)
	var out struct {
		URL string `json:"url"`
	}
	res.JSON(f.t, &out)
	return idp.authorized(f.t, out.URL)
}

// callback sends browser back from the provider and returns the redirect
// target.
func callback(t *testing.T, browser *testutil.Client, query url.Values) (*testutil.Response, *url.URL) {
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
	f.t.Helper()
	return spectest.Check(f.t, c.Do(method, path, body), op)
}
