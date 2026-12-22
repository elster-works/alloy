// Package accounts is the account half of the signed-in user's own
// resources: avatar and banner assets, custom color themes, storage usage,
// bulk clip deletion and the clips archive, the OIDC avatar copy, and
// account deletion.
//
// Profile fields, account state and sign-in methods live in identity; this
// package calls it where an account operation needs them.
package accounts

import (
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/oidc"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// Options configures a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Settings *config.Store
	Storage  *storage.Storage
	Media    *media.Tools
	Identity *identity.Service
	Uploads  *uploads.Service
	// Avatars downloads provider avatars for SyncAvatar; nil turns
	// the sync off.
	Avatars *oidc.AvatarFetcher
	// TempDir holds spooled uploads and transformed images; "" is the
	// system temporary directory.
	TempDir string
	Log     *slog.Logger
}

// Service handles account operations. It shares the identity service's
// deletion state with upload and reactivation requests.
type Service struct {
	deps Options
}

func New(opts Options) *Service {
	if opts.Log == nil {
		opts.Log = logx.Discard()
	}
	opts.Log = opts.Log.With("scope", "accounts")
	if opts.TempDir == "" {
		opts.TempDir = os.TempDir()
	}
	return &Service{deps: opts}
}
