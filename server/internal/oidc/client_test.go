package oidc

import (
	"context"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// startFlow builds the authorization URL and returns the callback the
// provider would send back.
func startFlow(t *testing.T, c *Client, nonce string) (Callback, *url.URL) {
	t.Helper()
	verifier := ""
	if c.s.PKCE {
		verifier = RandomValue()
	}
	state := RandomValue()
	raw, err := c.AuthorizationURL(context.Background(), AuthRequest{State: state, CodeVerifier: verifier, Nonce: nonce})
	if err != nil {
		t.Fatalf("AuthorizationURL: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"code": {testCode}, "state": {state}}
	return Callback{Query: q, State: state, CodeVerifier: verifier, Nonce: nonce}, u
}

func TestExchangeHappyPath(t *testing.T) {
	for _, method := range []TokenAuthMethod{ClientSecretPost, ClientSecretBasic} {
		t.Run(string(method), func(t *testing.T) {
			idp := newIdP(t)
			s := idp.settings()
			s.TokenAuthMethod = method
			c := New(s, nil)
			cb, authURL := startFlow(t, c, "nonce-1")
			idp.configure(func(cfg *idpConfig) { cfg.authMethod = method; cfg.verifier = cb.CodeVerifier })

			q := authURL.Query()
			want := map[string]string{
				"tenant":                "t1",
				"prompt":                "login",
				"client_id":             testClientID,
				"response_type":         "code",
				"redirect_uri":          testRedirect,
				"scope":                 "openid profile",
				"state":                 cb.State,
				"code_challenge":        CodeChallenge(cb.CodeVerifier),
				"code_challenge_method": "S256",
			}
			for k, v := range want {
				if got := q.Get(k); got != v {
					t.Errorf("auth param %s = %q, want %q", k, got, v)
				}
			}
			if q.Get("nonce") != "nonce-1" {
				t.Error("missing nonce")
			}
			if authURL.Path != "/authorize" {
				t.Errorf("auth path %q", authURL.Path)
			}

			p, err := c.Exchange(context.Background(), cb)
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			quota := int64(2.5 * (1 << 30))
			if p.ProviderAccountID != "user-1" || p.UsernameHint != "alice" || p.AvatarURL != "https://cdn.example.com/a.png" ||
				p.Role != RoleAdmin || p.StorageQuotaBytes == nil || *p.StorageQuotaBytes != quota {
				t.Errorf("profile = %+v (quota %v)", p, p.StorageQuotaBytes)
			}
			if got := idp.lastAuthz.Load(); got != "Bearer "+testToken {
				t.Errorf("userinfo Authorization = %v", got)
			}
		})
	}
}

func TestExchangeSignatureAlgorithms(t *testing.T) {
	_, alt := testRSAKeys(t)
	ec := newECKey(t, elliptic.P256())
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	cases := []struct {
		name string
		alg  string
		key  any
		jwk  map[string]any
	}{
		{"PS256", "PS256", alt, rsaJWK("k2", &alt.PublicKey)},
		{"ES256", "ES256", ec, ecJWK("k2", &ec.PublicKey)},
		{"EdDSA", "EdDSA", edPriv, okpJWK("k2", edPub)},
		{"HS256 with the client secret", "HS256", []byte(testSecret), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := newIdP(t)
			c := New(idp.settings(), nil)
			cb, _ := startFlow(t, c, "nonce-1")
			idp.configure(func(cfg *idpConfig) {
				cfg.verifier = cb.CodeVerifier
				cfg.idHeader = map[string]any{"alg": tc.alg, "kid": "k2"}
				cfg.idKey = tc.key
				if tc.jwk != nil {
					cfg.keys = append(cfg.keys, tc.jwk)
				}
			})
			if _, err := c.Exchange(context.Background(), cb); err != nil {
				t.Fatalf("Exchange: %v", err)
			}
		})
	}
}

func TestExchangeWithNonce(t *testing.T) {
	idp := newIdP(t)
	c := New(idp.settings(), nil)
	cb, authURL := startFlow(t, c, "nonce-1")
	if authURL.Query().Get("nonce") != "nonce-1" {
		t.Fatalf("nonce param missing")
	}
	idp.configure(func(cfg *idpConfig) {
		cfg.verifier = cb.CodeVerifier
		cfg.idClaims = map[string]any{"nonce": "nonce-1"}
	})
	if _, err := c.Exchange(context.Background(), cb); err != nil {
		t.Fatalf("Exchange: %v", err)
	}
}

func expectError(t *testing.T, err error, stage Stage, message string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error = %v, want *Error", err)
	}
	if e.Stage != stage || e.Message != message {
		t.Fatalf("error = stage %s message %q (%v), want stage %s message %q", e.Stage, e.Message, err, stage, message)
	}
	if PublicMessage(err) != message {
		t.Fatalf("PublicMessage = %q", PublicMessage(err))
	}
}

func TestExchangeRejections(t *testing.T) {
	_, alt := testRSAKeys(t)
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	cases := []struct {
		name    string
		setup   func(cfg *idpConfig)
		edit    func(c *Client, cb *Callback)
		stage   Stage
		message string
	}{
		{
			name:  "bad signature",
			setup: func(cfg *idpConfig) { cfg.idKey = alt },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name:  "unknown kid",
			setup: func(cfg *idpConfig) { cfg.idHeader = map[string]any{"alg": "RS256", "kid": "nope"} },
			stage: StageIDToken, message: msgNoKeys,
		},
		{
			name: "two keys without kid",
			setup: func(cfg *idpConfig) {
				cfg.idHeader = map[string]any{"alg": "RS256"}
				cfg.keys = append(cfg.keys, rsaJWK("k9", &alt.PublicKey))
			},
			stage: StageIDToken, message: msgManyKeys,
		},
		{
			name: "RSA key under 2048 bits",
			setup: func(cfg *idpConfig) {
				cfg.idHeader = map[string]any{"alg": "RS256", "kid": "weak"}
				cfg.idKey = weak
				cfg.keys = []map[string]any{rsaJWK("weak", &weak.PublicKey)}
			},
			stage: StageIDToken, message: msgUnsupported,
		},
		{
			name:  "HS256 with the wrong secret",
			setup: func(cfg *idpConfig) { cfg.idHeader = map[string]any{"alg": "HS256"}; cfg.idKey = []byte("other") },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name:  "alg not advertised",
			setup: func(cfg *idpConfig) { cfg.idHeader = map[string]any{"alg": "RS512", "kid": "k1"} },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name: "alg none even when advertised",
			setup: func(cfg *idpConfig) {
				cfg.discovery = map[string]any{"id_token_signing_alg_values_supported": []string{"none"}}
				cfg.idHeader = map[string]any{"alg": "none"}
				cfg.idKey = nil
			},
			stage: StageIDToken, message: msgUnsupported,
		},
		{
			name: "only RS256 without advertised algs",
			setup: func(cfg *idpConfig) {
				cfg.discovery = map[string]any{"id_token_signing_alg_values_supported": nil}
				cfg.idHeader = map[string]any{"alg": "HS256"}
				cfg.idKey = []byte(testSecret)
			},
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name: "crit header",
			setup: func(cfg *idpConfig) {
				cfg.idHeader = map[string]any{"alg": "RS256", "kid": "k1", "crit": []string{"x"}}
			},
			stage: StageIDToken, message: msgUnsupported,
		},
		{
			name:  "wrong issuer",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"iss": "https://evil.example.com"} },
			stage: StageIDToken, message: msgClaim,
		},
		{
			name:  "wrong audience",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"aud": "someone-else"} },
			stage: StageIDToken, message: msgClaim,
		},
		{
			name:  "extra audience without azp",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"aud": []any{testClientID, "other"}} },
			stage: StageIDToken, message: msgClaim,
		},
		{
			name: "extra audience with foreign azp",
			setup: func(cfg *idpConfig) {
				cfg.idClaims = map[string]any{"aud": []any{testClientID, "other"}, "azp": "other"}
			},
			stage: StageIDToken, message: msgClaim,
		},
		{
			name:  "expired",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"exp": now - 31} },
			stage: StageIDToken, message: msgTimestamp,
		},
		{
			name:  "not yet valid",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"nbf": now + 120} },
			stage: StageIDToken, message: msgTimestamp,
		},
		{
			name:  "missing iat",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"iat": nil} },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name:  "wrong nonce",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"nonce": "other"} },
			edit:  func(_ *Client, cb *Callback) { cb.Nonce = "expected" },
			stage: StageIDToken, message: msgClaim,
		},
		{
			name:  "missing nonce",
			setup: func(cfg *idpConfig) { cfg.idClaims = map[string]any{"nonce": nil} },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name:  "no ID token when a nonce was sent",
			setup: func(cfg *idpConfig) { cfg.noIDToken = true },
			edit:  func(_ *Client, cb *Callback) { cb.Nonce = "expected" },
			stage: StageToken, message: msgInvalid,
		},
		{
			name:  "malformed JWT",
			setup: func(cfg *idpConfig) { cfg.token = map[string]any{"id_token": "a.b"} },
			stage: StageIDToken, message: msgInvalid,
		},
		{
			name: "token endpoint error body",
			setup: func(cfg *idpConfig) {
				cfg.tokenStatus = 400
				cfg.tokenBody = []byte(`{"error":"invalid_grant","error_description":"code reused"}`)
			},
			stage: StageToken, message: "OAuth provider rejected the request (400): invalid_grant: code reused",
		},
		{
			name:  "client authentication method mismatch",
			setup: func(cfg *idpConfig) { cfg.authMethod = ClientSecretBasic },
			stage: StageToken, message: "OAuth provider rejected the request (401): invalid_client: client authentication failed",
		},
		{
			name: "challenge on token error",
			setup: func(cfg *idpConfig) {
				cfg.tokenStatus = 401
				cfg.tokenBody = []byte(`{"error":"invalid_client"}`)
				cfg.tokenHeader = map[string]string{"WWW-Authenticate": `Basic realm="idp"`}
			},
			stage: StageToken, message: GenericMessage,
		},
		{
			name: "token error that is not JSON",
			setup: func(cfg *idpConfig) {
				cfg.tokenStatus = 400
				cfg.tokenBody = []byte("nope")
				cfg.tokenHeader = map[string]string{"Content-Type": "text/plain"}
			},
			stage: StageToken, message: msgContentType,
		},
		{
			name:  "token server error",
			setup: func(cfg *idpConfig) { cfg.tokenStatus = 502; cfg.tokenBody = []byte("{}") },
			stage: StageToken, message: msgStatus,
		},
		{
			name:  "token body not JSON",
			setup: func(cfg *idpConfig) { cfg.tokenBody = []byte("{oops") },
			stage: StageToken, message: msgParse,
		},
		{
			name:  "no access token",
			setup: func(cfg *idpConfig) { cfg.token = map[string]any{"access_token": nil} },
			stage: StageToken, message: msgInvalid,
		},
		{
			name:  "unsupported token type",
			setup: func(cfg *idpConfig) { cfg.token = map[string]any{"token_type": "mac"} },
			stage: StageToken, message: msgUnsupported,
		},
		{
			name:  "negative expires_in",
			setup: func(cfg *idpConfig) { cfg.token = map[string]any{"expires_in": "-5"} },
			stage: StageToken, message: msgInvalid,
		},
		{
			name: "oversized token response",
			setup: func(cfg *idpConfig) {
				cfg.tokenBody = []byte(`{"access_token":"` + strings.Repeat("a", maxResponseBytes) + `"}`)
			},
			stage: StageToken, message: msgTooLarge,
		},
		{
			name:  "slow token endpoint",
			setup: func(cfg *idpConfig) { cfg.tokenDelay = 2 * time.Second },
			edit:  func(c *Client, _ *Callback) { c.timeout = 100 * time.Millisecond },
			stage: StageToken, message: msgTimeout,
		},
		{
			name:  "malformed access token",
			setup: func(cfg *idpConfig) { cfg.token = map[string]any{"access_token": "has space"} },
			stage: StageUserInfo, message: msgMalformedToken,
		},
		{
			name:  "userinfo subject mismatch",
			setup: func(cfg *idpConfig) { cfg.userInfo = map[string]any{"sub": "user-2"} },
			stage: StageUserInfo, message: msgAttribute,
		},
		{
			name:  "userinfo without subject",
			setup: func(cfg *idpConfig) { cfg.userInfo = map[string]any{"name": "x"} },
			stage: StageUserInfo, message: msgInvalid,
		},
		{
			name:  "userinfo failure",
			setup: func(cfg *idpConfig) { cfg.userInfoStatus = 500 },
			stage: StageUserInfo, message: msgStatus,
		},
		{
			name:  "userinfo JWT without advertised algs",
			setup: func(cfg *idpConfig) { cfg.userInfoJWT = true },
			stage: StageUserInfo, message: msgNoAlgConfig,
		},
		{
			name:  "token endpoint not http",
			setup: func(cfg *idpConfig) { cfg.discovery = map[string]any{"token_endpoint": "ftp://idp.example.com/token"} },
			stage: StageToken, message: msgHTTPOnly,
		},
		{
			name:  "no token endpoint",
			setup: func(cfg *idpConfig) { cfg.discovery = map[string]any{"token_endpoint": nil} },
			stage: StageToken, message: `authorization server metadata does not contain a valid "as.token_endpoint"`,
		},
		{
			name:  "custom uid claim missing",
			edit:  func(c *Client, _ *Callback) { c.s.UIDClaim = "oid" },
			stage: StageProfile, message: msgMissingSubject,
		},
		{
			name: "provider error in callback",
			edit: func(_ *Client, cb *Callback) {
				cb.Query = url.Values{"state": {cb.State}, "error": {"access_denied"}, "error_description": {"user said no"}}
			},
			stage: StageAuthorization, message: "OAuth provider rejected the sign-in: access_denied: user said no",
		},
		{
			name:  "callback state mismatch",
			edit:  func(_ *Client, cb *Callback) { cb.Query.Set("state", "forged") },
			stage: StageCallback, message: msgInvalid,
		},
		{
			name:  "callback iss mismatch",
			edit:  func(_ *Client, cb *Callback) { cb.Query.Set("iss", "https://evil.example.com") },
			stage: StageCallback, message: msgInvalid,
		},
		{
			name: "callback iss required",
			setup: func(cfg *idpConfig) {
				cfg.discovery = map[string]any{"authorization_response_iss_parameter_supported": true}
			},
			stage: StageCallback, message: msgInvalid,
		},
		{
			name:  "callback without code",
			edit:  func(_ *Client, cb *Callback) { cb.Query.Del("code") },
			stage: StageCallback, message: msgInvalid,
		},
		{
			name:  "callback with duplicate code",
			edit:  func(_ *Client, cb *Callback) { cb.Query.Add("code", "again") },
			stage: StageCallback, message: msgInvalid,
		},
		{
			name:  "callback with implicit token",
			edit:  func(_ *Client, cb *Callback) { cb.Query.Set("id_token", "x") },
			stage: StageCallback, message: msgUnsupported,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := newIdP(t)
			c := New(idp.settings(), nil)
			cb, _ := startFlow(t, c, "nonce-1")
			idp.configure(func(cfg *idpConfig) {
				cfg.verifier = cb.CodeVerifier
				if tc.setup != nil {
					tc.setup(cfg)
				}
			})
			// Discovery happened in startFlow; drop it so setup changes to
			// the document apply.
			c.p = &providerState{}
			if tc.edit != nil {
				tc.edit(c, &cb)
			}
			_, err := c.Exchange(context.Background(), cb)
			expectError(t, err, tc.stage, tc.message)
		})
	}
}

func TestUserInfoJWT(t *testing.T) {
	idp := newIdP(t)
	idp.configure(func(cfg *idpConfig) {
		cfg.discovery = map[string]any{"userinfo_signing_alg_values_supported": []string{"RS256"}}
		cfg.userInfoJWT = true
		cfg.userInfo = map[string]any{"sub": "user-1", "aud": testClientID, "iss": idp.issuer(), "preferred_username": "jwt-user"}
	})
	c := New(idp.settings(), nil)
	cb, _ := startFlow(t, c, "nonce-1")
	idp.configure(func(cfg *idpConfig) { cfg.verifier = cb.CodeVerifier })
	p, err := c.Exchange(context.Background(), cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if p.UsernameHint != "jwt-user" {
		t.Fatalf("username = %q", p.UsernameHint)
	}
}

func TestJWKSRefetchOnRotation(t *testing.T) {
	_, alt := testRSAKeys(t)
	idp := newIdP(t)
	c := New(idp.settings(), nil)
	clock := time.Now()
	c.now = func() time.Time { return clock }
	cb, _ := startFlow(t, c, "nonce-1")
	idp.configure(func(cfg *idpConfig) { cfg.verifier = cb.CodeVerifier })
	if _, err := c.Exchange(context.Background(), cb); err != nil {
		t.Fatal(err)
	}
	// The provider rotates to a new key. Within a minute the cached set is
	// trusted; after it, an unknown kid refetches.
	idp.configure(func(cfg *idpConfig) {
		cfg.keys = []map[string]any{rsaJWK("k2", &alt.PublicKey)}
		cfg.idHeader = map[string]any{"alg": "RS256", "kid": "k2"}
		cfg.idKey = alt
	})
	_, err := c.Exchange(context.Background(), cb)
	expectError(t, err, StageIDToken, msgNoKeys)
	clock = clock.Add(61 * time.Second)
	if _, err := c.Exchange(context.Background(), cb); err != nil {
		t.Fatalf("after rotation: %v", err)
	}
	if hits := idp.jwksHits.Load(); hits != 2 {
		t.Fatalf("jwks fetched %d times, want 2", hits)
	}
}

func TestDiscoveryRejections(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(idp *fakeIdP, cfg *idpConfig)
		edit    func(c *Client)
		stage   Stage
		message string
	}{
		{
			name: "issuer mismatch",
			setup: func(_ *fakeIdP, cfg *idpConfig) {
				cfg.discovery = map[string]any{"issuer": "https://other.example.com"}
			},
			stage: StageDiscovery, message: msgIssuerMismatch,
		},
		{
			name:  "no issuer",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discovery = map[string]any{"issuer": nil} },
			stage: StageDiscovery, message: msgInvalid,
		},
		{
			name:  "not found",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discoveryStatus = 404; cfg.discoveryBody = []byte("{}") },
			stage: StageDiscovery, message: msgStatus,
		},
		{
			name:  "not JSON",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discoveryBody = []byte("<html>") },
			stage: StageDiscovery, message: msgParse,
		},
		{
			name:  "not an object",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discoveryBody = []byte("[1]") },
			stage: StageDiscovery, message: msgInvalid,
		},
		{
			name: "oversized",
			setup: func(_ *fakeIdP, cfg *idpConfig) {
				cfg.discoveryBody = []byte(`{"issuer":"x","pad":"` + strings.Repeat("a", maxResponseBytes) + `"}`)
			},
			stage: StageDiscovery, message: msgTooLarge,
		},
		{
			name:  "slow",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discoveryDelay = 2 * time.Second },
			edit:  func(c *Client) { c.timeout = 100 * time.Millisecond },
			stage: StageDiscovery, message: msgTimeout,
		},
		{
			name:  "no authorization endpoint",
			setup: func(_ *fakeIdP, cfg *idpConfig) { cfg.discovery = map[string]any{"authorization_endpoint": nil} },
			stage: StageDiscovery, message: `authorization server metadata does not contain a valid "as.authorization_endpoint"`,
		},
		{
			name:  "no client secret",
			edit:  func(c *Client) { c.s.ClientSecret = "" },
			stage: StageConfig, message: GenericMessage,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := newIdP(t)
			if tc.setup != nil {
				idp.configure(func(cfg *idpConfig) { tc.setup(idp, cfg) })
			}
			c := New(idp.settings(), nil)
			if tc.edit != nil {
				tc.edit(c)
			}
			_, err := c.AuthorizationURL(context.Background(), AuthRequest{State: "s"})
			expectError(t, err, tc.stage, tc.message)
		})
	}
}

func TestDiscoveryURLForms(t *testing.T) {
	idp := newIdP(t)
	// A trailing slash normalises to the same issuer; a /.well-known/ URL is
	// fetched directly without the issuer comparison.
	for _, issuerURL := range []string{idp.issuer() + "/", idp.issuer() + "/.well-known/openid-configuration"} {
		s := idp.settings()
		s.IssuerURL = issuerURL
		if _, err := New(s, nil).AuthorizationURL(context.Background(), AuthRequest{State: "s"}); err != nil {
			t.Errorf("issuer %q: %v", issuerURL, err)
		}
	}
	idp.configure(func(cfg *idpConfig) { cfg.discovery = map[string]any{"issuer": "https://elsewhere.example.com"} })
	s := idp.settings()
	s.IssuerURL = idp.issuer() + "/.well-known/openid-configuration"
	if _, err := New(s, nil).AuthorizationURL(context.Background(), AuthRequest{State: "s"}); err != nil {
		t.Errorf("direct discovery URL compared the issuer: %v", err)
	}
}

func TestDiscoveryCache(t *testing.T) {
	idp := newIdP(t)
	var cache Cache
	ctx := context.Background()

	idp.configure(func(cfg *idpConfig) { cfg.discoveryStatus = 500; cfg.discoveryBody = []byte("{}") })
	_, err := cache.Client(idp.settings(), nil).AuthorizationURL(ctx, AuthRequest{State: "s"})
	expectError(t, err, StageDiscovery, msgStatus)

	// A failed discovery is not cached.
	idp.configure(func(cfg *idpConfig) { cfg.discoveryStatus = 0; cfg.discoveryBody = nil })
	for range 3 {
		if _, err := cache.Client(idp.settings(), nil).AuthorizationURL(ctx, AuthRequest{State: "s"}); err != nil {
			t.Fatal(err)
		}
	}
	if hits := idp.discoveryHits.Load(); hits != 2 {
		t.Fatalf("discovery hits = %d, want 2", hits)
	}
	// Settings read per request do not rediscover; provider settings do.
	s := idp.settings()
	s.Scopes = []string{"openid"}
	cache.Client(s, nil).AuthorizationURL(ctx, AuthRequest{State: "s"}) //nolint:errcheck
	if hits := idp.discoveryHits.Load(); hits != 2 {
		t.Fatalf("scope change rediscovered (hits %d)", hits)
	}
	s.ClientSecret = "rotated"
	cache.Client(s, nil).AuthorizationURL(ctx, AuthRequest{State: "s"}) //nolint:errcheck
	if hits := idp.discoveryHits.Load(); hits != 3 {
		t.Fatalf("secret change did not rediscover (hits %d)", hits)
	}
	cache.Reset()
	cache.Client(s, nil).AuthorizationURL(ctx, AuthRequest{State: "s"}) //nolint:errcheck
	if hits := idp.discoveryHits.Load(); hits != 4 {
		t.Fatalf("Reset did not rediscover (hits %d)", hits)
	}
}

func TestConcurrentDiscoveryIsShared(t *testing.T) {
	idp := newIdP(t)
	idp.configure(func(cfg *idpConfig) { cfg.discoveryDelay = 100 * time.Millisecond })
	c := New(idp.settings(), nil)
	errs := make(chan error, 8)
	for range 8 {
		go func() {
			_, err := c.AuthorizationURL(context.Background(), AuthRequest{State: "s"})
			errs <- err
		}()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if hits := idp.discoveryHits.Load(); hits != 1 {
		t.Fatalf("discovery hits = %d, want 1", hits)
	}
}

func TestExplicitEndpoints(t *testing.T) {
	idp := newIdP(t)
	s := idp.settings()
	s.IssuerURL = ""
	s.AuthorizationURL = idp.issuer() + "/authorize"
	s.TokenURL = idp.issuer() + "/token"
	s.UserInfoURL = idp.issuer() + "/userinfo"
	s.PKCE = false
	c := New(s, nil)
	cb, authURL := startFlow(t, c, "nonce-1")
	if authURL.Query().Has("code_challenge") {
		t.Fatal("code_challenge sent with PKCE off")
	}
	// Without discovery the issuer is the authorization endpoint's origin
	// and there is no key set: the ID token's claims are checked, its
	// signature is trusted to TLS.
	_, other := testRSAKeys(t)
	idp.configure(func(cfg *idpConfig) { cfg.idKey = other })
	p, err := c.Exchange(context.Background(), cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if p.ProviderAccountID != "user-1" {
		t.Fatalf("profile = %+v", p)
	}

	s.TokenURL = ""
	_, err = New(s, nil).AuthorizationURL(context.Background(), AuthRequest{State: "s"})
	expectError(t, err, StageConfig, msgEndpointsIncomplete)
}

// New builds a Client with its own discovery state.
func New(s Settings, hc *http.Client) *Client { return newClient(s, hc, &providerState{}) }
