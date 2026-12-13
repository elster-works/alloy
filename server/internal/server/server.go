// Package server is the composition root: it builds every subsystem from the
// environment, registers the API routes, and runs the HTTP server and the
// background workers until shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/accounts"
	"github.com/zekurio/alloy/server/internal/api/adminapi"
	"github.com/zekurio/alloy/server/internal/api/adminusersapi"
	"github.com/zekurio/alloy/server/internal/api/authapi"
	"github.com/zekurio/alloy/server/internal/api/clipsapi"
	"github.com/zekurio/alloy/server/internal/api/discoveryapi"
	"github.com/zekurio/alloy/server/internal/api/meapi"
	"github.com/zekurio/alloy/server/internal/api/mediaapi"
	"github.com/zekurio/alloy/server/internal/api/securityapi"
	"github.com/zekurio/alloy/server/internal/api/uploadsapi"
	"github.com/zekurio/alloy/server/internal/api/webhooksapi"
	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clipops"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/env"
	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/mediaqueue"
	"github.com/zekurio/alloy/server/internal/ml"
	"github.com/zekurio/alloy/server/internal/oidc"
	"github.com/zekurio/alloy/server/internal/profiles"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/uploads"
	"github.com/zekurio/alloy/server/internal/web"
	"github.com/zekurio/alloy/server/internal/webauthn"
	"github.com/zekurio/alloy/server/internal/webhooks"
	"github.com/zekurio/alloy/server/internal/work"
	"github.com/zekurio/alloy/server/migrations"
)

// APIPrefix is the base path of every versioned operation.
const APIPrefix = "/api/v1"

// Version is the release the binary was built from. The build sets it with
// -ldflags "-X .../internal/server.Version=<version>".
var Version = "dev"

// steamGridDBBaseURL replaces the SteamGridDB API base when set. Only tests
// set it, so the whole app never reaches the real service.
var steamGridDBBaseURL string

// App holds the long-lived subsystems.
type App struct {
	Env      *env.Env
	Log      *slog.Logger
	DB       *pgxpool.Pool
	Sessions *auth.Sessions
	Router   *httpx.Router

	Config   *config.Store
	Storage  *storage.Storage
	Media    *media.Tools
	Clips    *clips.Store
	Hub      *clips.Hub
	Games    *games.Service
	Identity *identity.Service
	Accounts *accounts.Service
	Webhooks *webhooks.Service
	Uploads  *uploads.Service
	Queue    *mediaqueue.Queue
	ClipOps  *clipops.Service
	Profiles *profiles.Service

	challengeExpiry  *work.SerialWorker
	sessionExpiry    *work.SerialWorker
	accountDeletions *work.SerialWorker

	// shutdown is closed when shutdown begins, so long-lived responses
	// (event streams) end at once instead of holding the grace period.
	shutdown     chan struct{}
	shutdownOnce sync.Once
	started      bool
	owner        *ownership
}

// New connects to the database, applies migrations, and builds the app.
// Nothing runs in the background until Start.
func New(ctx context.Context, e *env.Env, log *slog.Logger) (*App, error) {
	owner, err := acquire(ctx, e)
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			owner.close()
		}
	}()
	applied, err := db.Migrate(ctx, owner.conn, migrations.FS)
	if err != nil {
		return nil, err
	}
	for _, tag := range applied {
		log.Info("applied migration " + tag)
	}

	pool, err := db.Open(ctx, e.DatabaseURL, e.DBPoolMax)
	if err != nil {
		return nil, err
	}
	app := &App{owner: owner, Env: e, Log: log, DB: pool, shutdown: make(chan struct{})}
	if err := app.build(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	ready = true
	return app, nil
}

func (a *App) scoped(scope string) *slog.Logger { return a.Log.With("scope", scope) }

func (a *App) build(ctx context.Context) error {
	e, pool := a.Env, a.DB
	var err error

	if a.Config, err = config.Load(ctx, pool, e, a.scoped("config")); err != nil {
		return err
	}
	ips := httpx.NewClientIPResolver(e.TrustedProxies, a.scoped("server"))
	secureCookies := e.Production || strings.HasPrefix(e.PublicServerURL, "https:")
	a.Sessions = auth.NewSessions(pool, ips, secureCookies)
	rateLimits := auth.NewRateLimits(a.Sessions)

	if a.Storage, err = storage.New(e.Storage, pool, a.scoped("storage")); err != nil {
		return err
	}
	a.Media = media.NewTools(e.Transcode)
	a.Clips = clips.NewStore(pool)
	a.Hub = clips.NewHub(pool, a.scoped("events"))

	a.Games = games.New(games.Options{
		Pool:        pool,
		SteamGridDB: games.NewClient(games.ClientOptions{APIKey: e.SteamGridDBAPIKey, BaseURL: steamGridDBBaseURL}),
		BlurHash: func(ctx context.Context, imageURL string) (string, error) {
			return a.Media.RemoteImageBlurHash(ctx, imageURL, "game artwork")
		},
		Deletions: games.DeletionQueueFuncs{
			EnqueueFunc: a.enqueueGameAssetDeletions,
			WakeFunc:    a.Storage.Deletions.Wake,
		},
		Logger: a.scoped("games"),
	})

	a.Webhooks = webhooks.New(webhooks.Options{
		Pool:            pool,
		PublicServerURL: e.PublicServerURL,
		Log:             a.scoped("webhooks"),
	})

	authLog := a.scoped("auth")
	a.challengeExpiry = webauthn.NewChallengeExpiryWorker(pool, func(err error) {
		authLog.Error("challenge expiry failed", "error", err)
	})
	a.sessionExpiry = auth.NewSessionExpiryWorker(pool, func(err error) {
		authLog.Error("session expiry failed", "error", err)
	})
	challenges := webauthn.NewChallenges(a.challengeExpiry.Wake)

	a.Identity = identity.New(identity.Options{
		Pool:                pool,
		Settings:            a.Config,
		Sessions:            a.Sessions,
		Log:                 authLog,
		PublicServerURL:     e.PublicServerURL,
		Production:          e.Production,
		SetupToken:          e.SetupToken,
		WakeChallengeExpiry: a.challengeExpiry.Wake,
		// The account service is built later (it needs identity); by the
		// time anyone signs in it exists.
		SyncAvatar: func(ctx context.Context, userID, avatarURL string) {
			a.Accounts.AvatarSyncer()(ctx, userID, avatarURL)
		},
	})

	// The upload service and the media queue need each other: uploads ask
	// the queue to process a finalized clip, and the queue pauses a clip's
	// uploads while it commits. The adapter is filled once both exist.
	queue := &uploadQueue{}
	a.Uploads = uploads.New(uploads.Options{
		Pool:     pool,
		Storage:  a.Storage,
		Config:   a.Config,
		Games:    a.Games,
		Hub:      a.Hub,
		Tools:    a.Media,
		Media:    queue,
		Accounts: deletionState{app: a},
		Logger:   a.scoped("uploads"),
	})
	a.Queue = mediaqueue.New(mediaqueue.Deps{
		Pool:     pool,
		Storage:  a.Storage,
		Tools:    a.Media,
		Config:   a.Config,
		Hub:      a.Hub,
		Uploads:  a.Uploads,
		Webhooks: a.Webhooks,
		Log:      a.scoped("media"),
	})
	queue.queue = a.Queue

	a.ClipOps = clipops.New(clipops.Deps{
		Pool:     pool,
		Storage:  a.Storage,
		Games:    a.Games,
		Hub:      a.Hub,
		Media:    a.Queue,
		Uploads:  a.Uploads,
		Webhooks: a.Webhooks,
		Log:      a.scoped("clips"),
	})
	a.Accounts = accounts.New(accounts.Options{
		Pool:     pool,
		Settings: a.Config,
		Storage:  a.Storage,
		Media:    a.Media,
		Identity: a.Identity,
		Clips: accounts.ClipDeleterFunc(func(ctx context.Context, clipID string) (bool, error) {
			return a.Uploads.DeleteClipRowAndAssets(ctx, clipID, uploads.DeleteOptions{})
		}),
		Avatars: oidc.NewAvatarFetcher(e.OAuthAvatarAllowPrivateURLs),
		Log:     a.scoped("accounts"),
	})
	a.accountDeletions = a.Accounts.DeletionWorker()
	a.Profiles = profiles.New(profiles.Options{
		Pool:   pool,
		Clips:  a.Clips,
		Games:  a.Games,
		Logger: a.scoped("discovery"),
	})

	a.Router = httpx.NewRouter(APIPrefix)
	a.Router.Mount("GET /health", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"status": "ok"})
	})

	// One client for the process: the classifier's URL and model are admin
	// settings each request reads for itself.
	classifier := ml.NewClient(ml.Options{PredictTimeout: e.MLTimeout})
	adminapi.New(adminapi.Deps{
		Pool:             pool,
		Config:           a.Config,
		Sessions:         a.Sessions,
		Games:            a.Games,
		Storage:          a.Storage,
		Media:            a.Media,
		Classifier:       classifier,
		Logger:           a.scoped("admin"),
		Version:          Version,
		PublicServerURL:  e.PublicServerURL,
		WithAdminAccess:  a.Identity.WithAdminAccess,
		Lockout:          a.Identity.LockoutCheck(),
		TranscodingHook:  mediaqueue.TranscodingHook,
		PublicAuthConfig: func() any { return a.Identity.PublicAuthConfig() },
	}).Register(a.Router)

	webhooksapi.New(webhooksapi.Deps{Sessions: a.Sessions, Webhooks: a.Webhooks}).Register(a.Router)
	discoveryapi.New(discoveryapi.Deps{
		Config:     a.Config,
		Sessions:   a.Sessions,
		Games:      a.Games,
		Profiles:   a.Profiles,
		Classifier: classifier,
		Logger:     a.scoped("discovery"),
	}).Register(a.Router)
	mediaapi.New(mediaapi.Deps{
		Clips:           a.Clips,
		Storage:         a.Storage,
		Sessions:        a.Sessions,
		Config:          a.Config,
		PublicServerURL: e.PublicServerURL,
	}).Register(a.Router)
	clipsapi.New(clipsapi.Deps{
		Pool:     pool,
		Sessions: a.Sessions,
		Clips:    a.Clips,
		Hub:      a.Hub,
		Ops:      a.ClipOps,
		Shutdown: a.shutdown,
		Log:      a.scoped("clips"),
	}).Register(a.Router)
	uploadsapi.New(uploadsapi.Deps{Sessions: a.Sessions, Uploads: a.Uploads}).Register(a.Router)
	authapi.New(authapi.Deps{
		Pool:            pool,
		Sessions:        a.Sessions,
		RateLimits:      rateLimits,
		Identity:        a.Identity,
		Settings:        a.Config,
		Challenges:      challenges,
		AccountDeletion: deletionState{app: a},
		PublicServerURL: e.PublicServerURL,
		TrustedOrigins:  e.TrustedOrigins,
		Log:             authLog,
	}).Register(a.Router)
	meapi.New(meapi.Deps{
		Sessions:   a.Sessions,
		RateLimits: rateLimits,
		Identity:   a.Identity,
		Accounts:   a.Accounts,
		Log:        a.scoped("accounts"),
	}).Register(a.Router)
	adminusersapi.New(adminusersapi.Deps{
		Pool:     pool,
		Sessions: a.Sessions,
		Identity: a.Identity,
		Accounts: deletionState{app: a},
	}).Register(a.Router)
	securityapi.New(securityapi.Deps{
		Pool:            pool,
		Sessions:        a.Sessions,
		RateLimits:      rateLimits,
		Identity:        a.Identity,
		Challenges:      challenges,
		PublicServerURL: e.PublicServerURL,
		TrustedOrigins:  e.TrustedOrigins,
	}).Register(a.Router)

	site, err := web.New(web.Options{
		Dir:             e.WebDistDir,
		Production:      e.Production,
		PublicServerURL: e.PublicServerURL,
		Clips:           a.Clips,
		Instance:        webInstance{config: a.Config, identity: a.Identity},
		Sessions:        a.Sessions,
	})
	if err != nil {
		return err
	}
	site.Register(a.Router)
	return nil
}

// Start runs the startup checks and the background workers. Call it before
// serving requests.
func (a *App) Start(ctx context.Context) error {
	if err := a.owner.conn.Ping(ctx); err != nil {
		return fmt.Errorf("check database ownership: %w", err)
	}
	a.owner.watch(10 * time.Second)
	if err := a.Identity.CheckSignInConfig(ctx); err != nil {
		return err
	}
	if err := a.Storage.Deletions.Start(ctx); err != nil {
		return err
	}
	a.started = true
	if err := a.Queue.Start(ctx); err != nil {
		return err
	}
	a.Uploads.Start()
	a.Webhooks.Start()
	a.challengeExpiry.Start()
	a.sessionExpiry.Start()
	a.accountDeletions.Start()
	a.Identity.AnnounceSetup()
	return nil
}

// Close stops the workers and releases the app's resources.
func (a *App) Close() {
	a.beginShutdown()
	if a.started {
		a.accountDeletions.Stop()
		// Stopping the media queue waits for ffmpeg to exit
		// and records which objects to delete, which the deletion worker
		// and the database must still be there for.
		a.Queue.Stop()
		a.Uploads.Stop()
		a.Webhooks.Stop()
		a.challengeExpiry.Stop()
		a.sessionExpiry.Stop()
		a.Storage.Deletions.Stop()
	}
	a.Games.Close()
	a.DB.Close()
	a.owner.close()
}

func (a *App) beginShutdown() {
	a.shutdownOnce.Do(func() { close(a.shutdown) })
}

// Handler returns the full HTTP handler: the middleware every request passes
// through, around the route table.
func (a *App) Handler() http.Handler {
	// Observe gives every request the slot that caches its session lookup,
	// so Sessions.Attach is not needed here.
	var handler http.Handler = a.Router
	handler = httpx.PrivateByDefault(handler)
	handler = httpx.CSRF(a.Env.TrustedOrigins, handler)
	handler = httpx.SecureHeaders(handler)
	handler = httpx.CORS(a.Env.TrustedOrigins, handler)
	handler = httpx.ObserveWithTimeouts(a.Log, httpx.DefaultTimeouts, handler)
	return handler
}

// Run reserves the port before any worker can recover jobs or clean files.
func (a *App) Run(ctx context.Context) error {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(a.Env.Port))
	if err != nil {
		return fmt.Errorf("listen on port %d: %w", a.Env.Port, err)
	}
	if err := a.Start(ctx); err != nil {
		listener.Close()
		return err
	}
	log := a.scoped("server")
	// No ReadTimeout or WriteTimeout: uploads, downloads and event streams
	// legitimately run for minutes. Observe sets per-request deadlines
	// instead that move as bytes flow (httpx.Timeouts): a fixed one for
	// ordinary bodies, a minimum-progress one for uploads and long
	// responses, and a backstop for every other response. ReadHeaderTimeout
	// bounds a client that trickles its headers, MaxHeaderBytes what one
	// can make us buffer (net/http's default is 1 MiB).
	server := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	// Shutdown does not cancel request contexts; event streams watch this
	// channel instead.
	server.RegisterOnShutdown(a.beginShutdown)

	log.Info("listening on " + listener.Addr().String())

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	case err = <-a.owner.lost:
		a.beginShutdown()
		server.Close()
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Warn("forcing shutdown after graceful deadline")
		server.Close() //nolint:errcheck
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// A stopping media run first waits for ffmpeg to exit, then records which of
// its objects to delete; exiting sooner strands them.
const shutdownGrace = 20 * time.Second
