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

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/oidc"
	"github.com/zekurio/alloy/server/internal/webauthn"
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

// AccountDeletionState coordinates short account mutations with account
// deletion. WithInactive runs operation unless the account is being deleted,
// in which case it returns false without running it; a deletion that starts
// meanwhile waits for operation. The account-deletion service implements it.
type AccountDeletionState interface {
	WithInactive(userID string, operation func() error) (bool, error)
}

// Deps lists what the handlers need.
type Deps struct {
	Pool       *pgxpool.Pool
	Sessions   *auth.Sessions
	RateLimits auth.RateLimits
	Identity   *identity.Service
	Settings   Settings
	// Challenges is the auth_challenge store whose inserts wake the expiry
	// worker.
	Challenges *webauthn.Challenges
	// AccountDeletion guards reactivateAccount; nil means no deletion can
	// be running.
	AccountDeletion AccountDeletionState

	// OIDCCache keeps provider discovery across requests; nil makes one.
	OIDCCache *oidc.Cache
	// OIDCHTTPClient makes the provider requests; nil means a plain client.
	OIDCHTTPClient *http.Client

	// PublicServerURL is PUBLIC_SERVER_URL; TrustedOrigins is
	// TRUSTED_ORIGINS, normalized origins.
	PublicServerURL string
	TrustedOrigins  []string

	Log *slog.Logger
}

// API is the handler set.
type API struct {
	pool       *pgxpool.Pool
	sessions   *auth.Sessions
	cookies    auth.Cookies
	limits     auth.RateLimits
	identity   *identity.Service
	settings   Settings
	challenges *webauthn.Challenges
	deletion   AccountDeletionState
	oidcCache  *oidc.Cache
	httpClient *http.Client

	publicServerURL string
	trustedOrigins  []string
	log             *slog.Logger

	// Limits of their own, not the shared auth buckets: guessing a recovery
	// key or the setup token is the only way into those accounts.
	recoveryPerIP   *httpx.RateLimiter
	recoveryPerName *httpx.RateLimiter
	setupVerify     *httpx.RateLimiter
}

// New builds the handlers and subscribes to OIDC config changes.
func New(d Deps) *API {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cache := d.OIDCCache
	if cache == nil {
		cache = &oidc.Cache{}
	}
	a := &API{
		pool:            d.Pool,
		sessions:        d.Sessions,
		cookies:         d.Sessions.Cookies(),
		limits:          d.RateLimits,
		identity:        d.Identity,
		settings:        d.Settings,
		challenges:      d.Challenges,
		deletion:        d.AccountDeletion,
		oidcCache:       cache,
		httpClient:      d.OIDCHTTPClient,
		publicServerURL: strings.TrimRight(d.PublicServerURL, "/"),
		trustedOrigins:  d.TrustedOrigins,
		log:             log.With("scope", "auth"),
		recoveryPerIP:   httpx.NewRateLimiter(30*time.Minute, 10),
		recoveryPerName: httpx.NewRateLimiter(30*time.Minute, 5),
		setupVerify:     httpx.NewRateLimiter(15*time.Minute, 10),
	}
	d.Settings.Subscribe(func(section config.Section) {
		if section == config.SectionOIDC {
			cache.Reset()
		}
	})
	return a
}

// Register adds the operations to r, and the legacy OIDC callback alias.
func (a *API) Register(r *httpx.Router) {
	standard := a.limits.Standard
	strict := a.limits.Strict
	byIP := func(r *http.Request) string { return a.sessions.ClientIP(r) }

	r.Handle("getSession", "GET", "/auth/session", a.getSession)
	r.Handle("signOut", "DELETE", "/auth/session", a.signOut, httpx.Use(standard))
	r.Handle("reactivateAccount", "POST", "/auth/reactivate", a.reactivateAccount, httpx.Use(standard))

	r.Handle("startDesktopSignIn", "GET", "/auth/desktop/authorize", a.startDesktopSignIn)
	r.Handle("authorizeDesktop", "POST", "/auth/desktop/authorize", a.authorizeDesktop,
		httpx.Use(strict), httpx.MaxBody(4096))
	r.Handle("exchangeDesktopCode", "POST", "/auth/desktop/token", a.exchangeDesktopCode,
		httpx.Use(standard), httpx.MaxBody(4096))

	r.Handle("startPasskeySignUp", "POST", "/auth/passkey/sign-up/options", a.startPasskeySignUp, httpx.Use(strict))
	r.Handle("finishPasskeySignUp", "POST", "/auth/passkey/sign-up/verify", a.finishPasskeySignUp, httpx.Use(standard))
	r.Handle("startPasskeySignIn", "POST", "/auth/passkey/sign-in/options", a.startPasskeySignIn, httpx.Use(strict))
	r.Handle("finishPasskeySignIn", "POST", "/auth/passkey/sign-in/verify", a.finishPasskeySignIn, httpx.Use(standard))
	r.Handle("resolvePasskeyLink", "POST", "/auth/passkey/link", a.resolvePasskeyLink, httpx.Use(standard))
	r.Handle("startPasskeyEnroll", "POST", "/auth/passkey/enroll/options", a.startPasskeyEnroll, httpx.Use(standard))
	r.Handle("finishPasskeyEnroll", "POST", "/auth/passkey/enroll/verify", a.finishPasskeyEnroll, httpx.Use(standard))
	// The per-username limit needs the body, so the handler applies it.
	r.Handle("startAccountRecovery", "POST", "/auth/recovery/options", a.startAccountRecovery,
		httpx.Use(standard, a.recoveryPerIP.Limit(byIP)))
	r.Handle("finishAccountRecovery", "POST", "/auth/recovery/verify", a.finishAccountRecovery, httpx.Use(standard))

	r.Handle("startOAuthSignIn", "POST", "/auth/oauth/sign-in", a.startOAuthSignIn, httpx.Use(strict))
	r.Handle("handleOAuthCallback", "GET", "/auth/oauth/callback/{provider}", a.handleOAuthCallback)
	r.Mount("GET "+oidc.CallbackPath, a.legacyOAuthCallback)
	r.Handle("getPendingOAuthLink", "GET", "/auth/oauth/pending", a.getPendingOAuthLink)
	r.Handle("discardPendingOAuthLink", "DELETE", "/auth/oauth/pending", a.discardPendingOAuthLink, httpx.Use(standard))
	r.Handle("linkPendingOAuth", "POST", "/auth/oauth/pending/link", a.linkPendingOAuth,
		httpx.Use(standard, a.sessions.Require()))
	r.Handle("signUpPendingOAuth", "POST", "/auth/oauth/pending/sign-up", a.signUpPendingOAuth, httpx.Use(strict))
	r.Handle("linkMyAccount", "POST", "/me/accounts/link", a.linkMyAccount, httpx.Use(strict, a.sessions.Require()))

	r.Handle("getSetupStatus", "GET", "/setup", a.getSetupStatus)
	r.Handle("verifySetupToken", "POST", "/setup/verify", a.verifySetupToken, httpx.Use(a.setupVerify.Limit(byIP)))
}

// respondSignIn applies a sign-in result's cookies and answers with the
// session, or with the error for a sign-in that made none.
func (a *API) respondSignIn(w http.ResponseWriter, r *http.Request, si *identity.SignIn) error {
	if err := si.Apply(w, a.cookies); err != nil {
		return err
	}
	session, err := a.identity.Session(r.Context(), si.Session)
	if err != nil {
		return err
	}
	return httpx.OK(w, session)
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
	trimmed := httpx.JSTrim(*value)
	v.Check(trimmed != "", path, "Must not be empty")
	return trimmed
}
