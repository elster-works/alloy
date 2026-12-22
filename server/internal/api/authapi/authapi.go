// Package authapi serves the sign-in surface: the session, sign-out and
// reactivation, passkey sign-up, sign-in, passkey links and account
// recovery, the OIDC sign-in and link flows with their callback and pending
// links, and first-run setup.
//
// The handlers are thin: identity holds the account rules, webauthn the
// passkey ceremonies, oidc the provider protocol. This package decides which
// flow a request belongs to, moves values between those packages, and owns
// the cookies, redirects and rate limits of each operation.
package authapi

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// Settings is the part of *config.Store the handlers read. *config.Store
// implements it.
type Settings interface {
	PasskeyEnabled() bool
	// OIDCUsable reports an enabled provider with a client secret.
	OIDCUsable() bool
	OIDC() config.OIDC
	OIDCClientSecret() string
	// Subscribe reports committed config saves; the handlers drop the
	// cached provider discovery when the OIDC section changes.
	Subscribe(fn func(config.Section)) (unsubscribe func())
}

var _ Settings = (*config.Store)(nil)

// API is the handler set.
type API struct {
	Pool       *pgxpool.Pool
	Sessions   *auth.Sessions
	RateLimits auth.RateLimits
	Identity   *identity.Service
	Settings   Settings
	// Challenges is the auth_challenge store whose inserts wake the expiry
	// worker.
	Challenges *webauthn.Challenges

	// OIDCCache keeps provider discovery across requests; nil makes one.
	OIDCCache *oidc.Cache
	// OIDCHTTPClient makes the provider requests; nil means a plain client.
	OIDCHTTPClient *http.Client

	// PublicServerURL is PUBLIC_SERVER_URL; TrustedOrigins is
	// TRUSTED_ORIGINS, normalized origins.
	PublicServerURL string
	TrustedOrigins  []string

	Log *slog.Logger

	cookies         auth.Cookies
	recoveryPerName *httpx.RateLimiter
}

// Register adds the routes and subscribes to OIDC config changes.
func (a API) Register(r *httpx.Router) {
	if a.Log == nil {
		a.Log = slog.New(slog.DiscardHandler)
	}
	a.Log = a.Log.With("scope", "auth")
	a.cookies = a.Sessions.Cookies()
	a.PublicServerURL = strings.TrimRight(a.PublicServerURL, "/")
	if a.OIDCCache == nil {
		a.OIDCCache = &oidc.Cache{}
	}
	cache := a.OIDCCache
	a.Settings.Subscribe(func(section config.Section) {
		if section == config.SectionOIDC {
			cache.Reset()
		}
	})

	// Keep recovery key and setup token guesses separate from the shared auth buckets.
	recoveryPerIP := httpx.NewRateLimiter(30*time.Minute, 10)
	a.recoveryPerName = httpx.NewRateLimiter(30*time.Minute, 5)
	setupVerify := httpx.NewRateLimiter(15*time.Minute, 10)
	standard := a.RateLimits.Standard
	strict := a.RateLimits.Strict
	byIP := a.Sessions.ClientIP
	optional := httpx.Use(a.Sessions.OptionalWeb())

	r.Handle("getSession", "GET", "/auth/session", a.getSession, optional)
	r.Handle("signOut", "DELETE", "/auth/session", a.signOut, httpx.Use(standard), optional)
	r.Handle("reactivateAccount", "POST", "/auth/reactivate", a.reactivateAccount, httpx.Use(standard))

	r.Handle("startDeviceSignIn", "GET", "/auth/device/authorize", a.startDeviceSignIn)
	r.Handle("authorizeDevice", "POST", "/auth/device/authorize", a.authorizeDevice,
		httpx.Use(strict), optional, httpx.MaxBody(4096))
	r.Handle("exchangeDeviceCode", "POST", "/auth/device/token", a.exchangeDeviceCode,
		httpx.Use(standard), httpx.MaxBody(4096))
	r.Handle("getCurrentToken", "GET", "/auth/token", a.getCurrentToken,
		httpx.Use(a.Sessions.RequireBearer()))
	r.Handle("revokeCurrentToken", "DELETE", "/auth/token", a.revokeCurrentToken,
		httpx.Use(standard, a.Sessions.RequireBearer()))

	r.Handle("startPasskeySignUp", "POST", "/auth/passkey/sign-up/options", a.startPasskeySignUp, httpx.Use(strict))
	r.Handle("finishPasskeySignUp", "POST", "/auth/passkey/sign-up/verify", a.finishPasskeySignUp, httpx.Use(standard))
	r.Handle("startPasskeySignIn", "POST", "/auth/passkey/sign-in/options", a.startPasskeySignIn, httpx.Use(strict))
	r.Handle("finishPasskeySignIn", "POST", "/auth/passkey/sign-in/verify", a.finishPasskeySignIn, httpx.Use(standard))
	r.Handle("resolvePasskeyLink", "POST", "/auth/passkey/link", a.resolvePasskeyLink, httpx.Use(standard))
	r.Handle("startPasskeyEnroll", "POST", "/auth/passkey/enroll/options", a.startPasskeyEnroll, httpx.Use(standard))
	r.Handle("finishPasskeyEnroll", "POST", "/auth/passkey/enroll/verify", a.finishPasskeyEnroll, httpx.Use(standard))
	// The per-username limit needs the body, so the handler applies it.
	r.Handle("startAccountRecovery", "POST", "/auth/recovery/options", a.startAccountRecovery,
		httpx.Use(standard, recoveryPerIP.Limit(byIP)))
	r.Handle("finishAccountRecovery", "POST", "/auth/recovery/verify", a.finishAccountRecovery, httpx.Use(standard))

	r.Handle("startOAuthSignIn", "POST", "/auth/oauth/sign-in", a.startOAuthSignIn, httpx.Use(strict))
	r.Handle("handleOAuthCallback", "GET", "/auth/oauth/callback/{provider}", a.handleOAuthCallback, optional)
	r.Handle("getPendingOAuthLink", "GET", "/auth/oauth/pending", a.getPendingOAuthLink)
	r.Handle("discardPendingOAuthLink", "DELETE", "/auth/oauth/pending", a.discardPendingOAuthLink, httpx.Use(standard))
	r.Handle("linkPendingOAuth", "POST", "/auth/oauth/pending/link", a.linkPendingOAuth,
		httpx.Use(standard, a.Sessions.RequireWeb()))
	r.Handle("signUpPendingOAuth", "POST", "/auth/oauth/pending/sign-up", a.signUpPendingOAuth, httpx.Use(strict), optional)
	r.Handle("linkMyAccount", "POST", "/me/accounts/link", a.linkMyAccount, httpx.Use(strict, a.Sessions.RequireWeb()))

	r.Handle("getSetupStatus", "GET", "/setup", a.getSetupStatus)
	r.Handle("verifySetupToken", "POST", "/setup/verify", a.verifySetupToken, httpx.Use(setupVerify.Limit(byIP)))
}

// respondSignIn applies a sign-in result's cookies and answers with the
// session, or with the error for a sign-in that made none.
func (a *API) respondSignIn(w http.ResponseWriter, r *http.Request, si *identity.SignIn) error {
	if err := si.Apply(w, a.cookies); err != nil {
		return err
	}
	session, err := a.Identity.Session(r.Context(), si.Session)
	return httpx.OKResult(w, session, err)
}

// redirectURL is the RedirectUrl schema.
type redirectURL struct {
	URL string `json:"url"`
}

func (a *API) secureCookies() bool { return a.cookies.Secure }

func readCookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// requiredTrimmed validates a required string field that must not be blank
// after trimming, and returns it trimmed.
func requiredTrimmed(v *httpx.Validator, path string, value *string) string {
	if value == nil {
		v.Add(path, "Required")
		return ""
	}
	trimmed := strings.TrimSpace(*value)
	v.Check(trimmed != "", path, "Must not be empty")
	return trimmed
}
