// Package uploads is the clip upload lifecycle: creating a pending clip with
// its upload ticket, the resumable part protocol, completion, cancellation,
// finalize and fail, the expiry worker that cleans abandoned uploads, and the
// two in-request media edits on ready clips (poster pick and screenshot
// replacement).
//
// Two gates order the work on one clip. The media queue's "media stopped"
// gate (MediaQueue.WithClipMediaStopped) is always taken outside the upload
// activity gate (Activity.Exclusive), never the other way round. Taking it
// cancels a running encode, so a caller checks that the clip may change
// before it does, and again inside. A pending clip never has a run, and every
// way out of that state takes the activity gate, so work on pending uploads
// needs that gate alone.
package uploads

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/work"
)

// MediaQueue is the worker shared by uploads and later clip edits.
type MediaQueue interface {
	Wake()
	// WithClipMediaStopped cancels the current run and keeps new ones
	// from starting until fn returns.
	WithClipMediaStopped(ctx context.Context, clipID string, fn func() error) error
}

// Options are the dependencies of a Service.
type Options struct {
	Pool    *pgxpool.Pool
	Storage *storage.Storage
	Config  *config.Store
	Games   *games.Service
	Hub     *clips.Hub
	Tools   *media.Tools
	Media   MediaQueue
	// Activity also gates media commits. Nil creates an independent gate.
	Activity *Activity
	// Deletions prevents creating new clips during account cleanup.
	Deletions *identity.DeletionState
	Logger    *slog.Logger
}

// Service runs the upload lifecycle. Build one per process with New; the
// composition root starts and stops its expiry worker with Start and Stop.
type Service struct {
	deps       Options
	expiry     *work.SerialWorker
	posterWork *media.KeyedWork[*mediaEdit]
}

// New builds the service. The expiry worker does not run until Start.
func New(opts Options) *Service {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	if opts.Activity == nil {
		opts.Activity = new(Activity)
	}
	opts.Logger = log.With("scope", "uploads")
	s := &Service{
		deps: opts,
		// A poster grab runs ffmpeg in the request, outside the media
		// worker and its concurrency, so at most two run at a time across
		// requests, with a short queue behind them.
		posterWork: media.NewKeyedWork[*mediaEdit](posterConcurrency, posterMaxWaiting),
	}
	s.expiry = newExpiryWorker(s, log.With("scope", "upload-expiry"))
	return s
}

// Start starts the upload expiry worker. Its first pass runs at once and
// recovers every deadline that passed while the process was down.
func (s *Service) Start() { s.expiry.Start() }

// Stop stops the upload expiry worker and waits for its current pass.
func (s *Service) Stop() { s.expiry.Stop() }

// WakeExpiry asks the expiry worker to look for due uploads now.
func (s *Service) WakeExpiry() { s.expiry.Wake() }

// withClipLocks stops media work and uploads on the clip for the rest of fn,
// so a row read inside it cannot be changed underneath by either.
func (s *Service) withClipLocks(ctx context.Context, clipID string, fn func() error) error {
	return s.deps.Media.WithClipMediaStopped(ctx, clipID, func() error {
		return s.deps.Activity.Exclusive(clipID, fn)
	})
}
