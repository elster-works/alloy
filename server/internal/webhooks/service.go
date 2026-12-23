// Package webhooks owns outgoing webhooks: the admin-managed webhook table,
// the clip.published delivery ledger and outbox, building and signing what
// is sent, and the worker that delivers queued announcements with retries.
package webhooks

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
	"github.com/elster-works/funkbild/server/internal/work"
)

// Delivery policy from the webhook contract.
const (
	MaxAttempts   = 5
	retryBackoff  = 30 * time.Second
	minRetryAfter = time.Second
	maxRetryAfter = 15 * time.Minute
	// lastErrorMaxChars bounds the error stored for a failed delivery.
	lastErrorMaxChars = 500
)

// Options configures a Service. Only Pool and PublicServerURL are required.
type Options struct {
	Pool *pgxpool.Pool
	// PublicServerURL is the instance origin the envelope's URLs use.
	PublicServerURL string
	Log             *slog.Logger

	Now            func() time.Time
	RequestTimeout time.Duration
}

// Service is the webhook subsystem. Construct it with New, Start it with the
// server and Stop it on shutdown. It is safe for concurrent use.
type Service struct {
	pool   *pgxpool.Pool
	origin string
	log    *slog.Logger
	now    func() time.Time
	sender *Sender
	worker *work.SerialWorker

	// pendingRecord holds an outcome whose DB write failed, retried with
	// backpressure before sending another delivery. Only the worker uses it.
	pendingRecord *outcome
}

// New builds a stopped service.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	s := &Service{
		pool:   opts.Pool,
		origin: linkpreview.Origin(opts.PublicServerURL),
		log:    opts.Log.With("scope", "webhooks"),
		now:    opts.Now,
		sender: NewSender(opts.RequestTimeout, opts.Now),
	}
	s.worker = work.NewSerialWorker(work.SerialWorkerOptions{
		ReconcileInterval: time.Minute,
		RunOne:            s.deliverNextPending,
		OnError: func(err error) {
			s.log.Error("webhook outbox worker failed", "err", err)
		},
	})
	return s
}

// Start begins delivering queued announcements.
func (s *Service) Start() { s.worker.Start() }

// Stop stops the worker. A delivery in flight finishes and is recorded
// first: once a request is out, its result must be recorded or a restart
// resends the message.
func (s *Service) Stop() { s.worker.Stop() }
