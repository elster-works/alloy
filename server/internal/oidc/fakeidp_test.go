package oidc

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testClientID = "funkbild-client"
	testSecret   = "s3cret-value"
	testCode     = "the-code"
	testToken    = "access-token-1"
	testRedirect = "https://funkbild.example.com/api/v1/auth/oauth/callback/oidc"
)

var (
	rsaKeyOnce sync.Once
	rsaKey     *rsa.PrivateKey
	rsaKeyAlt  *rsa.PrivateKey
)

func testRSAKeys(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	rsaKeyOnce.Do(func() {
		var err error
		if rsaKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		if rsaKeyAlt, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return rsaKey, rsaKeyAlt
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signJWT signs a compact JWS. key is *rsa.PrivateKey, *ecdsa.PrivateKey,
// ed25519.PrivateKey, []byte (HS*) or nil (alg none).
func signJWT(t *testing.T, header, claims map[string]any, key any) string {
	t.Helper()
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := b64(h) + "." + b64(c)
	alg, _ := header["alg"].(string)
	var sig []byte
	var err error
	hashFor := func() crypto.Hash { return jwsHashes[alg[len(alg)-3:]] }
	digest := func() []byte {
		hh := hashFor().New()
		hh.Write([]byte(input))
		return hh.Sum(nil)
	}
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if strings.HasPrefix(alg, "PS") {
			sig, err = rsa.SignPSS(rand.Reader, k, hashFor(), digest(), &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		} else {
			sig, err = rsa.SignPKCS1v15(rand.Reader, k, hashFor(), digest())
		}
	case *ecdsa.PrivateKey:
		var r, s *big.Int
		r, s, err = ecdsa.Sign(rand.Reader, k, digest())
		size := (k.Curve.Params().BitSize + 7) / 8
		sig = make([]byte, 2*size)
		r.FillBytes(sig[:size])
		s.FillBytes(sig[size:])
	case ed25519.PrivateKey:
		sig = ed25519.Sign(k, []byte(input))
	case []byte:
		mac := hmac.New(hashFor().New, k)
		mac.Write([]byte(input))
		sig = mac.Sum(nil)
	case nil:
	}
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64(sig)
}

func rsaJWK(kid string, k *rsa.PublicKey) map[string]any {
	return map[string]any{"kty": "RSA", "kid": kid, "use": "sig", "n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}
}

func ecJWK(kid string, k *ecdsa.PublicKey) map[string]any {
	raw, _ := k.Bytes()
	size := (len(raw) - 1) / 2
	crv := map[int]string{256: "P-256", 384: "P-384", 521: "P-521"}[k.Curve.Params().BitSize]
	return map[string]any{"kty": "EC", "kid": kid, "crv": crv, "x": b64(raw[1 : 1+size]), "y": b64(raw[1+size:])}
}

func okpJWK(kid string, k ed25519.PublicKey) map[string]any {
	return map[string]any{"kty": "OKP", "kid": kid, "crv": "Ed25519", "x": b64(k)}
}

// idpConfig is what a test can change about the fake provider.
type idpConfig struct {
	// discovery document overrides (nil value deletes the field)
	discovery map[string]any
	// raw discovery body and status, when set
	discoveryStatus int
	discoveryBody   []byte
	discoveryDelay  time.Duration

	keys []map[string]any

	authMethod TokenAuthMethod // what the token endpoint demands
	verifier   string          // expected code_verifier, "" = none expected
	tokenDelay time.Duration
	// token response overrides; tokenBody replaces it entirely
	token       map[string]any
	tokenStatus int
	tokenBody   []byte
	tokenHeader map[string]string

	idHeader  map[string]any
	idClaims  map[string]any // merged over the defaults; nil value deletes
	idKey     any            // signing key, default the RSA key
	noIDToken bool

	userInfo       map[string]any
	userInfoStatus int
	userInfoJWT    bool
}

type fakeIdP struct {
	t   *testing.T
	srv *httptest.Server

	mu  sync.Mutex
	cfg idpConfig

	discoveryHits atomic.Int32
	jwksHits      atomic.Int32
	userInfoHits  atomic.Int32
	lastAuthz     atomic.Value // string: Authorization header at userinfo
}

func newIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, _ := testRSAKeys(t)
	idp := &fakeIdP{t: t}
	idp.cfg = idpConfig{
		authMethod: ClientSecretPost,
		keys:       []map[string]any{rsaJWK("k1", &key.PublicKey)},
		idHeader:   map[string]any{"alg": "RS256", "kid": "k1"},
		idKey:      key,
		userInfo:   map[string]any{"sub": "user-1", "nonce": "nonce-1", "preferred_username": "  alice  "},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", idp.discovery)
	mux.HandleFunc("/jwks", idp.jwks)
	mux.HandleFunc("/token", idp.token)
	mux.HandleFunc("/userinfo", idp.userinfo)
	idp.srv = httptest.NewServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

func (idp *fakeIdP) configure(edit func(c *idpConfig)) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	edit(&idp.cfg)
}

func (idp *fakeIdP) config() idpConfig {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return idp.cfg
}

func (idp *fakeIdP) issuer() string { return idp.srv.URL }

func (idp *fakeIdP) settings() Settings {
	return Settings{
		ClientID:        testClientID,
		ClientSecret:    testSecret,
		IssuerURL:       idp.issuer(),
		Scopes:          []string{"openid", "profile"},
		PKCE:            true,
		TokenAuthMethod: ClientSecretPost,
		FetchUserInfo:   true,
		AuthParams:      map[string]string{"prompt": "login"},
		RedirectURI:     testRedirect,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func sleepOrDone(r *http.Request, d time.Duration) {
	if d == 0 {
		return
	}
	select {
	case <-time.After(d):
	case <-r.Context().Done():
	}
}

// A nil override removes the field so tests can model incomplete responses.
func applyOverrides(fields, overrides map[string]any) {
	for k, v := range overrides {
		if v == nil {
			delete(fields, k)
		} else {
			fields[k] = v
		}
	}
}

func (idp *fakeIdP) discovery(w http.ResponseWriter, r *http.Request) {
	idp.discoveryHits.Add(1)
	cfg := idp.config()
	sleepOrDone(r, cfg.discoveryDelay)
	if cfg.discoveryBody != nil || cfg.discoveryStatus != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(max(cfg.discoveryStatus, 200))
		w.Write(cfg.discoveryBody) //nolint:errcheck
		return
	}
	base := idp.issuer()
	doc := map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/authorize?tenant=t1",
		"token_endpoint":                        base + "/token",
		"userinfo_endpoint":                     base + "/userinfo",
		"jwks_uri":                              base + "/jwks",
		"id_token_signing_alg_values_supported": []string{"RS256", "PS256", "ES256", "EdDSA", "HS256"},
	}
	applyOverrides(doc, cfg.discovery)
	writeJSON(w, 200, doc)
}

func (idp *fakeIdP) jwks(w http.ResponseWriter, _ *http.Request) {
	idp.jwksHits.Add(1)
	writeJSON(w, 200, map[string]any{"keys": idp.config().keys})
}

func (idp *fakeIdP) idToken(cfg idpConfig) string {
	now := time.Now().Unix()
	claims := map[string]any{
		"iss": idp.issuer(),
		"aud": testClientID,
		"sub": "user-1", "nonce": "nonce-1",
		"exp":             now + 300,
		"iat":             now,
		"picture":         "HTTPS://CDN.Example.com:443/a.png",
		"funkbild_groups": []any{"user", "Admin"},
		"funkbild_quota":  "2.5",
	}
	applyOverrides(claims, cfg.idClaims)
	return signJWT(idp.t, cfg.idHeader, claims, cfg.idKey)
}

func (idp *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	cfg := idp.config()
	sleepOrDone(r, cfg.tokenDelay)
	if err := r.ParseForm(); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid_request"})
		return
	}
	f := r.PostForm
	authOK := false
	switch cfg.authMethod {
	case ClientSecretPost:
		authOK = r.Header.Get("Authorization") == "" && f.Get("client_id") == testClientID && f.Get("client_secret") == testSecret
	case ClientSecretBasic:
		// RFC 6749 2.3.1: both halves are form-urlencoded before base64.
		user, pass, ok := r.BasicAuth()
		user, _ = url.QueryUnescape(user)
		pass, _ = url.QueryUnescape(pass)
		authOK = ok && user == testClientID && pass == testSecret && !f.Has("client_secret")
	}
	if !authOK {
		writeJSON(w, 401, map[string]any{"error": "invalid_client", "error_description": "client authentication failed"})
		return
	}
	if f.Get("grant_type") != "authorization_code" || f.Get("code") != testCode || f.Get("redirect_uri") != testRedirect || f.Get("code_verifier") != cfg.verifier {
		writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
		return
	}
	for k, v := range cfg.tokenHeader {
		w.Header().Set(k, v)
	}
	if cfg.tokenBody != nil || cfg.tokenStatus != 0 {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(max(cfg.tokenStatus, 200))
		w.Write(cfg.tokenBody) //nolint:errcheck
		return
	}
	body := map[string]any{"access_token": testToken, "token_type": "Bearer", "expires_in": 3600}
	if !cfg.noIDToken {
		body["id_token"] = idp.idToken(cfg)
	}
	applyOverrides(body, cfg.token)
	writeJSON(w, 200, body)
}

func (idp *fakeIdP) userinfo(w http.ResponseWriter, r *http.Request) {
	idp.userInfoHits.Add(1)
	idp.lastAuthz.Store(r.Header.Get("Authorization"))
	cfg := idp.config()
	if cfg.userInfoStatus != 0 {
		writeJSON(w, cfg.userInfoStatus, map[string]any{"error": "server_error"})
		return
	}
	if cfg.userInfoJWT {
		w.Header().Set("Content-Type", "application/jwt")
		w.Write([]byte(signJWT(idp.t, cfg.idHeader, cfg.userInfo, cfg.idKey))) //nolint:errcheck
		return
	}
	writeJSON(w, 200, cfg.userInfo)
}

func newECKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
