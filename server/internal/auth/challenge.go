package auth

import (
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// The challenges follow RFC 6750 §3. Only operations that accept Bearer tokens
// send one: HTTP defines no challenge for a cookie.
const bearerChallenge = `Bearer realm="funkbild"`

// UnauthorizedBearer is the 401 of an operation that accepts Bearer tokens.
// It names the token as the problem only when the request carried one.
func UnauthorizedBearer(r *http.Request) *httpx.Error {
	challenge := bearerChallenge
	if BearerToken(r) != "" {
		challenge += `, error="invalid_token", error_description="The token is unknown, expired or revoked"`
	}
	return httpx.Unauthorized().WithChallenge(challenge)
}

// withScopeChallenge tells a token's client that the token lacks a permission
// the operation needs, one of perms. It names a permission to request only when
// the account holds one, since no token can exceed its account.
func withScopeChallenge(err *httpx.Error, data *SessionData, perms []string) *httpx.Error {
	challenge := bearerChallenge + `, error="insufficient_scope"`
	for _, perm := range perms {
		if data.User.HasPerm(perm) {
			challenge += `, scope="` + perm + `"`
			break
		}
	}
	return err.WithChallenge(challenge)
}
