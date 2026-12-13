// Package adminapi serves the admin operations on games and runtime config,
// the transcoding capability probe, the game classifier's status, and the
// public instance metadata (getInstance, and the auth-tagged
// getPublicAuthConfig and listLoginBackdrops through RegisterInstanceAuth).
//
// Users, invites, passkey links and webhooks are other packages' routes.
package adminapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/api/adminapi/admingames"
	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/ml"
	"github.com/zekurio/alloy/server/internal/storage"
)

// Deps are what the handlers need.
type Deps struct {
	Pool     *pgxpool.Pool
	Config   *config.Store
	Sessions *auth.Sessions
	Games    *games.Service
	Storage  *storage.Storage
	Media    *media.Tools
	Logger   *slog.Logger

	// Version is the application version getInstance and /.well-known/alloy
	// report (the informational SemVer of the build).
	Version string

	// PublicServerURL is env.PublicServerURL; /.well-known/alloy builds its
	// absolute endpoints from its origin.
	PublicServerURL string

	// Classifier calls alloy-ml for getAdminGameIdentificationStatus, at the
	// URL and for the model the config holds at that moment. Required.
	Classifier *ml.Client

	// WithAdminAccess runs fn holding the admin-access lock, which
	// serialises everything that can take away the last admin's access
	// (identity.Service.WithAdminAccess). The sign-in settings and OIDC saves
	// hold it around validation, the lockout check and the write. Required.
	WithAdminAccess func(ctx context.Context, fn func() error) error
	// Lockout refuses a sign-in state in which no active admin could sign in
	// (identity.Service.LockoutCheck()). Required.
	Lockout config.LockoutCheck
	// TranscodingHook runs inside the transcoding settings save; the media
	// queue bumps its encode generation there. Nil saves without it.
	TranscodingHook config.TranscodingHook

	// PublicAuthConfig builds the public sign-in configuration
	// (identity.Service.PublicAuthConfig), the one source shared with the app
	// shell. Needed only by RegisterInstanceAuth.
	PublicAuthConfig func() any

	// TempDir holds uploads while they are checked and processed; "" uses
	// the system temporary directory.
	TempDir string
}

// API holds the handlers.
type API struct {
	deps    Deps
	uploads *admingames.Store
	log     *slog.Logger
}

// New builds the handlers. It panics when a required dependency is missing,
// since that is a wiring bug.
func New(deps Deps) *API {
	if deps.WithAdminAccess == nil || deps.Lockout == nil || deps.Classifier == nil {
		panic("adminapi: WithAdminAccess, Lockout and Classifier are required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &API{
		deps: deps,
		uploads: admingames.New(admingames.Options{
			Pool:    deps.Pool,
			Games:   deps.Games,
			Storage: deps.Storage,
			Media:   deps.Media,
			TempDir: deps.TempDir,
			Logger:  deps.Logger,
		}),
		log: deps.Logger.With("scope", "admin"),
	}
}

// Register adds getInstance and the admin game, config, transcoding and
// game identification operations.
func (a *API) Register(r *httpx.Router) {
	r.Mount("GET /.well-known/alloy", a.getWellKnown)
	r.Handle("getInstance", http.MethodGet, "/instance", a.getInstance)

	admin := httpx.Use(a.deps.Sessions.RequireAdmin())
	// Upload routes bound their bodies themselves, at a limit read per
	// request so an admin change applies without a restart.
	unbounded := httpx.MaxBody(0)

	r.Handle("listAdminGames", http.MethodGet, "/admin/games", a.listGames, admin)
	r.Handle("createAdminGame", http.MethodPost, "/admin/games", a.createGame, admin, unbounded)
	r.Handle("updateAdminGame", http.MethodPatch, "/admin/games/{gameId}", a.updateGame, admin)
	r.Handle("deleteAdminGame", http.MethodDelete, "/admin/games/{gameId}", a.deleteGame, admin)
	r.Handle("listAdminGameArtwork", http.MethodGet, "/admin/games/{gameId}/artwork", a.listGameArtwork, admin)
	r.Handle("replaceAdminGameAsset", http.MethodPut, "/admin/games/{gameId}/assets/{role}", a.replaceGameAsset, admin, unbounded)
	r.Handle("deleteAdminGameAsset", http.MethodDelete, "/admin/games/{gameId}/assets/{role}", a.deleteGameAsset, admin)

	r.Handle("getAdminConfig", http.MethodGet, "/admin/config", a.getConfig, admin)
	r.Handle("replaceAdminUploadLimits", http.MethodPut, "/admin/config/upload-limits", a.replaceUploadLimits, admin)
	r.Handle("replaceAdminLimits", http.MethodPut, "/admin/config/limits", a.replaceLimits, admin)
	r.Handle("updateAdminAuthConfig", http.MethodPatch, "/admin/config/auth", a.updateAuthConfig, admin)
	r.Handle("replaceAdminOidcConfig", http.MethodPut, "/admin/config/oidc", a.replaceOIDCConfig, admin)
	r.Handle("updateAdminAppearanceConfig", http.MethodPatch, "/admin/config/appearance", a.updateAppearanceConfig, admin)
	r.Handle("updateAdminTranscodingConfig", http.MethodPatch, "/admin/config/transcoding", a.updateTranscodingConfig, admin)
	r.Handle("updateAdminGameIdentificationConfig", http.MethodPatch, "/admin/config/game-identification", a.updateGameIdentificationConfig, admin)
	r.Handle("getAdminGameIdentificationStatus", http.MethodGet, "/admin/game-identification/status", a.getGameIdentificationStatus, admin)
	r.Handle("getAdminTranscodingCapabilities", http.MethodGet, "/admin/transcoding/capabilities", a.getTranscodingCapabilities, admin)
}

// RegisterInstanceAuth adds the two public, auth-tagged instance reads:
// getPublicAuthConfig and listLoginBackdrops. They are separate from
// Register so the composition root can leave them to another package.
func (a *API) RegisterInstanceAuth(r *httpx.Router) {
	if a.deps.PublicAuthConfig == nil {
		panic("adminapi: RegisterInstanceAuth needs PublicAuthConfig")
	}
	r.Handle("getPublicAuthConfig", http.MethodGet, "/instance/auth", a.getPublicAuthConfig)
	r.Handle("listLoginBackdrops", http.MethodGet, "/instance/login-backdrops", a.listLoginBackdrops)
}
