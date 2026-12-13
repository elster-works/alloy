package oidc

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"time"
)

// The state challenge kept across the redirect: an auth_challenge row with
// purpose ChallengePurpose whose identifier and challenge are the state and
// whose payload is a ChallengePayload. Storing and consuming the row, and
// the state cookie carrying the browser nonce, belong to the caller.
const (
	ChallengePurpose = "oauth-state"
	StateTTL         = 10 * time.Minute
)

// Mode is the flow an authorization request started.
type Mode string

const (
	ModeSignIn Mode = "sign-in"
	ModeLink   Mode = "link"
)

// ChallengePayload is the JSON payload stored with the state.
type ChallengePayload struct {
	BrowserNonce string `json:"browserNonce"`
	CallbackURL  string `json:"callbackURL"`
	CodeVerifier string `json:"codeVerifier,omitempty"`
	Mode         Mode   `json:"mode"`
	UserID       string `json:"userId,omitempty"`
	Nonce        string `json:"nonce"`
}

// Flow failures, with their messages for the oauth_error parameter.
var (
	ErrStateMissing            = &Error{Stage: StageCallback, Message: "Missing OAuth state."}
	ErrStateExpired            = &Error{Stage: StageCallback, Message: "OAuth sign-in expired. Try again."}
	ErrBrowserMismatch         = &Error{Stage: StageCallback, Message: "OAuth sign-in did not start in this browser."}
	ErrInvalidChallengePayload = &Error{Stage: StageCallback, Message: "OAuth state payload is invalid."}
)

// ParseChallengePayload validates the state saved before the redirect.
func ParseChallengePayload(raw []byte) (ChallengePayload, error) {
	var p ChallengePayload
	if json.Unmarshal(raw, &p) != nil || p.BrowserNonce == "" || p.Nonce == "" || p.CallbackURL == "" ||
		!(p.Mode == ModeSignIn && p.UserID == "" || p.Mode == ModeLink && p.UserID != "") {
		return ChallengePayload{}, ErrInvalidChallengePayload
	}
	return p, nil
}

// BrowserNonceMatches reports whether the state cookie carries the nonce
// stored with the challenge. A missing cookie ("") never matches.
func BrowserNonceMatches(cookieNonce, storedNonce string) bool {
	return cookieNonce != "" && subtle.ConstantTimeCompare([]byte(cookieNonce), []byte(storedNonce)) == 1
}

// RandomValue returns 32 random bytes as unpadded base64url, the form of
// states, nonces, browser nonces and PKCE verifiers.
func RandomValue() string {
	raw := make([]byte, 32)
	rand.Read(raw) //nolint:errcheck // never fails on supported platforms
	return base64.RawURLEncoding.EncodeToString(raw)
}

// CodeChallenge is the S256 PKCE challenge for a verifier.
func CodeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
