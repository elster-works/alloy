package auth

import (
	"net/http"
	"strings"
	"time"
)

// Cookie names and scopes. The session cookie is HttpOnly; the marker cookie
// beside it is readable by page script so the app can tell "probably signed
// in" before its first request.
const (
	SessionCookie             = "alloy_session"
	AuthMarkerCookie          = "alloy_is_authenticated"
	AccountReactivationCookie = "alloy_account_reactivation"
	OAuthStateCookie          = "alloy_oauth_state_oidc"
	OAuthPendingLinkCookie    = "alloy_oauth_pending_link"

	accountReactivationPath = "/api/v1/auth/reactivate"
	oauthPendingLinkPath    = "/api/v1/auth/oauth/pending"
	// The state cookie must reach both the v1 callback and the legacy
	// /api/auth/oauth2/callback/oidc alias that identity providers have
	// registered, so it is scoped to their common prefix.
	oauthStatePath = "/api"

	// SessionCookieMaxAge is Chromium's cap on cookie lifetimes. The session itself expires
	// server-side after a period without use; GET /auth/session renews the
	// cookie.
	SessionCookieMaxAge = 400 * 24 * time.Hour
	oauthStateMaxAge    = 10 * time.Minute
	reactivationMaxAge  = 10 * time.Minute
)

// Cookies reads and writes the auth cookies.
type Cookies struct {
	// Secure marks every cookie Secure.
	Secure bool
}

func (c Cookies) set(w http.ResponseWriter, name, value, path string, maxAge time.Duration, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   int(maxAge / time.Second),
		HttpOnly: httpOnly,
		Secure:   c.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (c Cookies) clear(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   c.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// read returns the value of the first valid cookie called name, exactly as
// r.Cookie(name) would, but without allocating: every request with a cookie
// header looks for the session cookie, often more than once.
//
// It mirrors net/http's readCookies: Cookie lines and their parts are trimmed
// of ASCII space, a part whose value has an invalid byte is skipped, one pair
// of surrounding double quotes is stripped, and a header with more than
// maxCookies cookies counts as none (net/http's default httpcookiemaxnum).
func read(r *http.Request, name string) string {
	lines := r.Header["Cookie"]
	if len(lines) == 0 {
		return ""
	}
	count := 0
	for _, line := range lines {
		count += strings.Count(line, ";") + 1
	}
	if count > maxCookies {
		return ""
	}
	for _, line := range lines {
		line = trimSpace(line)
		var part string
		for len(line) > 0 {
			part, line, _ = strings.Cut(line, ";")
			part = trimSpace(part)
			if part == "" {
				continue
			}
			key, value, _ := strings.Cut(part, "=")
			if trimSpace(key) != name {
				continue
			}
			if value, ok := cookieValue(value); ok {
				return value
			}
		}
	}
	return ""
}

const maxCookies = 3000

func trimSpace(s string) string {
	for len(s) > 0 && isSpace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isSpace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

func cookieValue(raw string) (string, bool) {
	if len(raw) > 1 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	for i := 0; i < len(raw); i++ {
		if b := raw[i]; b < 0x20 || b >= 0x7f || b == '"' || b == ';' || b == '\\' {
			return "", false
		}
	}
	return raw, true
}

// SessionToken returns the request's session token, or "".
func (c Cookies) SessionToken(r *http.Request) string { return read(r, SessionCookie) }

// SetSession writes the session cookie and its script-readable marker.
func (c Cookies) SetSession(w http.ResponseWriter, token string) {
	c.set(w, SessionCookie, token, "/", SessionCookieMaxAge, true)
	c.set(w, AuthMarkerCookie, "true", "/", SessionCookieMaxAge, false)
}

// ClearSession removes the session cookies and any pending reactivation.
func (c Cookies) ClearSession(w http.ResponseWriter) {
	c.clear(w, SessionCookie, "/")
	c.clear(w, AuthMarkerCookie, "/")
	c.clear(w, AccountReactivationCookie, accountReactivationPath)
}

// AccountReactivation returns the pending reactivation token, or "".
func (c Cookies) AccountReactivation(r *http.Request) string {
	return read(r, AccountReactivationCookie)
}

// SetAccountReactivation stores a pending reactivation token.
func (c Cookies) SetAccountReactivation(w http.ResponseWriter, token string) {
	c.set(w, AccountReactivationCookie, token, accountReactivationPath, reactivationMaxAge, true)
}

// ClearAccountReactivation removes the pending reactivation token.
func (c Cookies) ClearAccountReactivation(w http.ResponseWriter) {
	c.clear(w, AccountReactivationCookie, accountReactivationPath)
}

// OAuthState returns the OAuth state cookie, or "".
func (c Cookies) OAuthState(r *http.Request) string { return read(r, OAuthStateCookie) }

// SetOAuthState ties an authorization request to this browser.
func (c Cookies) SetOAuthState(w http.ResponseWriter, value string) {
	c.set(w, OAuthStateCookie, value, oauthStatePath, oauthStateMaxAge, true)
}

// ClearOAuthState removes the OAuth state cookie.
func (c Cookies) ClearOAuthState(w http.ResponseWriter) {
	c.clear(w, OAuthStateCookie, oauthStatePath)
}

// OAuthPendingLink returns the pending-link token, or "".
func (c Cookies) OAuthPendingLink(r *http.Request) string {
	return read(r, OAuthPendingLinkCookie)
}

// SetOAuthPendingLink ties a pending OAuth link to the browser whose callback
// saved it.
func (c Cookies) SetOAuthPendingLink(w http.ResponseWriter, token string) {
	c.set(w, OAuthPendingLinkCookie, token, oauthPendingLinkPath, oauthStateMaxAge, true)
}

// ClearOAuthPendingLink removes the pending-link token.
func (c Cookies) ClearOAuthPendingLink(w http.ResponseWriter) {
	c.clear(w, OAuthPendingLinkCookie, oauthPendingLinkPath)
}
