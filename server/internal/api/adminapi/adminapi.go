// Package adminapi serves the admin operations on games and runtime config,
// the transcoding capability probe, the game classifier's status, and the
// public instance metadata, sign-in config and login backdrops.
//
// Users, invites, passkey links and webhooks are other packages' routes.
package adminapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/ml"
)

// API holds the handlers.
type API struct {
	Clips    *clips.Store
	Config   *config.Store
	Sessions *auth.Sessions
	Games    *games.Service
	Media    *media.Tools
	Logger   *slog.Logger

	// Version is the application version getInstance and /.well-known/funkbild
	// report (the informational SemVer of the build).
	Version string

	// PublicServerURL is env.PublicServerURL; /.well-known/funkbild builds its
	// absolute endpoints from its origin.
	PublicServerURL string

	// Classifier calls funkbild-ml for getAdminGameIdentificationStatus, at the
	// URL and for the model the config holds at that moment. Required.
	Classifier *ml.Client

	// WithAdminAccess runs fn holding the admin-access lock, which
	// serialises everything that can take away the last admin's access
	// (identity.Service.WithAdminAccess). The sign-in settings and OIDC saves
	// hold it around validation, the lockout check and the write. Required.
	WithAdminAccess func(ctx context.Context, fn func() error) error
	// Lockout refuses a sign-in state in which no active admin could sign in
	// (identity.Service.LockoutCheck). Required.
	Lockout config.LockoutCheck
	// TranscodingHook runs inside the transcoding settings save; the media
	// queue bumps its encode generation there. Nil saves without it.
	TranscodingHook config.TranscodingHook

	// PublicAuthConfig builds the public sign-in configuration
	// (identity.Service.PublicAuthConfig), the one source shared with the app
	// shell.
	PublicAuthConfig func() identity.PublicAuthConfig

	// TempDir holds uploads while they are checked and processed; "" uses
	// the system temporary directory.
	TempDir string
}

// Register adds getInstance and the admin game, config, transcoding and
// game identification operations.
func (a API) Register(r *httpx.Router) {
	if a.WithAdminAccess == nil || a.Lockout == nil || a.Classifier == nil || a.PublicAuthConfig == nil {
		panic("adminapi: WithAdminAccess, Lockout, Classifier and PublicAuthConfig are required")
	}
	if a.Logger == nil {
		a.Logger = slog.Default()
	}
	a.Logger = a.Logger.With("scope", "admin")

	backdropsLimit := httpx.NewRateLimiter(time.Minute, 60).Limit(a.Sessions.ClientIP)
	r.Mount("GET /.well-known/funkbild", a.getWellKnown)
	r.Handle("getInstance", http.MethodGet, "/instance", a.getInstance)
	r.Handle("getPublicAuthConfig", http.MethodGet, "/instance/auth", a.getPublicAuthConfig)
	r.Handle("listLoginBackdrops", http.MethodGet, "/instance/login-backdrops", a.listLoginBackdrops, httpx.Use(backdropsLimit))

	gamesManage := httpx.Use(a.Sessions.RequirePerm(auth.PermGamesManage))
	instanceManage := httpx.Use(a.Sessions.RequirePerm(auth.PermInstanceManage))
	// Upload routes bound their bodies themselves, at a limit read per
	// request so an admin change applies without a restart.
	unbounded := httpx.MaxBody(0)

	r.Handle("listAdminGames", http.MethodGet, "/admin/games", a.listGames, gamesManage)
	r.Handle("createAdminGame", http.MethodPost, "/admin/games", a.createGame, gamesManage, unbounded)
	r.Handle("updateAdminGame", http.MethodPatch, "/admin/games/{gameId}", httpx.WithUUID("gameId", a.updateGame), gamesManage)
	r.Handle("deleteAdminGame", http.MethodDelete, "/admin/games/{gameId}", httpx.WithUUID("gameId", a.deleteGame), gamesManage)
	r.Handle("listAdminGameArtwork", http.MethodGet, "/admin/games/{gameId}/artwork", httpx.WithUUID("gameId", a.listGameArtwork), gamesManage)
	r.Handle("replaceAdminGameAsset", http.MethodPut, "/admin/games/{gameId}/assets/{role}", withGameAsset(a.replaceGameAsset), gamesManage, unbounded)
	r.Handle("deleteAdminGameAsset", http.MethodDelete, "/admin/games/{gameId}/assets/{role}", withGameAsset(a.deleteGameAsset), gamesManage)

	settings := a.Config
	r.Handle("getAdminConfig", http.MethodGet, "/admin/config", a.getConfig, instanceManage)
	r.Handle("replaceAdminUploadLimits", http.MethodPut, "/admin/config/upload-limits", saveConfig(settings.ReplaceUploadLimits), instanceManage)
	r.Handle("replaceAdminLimits", http.MethodPut, "/admin/config/limits", saveConfig(settings.ReplaceLimits), instanceManage)
	r.Handle("updateAdminAuthConfig", http.MethodPatch, "/admin/config/auth", saveSignInConfig(&a, settings.UpdateAuth), instanceManage)
	// The provider decides who signs in and which groups they join, so
	// pointing it elsewhere needs the permissions of a full admin.
	r.Handle("replaceAdminOidcConfig", http.MethodPut, "/admin/config/oidc", saveSignInConfig(&a, settings.ReplaceOIDC),
		instanceManage, httpx.Use(a.Sessions.RequirePerm(auth.PermUsersManage)))
	r.Handle("updateAdminAppearanceConfig", http.MethodPatch, "/admin/config/appearance", saveConfig(settings.UpdateAppearance), instanceManage)
	r.Handle("updateAdminTranscodingConfig", http.MethodPatch, "/admin/config/transcoding", saveConfig(a.updateTranscoding), instanceManage)
	r.Handle("updateAdminGameIdentificationConfig", http.MethodPatch, "/admin/config/game-identification", saveConfig(settings.UpdateGameIdentification), instanceManage)
	r.Handle("getAdminGameIdentificationStatus", http.MethodGet, "/admin/game-identification/status", a.getGameIdentificationStatus, instanceManage)
	r.Handle("getAdminTranscodingCapabilities", http.MethodGet, "/admin/transcoding/capabilities", a.getTranscodingCapabilities, instanceManage)
}
