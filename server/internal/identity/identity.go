// Package identity is the account and identity domain behind the auth, /me
// and admin user handlers: creating accounts, usernames, which sign-in
// methods an account has and the rules that keep someone able to sign in,
// account state (self-disable, admin suspension, reactivation), passkey
// storage and passkey links, recovery keys, linked OIDC accounts and the
// pending link, first-run setup, and the wire shapes of those resources.
//
// It does no WebAuthn cryptography and no network calls: the webauthn and
// oidc packages verify credentials and fetch profiles, and their handlers
// pass the verified webauthn.Registration and OAuthProfile to this package.
package identity

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/db"
)

// Settings is the part of *config.Store the identity rules read.
// *config.Store implements it.
type Settings interface {
	OpenRegistrations() bool
	PasskeyEnabled() bool
	RequireAuthToBrowse() bool
	// OIDCUsable reports an enabled provider with a client secret.
	OIDCUsable() bool
	OIDC() config.OIDC
	Appearance() config.Appearance
	Limits() config.Limits
	SetupComplete() bool
	CompleteSetup(ctx context.Context, create func(tx pgx.Tx) error) error
}

var _ Settings = (*config.Store)(nil)

// Options configures a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Settings Settings
	Sessions *auth.Sessions
	Log      *slog.Logger

	// PublicServerURL is the externally reachable origin; passkey links
	// point at its /enroll page.
	PublicServerURL string
	// Production turns off the development setup-token bypass. Only a
	// development server on a loopback PublicServerURL without SetupToken
	// skips the token.
	Production bool
	// SetupToken is ALLOY_SETUP_TOKEN, or "" to generate one at startup.
	SetupToken string

	// SyncAvatar, when set, copies a provider avatar to an account that has
	// none. It runs on OIDC sign-up, sign-in of a linked identity and
	// linking, after the account writes, and must handle its own errors: a
	// failed avatar never fails a sign-in. The callee checks whether the
	// account still has no avatar, guards the URL against private addresses,
	// downloads and stores it.
	SyncAvatar func(ctx context.Context, userID, avatarURL string)

	// WakeChallengeExpiry, when set, runs after every auth_challenge insert
	// so the expiry sweeper can schedule the new deadline.
	WakeChallengeExpiry func()

	// OnDisabledChange, when set, runs after a commit that disables or
	// reactivates an account (by its owner, by an administrator, or as the
	// start of deletion). A disabled author's clips leave the public
	// listings, so the server drops its cached clip counts here.
	OnDisabledChange func()
}

// Service is the identity domain. It is safe for concurrent use.
type Service struct {
	pool     *pgxpool.Pool
	settings Settings
	sessions *auth.Sessions
	log      *slog.Logger

	publicServerURL string
	syncAvatar      func(ctx context.Context, userID, avatarURL string)
	wakeChallenges  func()
	onDisabled      func()
	setup           setupToken
	deletions       *DeletionState

	// adminAccess is the admin-access lock: a one-slot semaphore, so a
	// waiter can give up when its request is cancelled.
	adminAccess chan struct{}
	now         func() time.Time
}

// New builds the service. It generates the setup token when none is
// configured, so call it once at startup.
func New(opts Options) *Service {
	log := opts.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{
		pool:            opts.Pool,
		settings:        opts.Settings,
		sessions:        opts.Sessions,
		log:             log.With("scope", "identity"),
		publicServerURL: opts.PublicServerURL,
		syncAvatar:      opts.SyncAvatar,
		wakeChallenges:  opts.WakeChallengeExpiry,
		onDisabled:      opts.OnDisabledChange,
		setup:           newSetupToken(opts.SetupToken, opts.Production, opts.PublicServerURL),
		adminAccess:     make(chan struct{}, 1),
		deletions:       NewDeletionState(),
		now:             time.Now,
	}
}

// Deletions is shared with account cleanup and upload initiation.
func (s *Service) Deletions() *DeletionState { return s.deletions }

// WithAdminAccess runs fn holding the admin-access lock. The lock serialises
// every change that can take away the last admin's access or create the
// first admin: role and status changes, removing a sign-in method, sign-in
// config saves, and first-admin setup. One process serves every request, so
// an in-process lock covers them all.
//
// The admin config handler holds it around config.Store.UpdateAuth and
// ReplaceOIDC with LockoutCheck as their check. The lock is not reentrant:
// fn must not call anything in this package that takes it again (the
// account-state, sign-in method and setup functions do).
func (s *Service) WithAdminAccess(ctx context.Context, fn func() error) error {
	select {
	case s.adminAccess <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.adminAccess }()
	return fn()
}

// adminAccessTx runs fn in a transaction under the admin-access lock.
func (s *Service) adminAccessTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return s.WithAdminAccess(ctx, func() error { return db.Tx(ctx, s.pool, fn) })
}

// The OIDC provider id stored in auth_account.provider_id. There is one
// provider.
const oidcProviderID = "oidc"

// Account statuses.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

func marshalPayload(v any) (string, error) {
	raw, err := json.Marshal(v)
	return string(raw), err
}
