package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	_ "crypto/sha256" // register the JWS hashes
	_ "crypto/sha512"
	"encoding/base64"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// clockTolerance is the leeway for exp and nbf (openid-client's default).
const clockTolerance = 30

type jwt struct {
	header       map[string]any
	claims       map[string]any
	signingInput string
	signature    string
}

func b64urlDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// parseJWT splits and decodes a compact JWS and checks its alg, crit and
// time claims, as oauth4webapi's validateJwt. It does not verify the
// signature.
func parseJWT(stage Stage, raw string, checkAlg func(alg any) error, now int64) (*jwt, error) {
	parts := strings.Split(raw, ".")
	if len(parts) == 5 {
		return nil, failf(stage, msgUnsupported, "JWE decryption is not configured")
	}
	if len(parts) != 3 {
		return nil, failf(stage, msgInvalid, "invalid JWT")
	}
	var header any
	if data, err := b64urlDecode(parts[0]); err != nil {
		return nil, fail(stage, msgParse, err)
	} else if err := decodeJSON(data, &header); err != nil {
		return nil, fail(stage, msgParse, err)
	}
	h, ok := header.(map[string]any)
	if !ok {
		return nil, failf(stage, msgInvalid, "JWT header must be a top level object")
	}
	if err := checkAlg(h["alg"]); err != nil {
		return nil, err
	}
	if _, ok := h["crit"]; ok {
		return nil, failf(stage, msgUnsupported, `no JWT "crit" header parameter extensions are supported`)
	}
	var payload any
	if data, err := b64urlDecode(parts[1]); err != nil {
		return nil, fail(stage, msgParse, err)
	} else if err := decodeJSON(data, &payload); err != nil {
		return nil, fail(stage, msgParse, err)
	}
	claims, ok := payload.(map[string]any)
	if !ok {
		return nil, failf(stage, msgInvalid, "JWT payload must be a top level object")
	}
	if v, ok := claims["exp"]; ok {
		exp, isNum := v.(float64)
		if !isNum {
			return nil, failf(stage, msgInvalid, `unexpected JWT "exp" claim type`)
		}
		if exp <= float64(now-clockTolerance) {
			return nil, failf(stage, msgTimestamp, "JWT expired at %v, now %d", exp, now)
		}
	}
	if v, ok := claims["iat"]; ok {
		if _, isNum := v.(float64); !isNum {
			return nil, failf(stage, msgInvalid, `unexpected JWT "iat" claim type`)
		}
	}
	if v, ok := claims["iss"]; ok {
		if _, isStr := v.(string); !isStr {
			return nil, failf(stage, msgInvalid, `unexpected JWT "iss" claim type`)
		}
	}
	if v, ok := claims["nbf"]; ok {
		nbf, isNum := v.(float64)
		if !isNum {
			return nil, failf(stage, msgInvalid, `unexpected JWT "nbf" claim type`)
		}
		if nbf > float64(now+clockTolerance) {
			return nil, failf(stage, msgTimestamp, "JWT not valid before %v, now %d", nbf, now)
		}
	}
	if v, ok := claims["aud"]; ok {
		switch v.(type) {
		case string, []any:
		default:
			return nil, failf(stage, msgInvalid, `unexpected JWT "aud" claim type`)
		}
	}
	return &jwt{header: h, claims: claims, signingInput: parts[0] + "." + parts[1], signature: parts[2]}, nil
}

// algChecker accepts the algs the provider advertises in metadata field
// name, or only fallback when it advertises none. Without either, every alg
// is refused.
func algChecker(stage Stage, meta *metadata, name, fallback string) func(any) error {
	return func(alg any) error {
		if advertised, ok := meta.raw[name].([]any); ok {
			for _, a := range advertised {
				if a == alg {
					return nil
				}
			}
			return failf(stage, msgInvalid, "JWT alg %v is not in %s", alg, name)
		}
		if fallback == "" {
			return failf(stage, msgNoAlgConfig, "provider metadata has no %s", name)
		}
		if alg != fallback {
			return failf(stage, msgInvalid, "JWT alg %v is not %s", alg, fallback)
		}
		return nil
	}
}

// validateIDToken checks an ID token as oauth4webapi's
// processAuthorizationCodeResponse did, then verifies its signature. The iss
// and sub claims it returns are non-empty strings.
func (c *Client) validateIDToken(ctx context.Context, meta *metadata, raw, nonce string) (map[string]any, error) {
	const stage = StageIDToken
	t, err := parseJWT(stage, raw, algChecker(stage, meta, "id_token_signing_alg_values_supported", "RS256"), c.now().Unix())
	if err != nil {
		return nil, err
	}
	claims := t.claims
	required := []string{"aud", "exp", "iat", "iss", "sub", "nonce"}
	for _, name := range required {
		if _, ok := claims[name]; !ok {
			return nil, failf(stage, msgInvalid, "ID token %q claim missing", name)
		}
	}
	if err := c.checkIssuer(stage, meta, claims); err != nil {
		return nil, err
	}
	if err := c.checkAudience(stage, claims); err != nil {
		return nil, err
	}
	if sub, ok := claims["sub"].(string); !ok || sub == "" {
		return nil, failf(stage, msgInvalid, `ID token "sub" claim is not a non-empty string`)
	}
	// Several audiences are only acceptable when this client is the
	// authorized party.
	if aud, ok := claims["aud"].([]any); ok && len(aud) != 1 {
		azp, present := claims["azp"]
		if !present {
			return nil, failf(stage, msgClaim, "ID token has additional audiences and no azp")
		}
		if azp != c.s.ClientID {
			return nil, failf(stage, msgClaim, "ID token azp %v is not this client", azp)
		}
	}
	if v, ok := claims["auth_time"]; ok {
		if n, isNum := v.(float64); !isNum || n < 0 || math.IsInf(n, 0) {
			return nil, failf(stage, msgInvalid, `ID token "auth_time" is not a non-negative number`)
		}
	}
	if nonce == "" || claims["nonce"] != nonce {
		return nil, failf(stage, msgClaim, "unexpected ID token nonce")
	}
	if err := c.verifySignature(ctx, stage, meta, t); err != nil {
		return nil, err
	}
	return claims, nil
}

func (c *Client) checkIssuer(stage Stage, meta *metadata, claims map[string]any) error {
	expected := meta.issuer
	if meta.entraTemplate {
		tid, _ := claims["tid"].(string)
		expected = strings.Replace(expected, "{tenantid}", tid, 1)
	}
	if claims["iss"] != expected {
		return failf(stage, msgClaim, "JWT iss %v, expected %q", claims["iss"], expected)
	}
	return nil
}

func (c *Client) checkAudience(stage Stage, claims map[string]any) error {
	switch aud := claims["aud"].(type) {
	case []any:
		for _, a := range aud {
			if a == c.s.ClientID {
				return nil
			}
		}
	case string:
		if aud == c.s.ClientID {
			return nil
		}
	}
	return failf(stage, msgClaim, "JWT aud %v does not include this client", claims["aud"])
}

var jwsHashes = map[string]crypto.Hash{
	"256": crypto.SHA256,
	"384": crypto.SHA384,
	"512": crypto.SHA512,
}

// verifySignature checks a JWT's signature. HS* tokens are verified with
// the client secret (OIDC Core 10.1). Asymmetric algorithms need the
// provider's jwks_uri; a provider configured with explicit endpoints has
// none, and its tokens are trusted because they arrive over TLS directly
// from the token endpoint, which OIDC Core 3.1.3.7 allows. Algorithms outside
// oauth4webapi's list (and "none") are refused.
func (c *Client) verifySignature(ctx context.Context, stage Stage, meta *metadata, t *jwt) error {
	alg, _ := t.header["alg"].(string)
	sig, err := b64urlDecode(t.signature)
	if err != nil {
		return fail(stage, msgInvalid, err)
	}
	if strings.HasPrefix(alg, "HS") {
		hash, ok := jwsHashes[alg[2:]]
		if !ok {
			return failf(stage, msgUnsupported, "unsupported JWS alg %q", alg)
		}
		mac := hmac.New(hash.New, []byte(c.s.ClientSecret))
		mac.Write([]byte(t.signingInput))
		if !hmac.Equal(mac.Sum(nil), sig) {
			return failf(stage, msgInvalid, "JWT signature verification failed")
		}
		return nil
	}
	kty := ktyFor(alg)
	if kty == "" {
		return failf(stage, msgUnsupported, "unsupported JWS alg %q", alg)
	}
	if !meta.has("jwks_uri") {
		return nil
	}
	jwk, err := c.selectKey(ctx, stage, meta, t.header, alg, kty)
	if err != nil {
		return err
	}
	key, err := importJWK(stage, alg, jwk)
	if err != nil {
		return err
	}
	if !verifyJWS(alg, key, []byte(t.signingInput), sig) {
		return failf(stage, msgInvalid, "JWT signature verification failed")
	}
	return nil
}

// ktyFor maps a supported asymmetric JWS alg to its key type. ML-DSA, which
// oauth4webapi also accepted, has no standard library implementation and is
// refused.
func ktyFor(alg string) string {
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		return "RSA"
	case "ES256", "ES384", "ES512":
		return "EC"
	case "Ed25519", "EdDSA":
		return "OKP"
	}
	return ""
}

// jwksState caches the provider's key set: refetched after five minutes,
// or after a minute when no key matches a token (key rotation), as
// oauth4webapi did.
type jwksState struct {
	keys      []map[string]any
	fetchedAt time.Time
}

func (c *Client) selectKey(ctx context.Context, stage Stage, meta *metadata, header map[string]any, alg, kty string) (map[string]any, error) {
	for refetched := false; ; refetched = true {
		keys, age, err := c.keySet(ctx, stage, meta, refetched)
		if err != nil {
			return nil, err
		}
		var candidates []map[string]any
		for _, jwk := range keys {
			if keyMatches(jwk, header, alg, kty) {
				candidates = append(candidates, jwk)
			}
		}
		switch {
		case len(candidates) == 1:
			return candidates[0], nil
		case len(candidates) > 1:
			return nil, failf(stage, msgManyKeys, "%d keys match", len(candidates))
		case refetched || age < time.Minute:
			return nil, failf(stage, msgNoKeys, "no key for alg %s kid %v", alg, header["kid"])
		}
	}
}

func keyMatches(jwk, header map[string]any, alg, kty string) bool {
	if jwk["kty"] != kty {
		return false
	}
	if kid, ok := header["kid"]; ok && jwk["kid"] != kid {
		return false
	}
	if a, ok := jwk["alg"]; ok && a != alg {
		return false
	}
	if use, ok := jwk["use"]; ok && use != "sig" {
		return false
	}
	if ops, ok := jwk["key_ops"].([]any); ok {
		verify := false
		for _, op := range ops {
			verify = verify || op == "verify"
		}
		if !verify {
			return false
		}
	}
	switch alg {
	case "ES256":
		return jwk["crv"] == "P-256"
	case "ES384":
		return jwk["crv"] == "P-384"
	case "ES512":
		return jwk["crv"] == "P-521"
	case "Ed25519", "EdDSA":
		return jwk["crv"] == "Ed25519"
	}
	return true
}

// keySet returns the cached key set and its age, fetching it when absent,
// older than five minutes, or when force is set.
func (c *Client) keySet(ctx context.Context, stage Stage, meta *metadata, force bool) ([]map[string]any, time.Duration, error) {
	p := c.p
	p.mu.Lock()
	keys, fetchedAt := p.jwks.keys, p.jwks.fetchedAt
	p.mu.Unlock()
	if age := c.now().Sub(fetchedAt); keys != nil && !force && age < 5*time.Minute {
		return keys, age, nil
	}
	keys, err := c.fetchKeySet(ctx, stage, meta)
	if err != nil {
		return nil, 0, err
	}
	p.mu.Lock()
	p.jwks = jwksState{keys: keys, fetchedAt: c.now()}
	p.mu.Unlock()
	return keys, 0, nil
}

func (c *Client) fetchKeySet(ctx context.Context, stage Stage, meta *metadata) ([]map[string]any, error) {
	endpoint, err := meta.endpoint(stage, "jwks_uri")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fail(stage, GenericMessage, err)
	}
	req.Header.Set("Accept", "application/json, application/jwk-set+json")
	res, err := do(ctx, stage, c.manual, req, c.timeout)
	if err != nil {
		return nil, err
	}
	if res.status != http.StatusOK {
		return nil, failf(stage, msgStatus, "jwks_uri answered HTTP %d", res.status)
	}
	body, err := jsonObject(stage, res, "application/json", "application/jwk-set+json")
	if err != nil {
		return nil, err
	}
	list, ok := body["keys"].([]any)
	if !ok {
		return nil, failf(stage, msgInvalid, `key set "keys" must be an array`)
	}
	keys := make([]map[string]any, 0, len(list))
	for _, item := range list {
		jwk, ok := item.(map[string]any)
		if !ok {
			return nil, failf(stage, msgInvalid, `key set "keys" members must be objects`)
		}
		keys = append(keys, jwk)
	}
	return keys, nil
}

// msgKeyImport is openid-client's message for a key WebCrypto refused.
const msgKeyImport = "something went wrong"

func importJWK(stage Stage, alg string, jwk map[string]any) (crypto.PublicKey, error) {
	field := func(name string) []byte {
		s, _ := jwk[name].(string)
		b, err := b64urlDecode(s)
		if err != nil {
			return nil
		}
		return b
	}
	switch ktyFor(alg) {
	case "RSA":
		n, e := field("n"), field("e")
		if len(n) == 0 || len(e) == 0 || len(e) > 4 {
			return nil, failf(stage, msgKeyImport, "invalid RSA key")
		}
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if key.N.BitLen() < 2048 {
			return nil, failf(stage, msgUnsupported, "RSA key of %d bits", key.N.BitLen())
		}
		return key, nil
	case "EC":
		var curve elliptic.Curve
		switch alg {
		case "ES256":
			curve = elliptic.P256()
		case "ES384":
			curve = elliptic.P384()
		default:
			curve = elliptic.P521()
		}
		size := (curve.Params().BitSize + 7) / 8
		x, y := field("x"), field("y")
		if len(x) != size || len(y) != size {
			return nil, failf(stage, msgKeyImport, "invalid EC key")
		}
		key, err := ecdsa.ParseUncompressedPublicKey(curve, append(append([]byte{4}, x...), y...))
		if err != nil {
			return nil, fail(stage, msgKeyImport, err)
		}
		return key, nil
	case "OKP":
		x := field("x")
		if len(x) != ed25519.PublicKeySize {
			return nil, failf(stage, msgKeyImport, "invalid Ed25519 key")
		}
		return ed25519.PublicKey(x), nil
	}
	return nil, failf(stage, msgUnsupported, "unsupported JWS alg %q", alg)
}

func verifyJWS(alg string, key crypto.PublicKey, input, sig []byte) bool {
	if k, ok := key.(ed25519.PublicKey); ok {
		return ed25519.Verify(k, input, sig)
	}
	hash := jwsHashes[alg[2:]]
	h := hash.New()
	h.Write(input)
	digest := h.Sum(nil)
	switch k := key.(type) {
	case *rsa.PublicKey:
		if strings.HasPrefix(alg, "PS") {
			return rsa.VerifyPSS(k, hash, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
		return rsa.VerifyPKCS1v15(k, hash, digest, sig) == nil
	case *ecdsa.PublicKey:
		size := (k.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return false
		}
		r, s := new(big.Int).SetBytes(sig[:size]), new(big.Int).SetBytes(sig[size:])
		return ecdsa.Verify(k, digest, r, s)
	}
	return false
}
