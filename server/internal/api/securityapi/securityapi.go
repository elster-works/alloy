// Package securityapi serves the security half of the /me operations: the
// signed-in user's sessions, passkeys, recovery key and linked OIDC
// accounts. The domain rules live in internal/auth, internal/identity and
// internal/webauthn; these handlers decode, call them and shape the reply.
package securityapi

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/webauthn"
)

// Deps lists what the handlers need.
type Deps struct {
	Pool       *pgxpool.Pool
	Sessions   *auth.Sessions
	RateLimits auth.RateLimits
	Identity   *identity.Service
	// Challenges is the auth_challenge store whose wake reaches the expiry
	// worker.
	Challenges *webauthn.Challenges
	// PublicServerURL and TrustedOrigins pick the WebAuthn origin and RP ID
	// of a registration (env.PublicServerURL, env.TrustedOrigins).
	PublicServerURL string
	TrustedOrigins  []string
}

// API is the handler set.
type API struct {
	pool            *pgxpool.Pool
	sessions        *auth.Sessions
	limits          auth.RateLimits
	identity        *identity.Service
	challenges      *webauthn.Challenges
	publicServerURL string
	trustedOrigins  []string
}

// New builds the handlers.
func New(d Deps) *API {
	return &API{
		pool:            d.Pool,
		sessions:        d.Sessions,
		limits:          d.RateLimits,
		identity:        d.Identity,
		challenges:      d.Challenges,
		publicServerURL: d.PublicServerURL,
		trustedOrigins:  d.TrustedOrigins,
	}
}

// Register adds the operations to r.
func (a *API) Register(r *httpx.Router) {
	read := httpx.Use(a.sessions.Require())
	// The shared auth bucket counts every mutating request, signed in or
	// not, so it runs before the session check.
	write := httpx.Use(a.limits.Standard, a.sessions.Require())

	r.Handle("listMySessions", "GET", "/me/sessions", a.listSessions, read)
	r.Handle("revokeMyOtherSessions", "DELETE", "/me/sessions", a.revokeOtherSessions, write)
	r.Handle("revokeMySession", "DELETE", "/me/sessions/{sessionId}", a.revokeSession, write)

	r.Handle("listMyPasskeys", "GET", "/me/passkeys", a.listPasskeys, read)
	r.Handle("startMyPasskeyRegistration", "POST", "/me/passkeys/options", a.startPasskeyRegistration, write)
	r.Handle("createMyPasskey", "POST", "/me/passkeys", a.createPasskey, write)
	r.Handle("updateMyPasskey", "PATCH", "/me/passkeys/{passkeyId}", a.updatePasskey, write)
	r.Handle("deleteMyPasskey", "DELETE", "/me/passkeys/{passkeyId}", a.deletePasskey, write)

	r.Handle("getMyRecoveryKey", "GET", "/me/recovery-key", a.getRecoveryKey, read)
	r.Handle("rotateMyRecoveryKey", "POST", "/me/recovery-key", a.rotateRecoveryKey, write)

	r.Handle("listMyLinkedAccounts", "GET", "/me/accounts", a.listLinkedAccounts, read)
	r.Handle("unlinkMyAccount", "DELETE", "/me/accounts/{accountId}", a.unlinkAccount, write)
}

// Sessions.

func (a *API) listSessions(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r.Context())
	rows, err := a.sessions.ListForUser(r.Context(), viewer.User.ID, viewer.Session.ID)
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(identity.SessionSummaries(rows, viewer.Session.ID)))
}

func (a *API) revokeOtherSessions(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r.Context())
	if _, err := a.sessions.DeleteOthers(r.Context(), viewer.User.ID, viewer.Session.ID); err != nil {
		return err
	}
	return httpx.NoContent(w)
}

func (a *API) revokeSession(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "sessionId")
	if err != nil {
		return err
	}
	viewer := auth.Viewer(r.Context())
	// Ending the current session is signing out, which also clears the
	// cookies; that belongs to signOut, so it is refused here and nothing
	// is deleted.
	if id == viewer.Session.ID {
		return httpx.BadRequest("Sign out to end the current session.").WithCode("current_session")
	}
	deleted, err := a.sessions.DeleteForUser(r.Context(), viewer.User.ID, id)
	if err != nil {
		return err
	}
	if !deleted {
		return httpx.NotFound("Session not found.")
	}
	return httpx.NoContent(w)
}

// Recovery key.

func (a *API) getRecoveryKey(w http.ResponseWriter, r *http.Request) error {
	status, err := a.identity.RecoveryKeyStatus(r.Context(), auth.ViewerID(r.Context()))
	if err != nil {
		return err
	}
	return httpx.OK(w, status)
}

func (a *API) rotateRecoveryKey(w http.ResponseWriter, r *http.Request) error {
	key, err := a.identity.RotateRecoveryKey(r.Context(), auth.ViewerID(r.Context()))
	if err != nil {
		return err
	}
	return httpx.OK(w, key)
}

// Linked accounts.

func (a *API) listLinkedAccounts(w http.ResponseWriter, r *http.Request) error {
	accounts, err := a.identity.ListLinkedAccounts(r.Context(), auth.ViewerID(r.Context()))
	if err != nil {
		return err
	}
	return httpx.OK(w, httpx.NewItems(accounts))
}

func (a *API) unlinkAccount(w http.ResponseWriter, r *http.Request) error {
	accountID := strings.TrimSpace(r.PathValue("accountId"))
	if accountID == "" {
		return httpx.ValidationFailed("path parameters", httpx.Issue{Path: "accountId", Message: "Required"})
	}
	if err := a.identity.UnlinkOAuthAccount(r.Context(), auth.ViewerID(r.Context()), accountID); err != nil {
		return err
	}
	return httpx.NoContent(w)
}
