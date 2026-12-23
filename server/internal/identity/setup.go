package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/env"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Setup access cookie: set by verifySetupToken, read by the passkey sign-up
// that creates the first admin. Every request that can create the first
// admin lives under /api.
const (
	SetupAccessCookie = "funkbild_setup_access"
	setupAccessPath   = "/api"
	setupAccessMaxAge = time.Hour
)

// Setup modes.
const (
	// SetupModeOIDC: single sign-on is configured, so the identity provider
	// decides: only an identity whose role claim says admin can finish
	// setup, and no token is needed.
	SetupModeOIDC = "oidc"
	// SetupModePasskey: a passkey sign-up behind the setup token.
	SetupModePasskey = "passkey"
)

// setupToken guards passkey setup. Passkey setup has nothing but the token
// to tell the person who runs the server from whoever reaches it first.
// Where a client connects from proves nothing, since NAT and container port
// forwarding make internet visitors look local. Funkbild runs as one process,
// so a generated token lives in memory: a restart before setup finishes logs
// a new one, unless FUNKBILD_SETUP_TOKEN pins it.
type setupToken struct {
	value      string
	configured bool
	enforced   bool
}

func newSetupToken(configured string, production bool, publicServerURL string) setupToken {
	t := setupToken{value: configured, configured: configured != ""}
	if !t.configured {
		var raw [24]byte
		rand.Read(raw[:]) //nolint:errcheck // never fails on supported platforms
		t.value = hex.EncodeToString(raw[:])
	}
	// Only a development server on a loopback origin skips the token, so
	// local setup stays one step. A deployment that forgets to say it is
	// production still gets the token through its public URL, and
	// FUNKBILD_SETUP_TOKEN turns the token on everywhere.
	t.enforced = true
	if !t.configured && !production {
		if u, err := url.Parse(publicServerURL); err == nil && env.IsLoopbackHostname(u.Hostname()) {
			t.enforced = false
		}
	}
	return t
}

func (t setupToken) matches(value string) bool {
	a := sha256.Sum256([]byte(value))
	b := sha256.Sum256([]byte(t.value))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// digest stands in for the token in the access cookie. An operator may pick
// any token, but a cookie value drops bytes such as ";" and non-ASCII.
func (t setupToken) digest() string {
	sum := sha256.Sum256([]byte(t.value))
	return hex.EncodeToString(sum[:])
}

// SetupRequired is true until the first admin exists. Setup is recorded in
// the transaction that creates that admin, so it cannot open again later.
func (s *Service) SetupRequired() bool { return !s.settings.SetupComplete() }

// SetupMode says how the first admin gets created: "oidc" with single
// sign-on configured, else "passkey" with passkeys on, else "". Settings
// cannot change before an admin exists, so the mode holds until setup is
// done.
func (s *Service) SetupMode() string {
	if s.settings.OIDCUsable() {
		return SetupModeOIDC
	}
	if s.settings.PasskeyEnabled() {
		return SetupModePasskey
	}
	return ""
}

// SetupStatus is the SetupStatus schema.
type SetupStatus struct {
	Mode          *string `json:"mode"`
	GroupsClaim   *string `json:"groupsClaim"`
	TokenRequired bool    `json:"tokenRequired"`
}

// SetupStatus reports the setup state for a browser (getSetupStatus);
// setupAccess is HasSetupAccess of its cookie.
func (s *Service) SetupStatus(setupAccess bool) SetupStatus {
	var status SetupStatus
	if !s.SetupRequired() {
		return status
	}
	mode := s.SetupMode()
	if mode == "" {
		return status
	}
	status.Mode = &mode
	if mode == SetupModeOIDC {
		claim := s.settings.OIDC().GroupsClaim
		status.GroupsClaim = &claim
	}
	status.TokenRequired = mode == SetupModePasskey && !setupAccess
	return status
}

// HasSetupAccess reports whether a browser holding this funkbild_setup_access
// cookie value may create the first admin with a passkey.
func (s *Service) HasSetupAccess(cookie string) bool {
	if !s.setup.enforced {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(cookie), []byte(s.setup.digest())) == 1
}

// VerifySetupToken checks a presented token (verifySetupToken), trimmed and
// compared by SHA-256 digest in constant time. 409 once setup is done, 400
// on a mismatch. On a match the handler sets SetupAccessCookieFor and
// answers the returned status.
func (s *Service) VerifySetupToken(presented string) (SetupStatus, error) {
	if !s.SetupRequired() {
		return SetupStatus{}, httpx.Conflict(setupAlreadyDone)
	}
	if !s.setup.matches(strings.TrimSpace(presented)) {
		return SetupStatus{}, httpx.BadRequest("That setup token is not valid.")
	}
	return s.SetupStatus(true), nil
}

// SetupAccessCookieFor is the funkbild_setup_access cookie a verified token
// sets: the token's digest, HttpOnly, for an hour.
func (s *Service) SetupAccessCookieFor(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SetupAccessCookie,
		Value:    s.setup.digest(),
		Path:     setupAccessPath,
		MaxAge:   int(setupAccessMaxAge / time.Second),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// ClearSetupAccessCookie drops a browser's setup access once the admin
// exists.
func ClearSetupAccessCookie(secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     SetupAccessCookie,
		Value:    "",
		Path:     setupAccessPath,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// createFirstAdmin runs create as the transaction that makes the first
// admin and records setup as done, under the admin-access lock. 400 "Setup
// is already complete." once an admin exists, so of two concurrent
// attempts one wins.
func (s *Service) createFirstAdmin(ctx context.Context, create func(tx pgx.Tx) error) error {
	return s.WithAdminAccess(ctx, func() error {
		if !s.SetupRequired() {
			return httpx.BadRequest(setupAlreadyDone)
		}
		return s.settings.CompleteSetup(ctx, create)
	})
}

// AnnounceSetup logs at startup how to create the first admin, while there
// is none.
func (s *Service) AnnounceSetup() {
	if !s.SetupRequired() {
		return
	}
	setupURL := s.publicURL("/setup", "")
	if s.settings.OIDCUsable() {
		oidc := s.settings.OIDC()
		if s.setup.configured {
			s.log.Warn("FUNKBILD_SETUP_TOKEN is set, but with single sign-on configured the provider " +
				"decides who becomes the admin. The token is unused.")
		}
		s.log.Info("Setup is not finished. Open " + setupURL + " and sign in with " + oidc.DisplayName +
			" as an account whose " + oidc.GroupsClaim + " claim includes admin.")
		return
	}
	if !s.settings.PasskeyEnabled() {
		s.log.Warn("Setup is not finished, and nothing can create the admin account: passkeys are off " +
			"and single sign-on is not configured. Set FUNKBILD_PASSKEY_ENABLED=true or the FUNKBILD_OIDC_* " +
			"variables, then restart.")
		return
	}
	if !s.setup.enforced {
		s.log.Info("Setup is not finished. Open " + setupURL + " to create the admin account.")
		return
	}
	if s.setup.configured {
		s.log.Warn("Setup is not finished. Open " + setupURL +
			" and enter the token in FUNKBILD_SETUP_TOKEN to create the admin account.")
		return
	}
	s.log.Warn("Setup is not finished. Open " + setupURL +
		" and enter this setup token to create the admin account: " + s.setup.value)
}
