// Package mediaqueue is the clip media queue: the background worker that
// turns an uploaded source into a playable clip (probe, publish the original,
// poster and thumbnail variants, waveform, exact cut for trims, the rendition
// ladder with progress, screenshots, thumbnail backfill), and the
// claim/heartbeat/retry/recovery store behind it.
//
// Durable state lives on the clip row. A request (encode_request_id) asks
// for work; a run claims it by writing its lease (encode_run_id) and renews
// the lease with heartbeats. Every write a run makes is guarded by its
// lease, so a run that lost its clip (a stale-lease takeover, a cancellation)
// can never publish. Encoding runs in ffmpeg children; the run's context
// cancels them.
package mediaqueue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
	"github.com/elster-works/funkbild/server/internal/webhooks"
	"github.com/elster-works/funkbild/server/internal/work"
)

const (
	heartbeatInterval      = 30 * time.Second
	reconciliationInterval = time.Minute
	errorRetry             = 5 * time.Second
)

// attemptsExhaustedReason is a user-visible failure reason.
var attemptsExhaustedReason = fmt.Sprintf(
	"Media processing gave up after %d attempts; the last one stopped without finishing", MaxAttempts)

// Why a run's context was cancelled.
var (
	errShutdown  = errors.New("shutdown")
	errCancel    = errors.New("cancel")
	errLeaseLost = errors.New("lease-lost")
)

// Deps is what the queue needs.
type Deps struct {
	Pool    *pgxpool.Pool
	Storage *storage.Storage
	Tools   *media.Tools
	Config  *config.Store
	Hub     *clips.Hub
	// Uploads is the per-clip upload gate; nil runs the commits ungated
	// (only for tests and setups without uploads).
	Uploads *uploads.Activity
	// Webhooks announces first publishes; nil announces nothing.
	Webhooks webhooks.Publisher
	// Concurrency caps simultaneous runs; 0 uses Tools.Concurrency.
	Concurrency int
	Log         *slog.Logger
}

// snapshot is the generation and the settings that go with it. Runs keep
// the snapshot they started with.
type snapshot struct {
	generation Generation
	settings   media.Settings
}

type activeRun struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// Queue is the clip media worker.
type Queue struct {
	pool        *pgxpool.Pool
	storage     *storage.Storage
	tools       *media.Tools
	config      *config.Store
	hub         *clips.Hub
	uploads     *uploads.Activity
	webhooks    webhooks.Publisher
	concurrency int
	log         *slog.Logger

	scheduler *work.SerialWorker

	mu          sync.Mutex
	active      map[string]*activeRun
	blocked     map[string]int
	snap        *snapshot // set by prepare before the worker starts
	started     bool
	stopping    bool
	stopRefresh func()
	runs        sync.WaitGroup

	// Test hook.
	onStage func(ctx context.Context, clipID, stage string, tier *stageTier)
}

// New builds a stopped queue.
func New(d Deps) *Queue {
	log := d.Log
	if log == nil {
		log = slog.Default()
	}
	concurrency := d.Concurrency
	if concurrency <= 0 {
		concurrency = max(1, d.Tools.Concurrency)
	}
	q := &Queue{
		pool:        d.Pool,
		storage:     d.Storage,
		tools:       d.Tools,
		config:      d.Config,
		hub:         d.Hub,
		uploads:     d.Uploads,
		webhooks:    d.Webhooks,
		concurrency: concurrency,
		log:         log.With("scope", "media-worker"),
		active:      map[string]*activeRun{},
		blocked:     map[string]int{},
	}
	q.scheduler = work.NewSerialWorker(work.SerialWorkerOptions{
		ReconcileInterval: reconciliationInterval,
		ErrorRetry:        errorRetry,
		RunOne:            q.pump,
		OnError:           func(err error) { q.log.Error("media pump failed", "err", err) },
	})
	return q
}

func (q *Queue) prepare(ctx context.Context) error {
	if err := q.storage.ClearMediaWorkDirs(); err != nil {
		return fmt.Errorf("clear media work dirs: %w", err)
	}
	interrupted, err := recoverClipMediaWork(ctx, q.pool)
	if err != nil {
		return fmt.Errorf("recover media work: %w", err)
	}
	for _, run := range interrupted {
		q.log.Warn(fmt.Sprintf("media run was interrupted on attempt %d; requeued to start in %ds",
			run.attempt, int(run.retryDelay.Round(time.Second)/time.Second)),
			"clip", run.clipID, "run", run.runID)
	}
	snap, err := q.synchronize(ctx)
	if err != nil {
		return fmt.Errorf("synchronize media generation: %w", err)
	}
	q.snap = snap
	return nil
}

// Start clears the scratch a killed process left, requeues the runs it left
// behind, synchronizes the encode generation with the current settings and
// starts the worker. Call it before the server takes requests.
func (q *Queue) Start(ctx context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return nil
	}
	if err := q.prepare(ctx); err != nil {
		return err
	}
	q.started = true
	q.stopping = false

	refresh := work.NewSerialWorker(work.SerialWorkerOptions{
		ErrorRetry: errorRetry,
		RunOne:     q.refresh,
		OnError:    func(err error) { q.log.Error("failed to refresh media generation", "err", err) },
	})
	refresh.Start()
	unsubscribe := q.config.Subscribe(func(section config.Section) {
		if section == config.SectionTranscoding {
			refresh.Wake()
		}
	})
	q.stopRefresh = func() {
		unsubscribe()
		refresh.Stop()
	}
	q.scheduler.Start()
	return nil
}

// Stop cancels the runs in progress, releasing their claims for the next
// start, and waits for them and the worker to finish.
func (q *Queue) Stop() {
	q.mu.Lock()
	if !q.started || q.stopping {
		q.mu.Unlock()
		return
	}
	q.stopping = true
	for _, run := range q.active {
		run.cancel(errShutdown)
	}
	q.mu.Unlock()

	q.stopRefresh()
	q.scheduler.Stop()
	q.runs.Wait()

	q.mu.Lock()
	q.started = false
	q.stopping = false
	q.mu.Unlock()
}

// Wake asks the worker to look for work now. Call it after the transaction
// that requested media work commits.
func (q *Queue) Wake() { q.scheduler.Wake() }

// WithClipMediaStopped runs fn while the clip's media processing is held:
// a run in progress is cancelled (its ffmpeg children with it) and its claim
// released without spending the attempt, and no run starts until fn
// returns. Clip mutations that rewrite media columns or delete the clip use
// it. When ctx ends while a run is still stopping, fn does not run.
func (q *Queue) WithClipMediaStopped(ctx context.Context, clipID string, fn func() error) error {
	q.mu.Lock()
	q.blocked[clipID]++
	active := q.active[clipID]
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		if q.blocked[clipID] <= 1 {
			delete(q.blocked, clipID)
		} else {
			q.blocked[clipID]--
		}
		q.mu.Unlock()
		q.Wake()
	}()
	if active != nil {
		active.cancel(errCancel)
		select {
		case <-active.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fn()
}

// synchronize brings the stored generation in line with the current
// settings, read when it runs so rapid A -> B changes cannot replay A after
// B committed its generation.
func (q *Queue) synchronize(ctx context.Context) (*snapshot, error) {
	transcode := q.config.Transcoding()
	generation, err := db.TxValue(ctx, q.pool, func(tx pgx.Tx) (Generation, error) {
		return SynchronizeMediaGeneration(ctx, tx, transcode)
	})
	if err != nil {
		return nil, err
	}
	return &snapshot{generation: generation, settings: Settings(transcode)}, nil
}

func (q *Queue) refresh(ctx context.Context) (work.RunResult, error) {
	snap, err := q.synchronize(ctx)
	if err != nil {
		return work.RunResult{}, err
	}
	q.mu.Lock()
	// Never step back to an older generation.
	if q.snap.generation.Generation <= snap.generation.Generation {
		q.snap = snap
	}
	q.mu.Unlock()
	q.Wake()
	return work.RunResult{}, nil
}

// pump claims runs until the concurrency limit is reached or nothing is due.
func (q *Queue) pump(ctx context.Context) (work.RunResult, error) {
	// Claims and releases complete even when Stop cancels the pump mid-way,
	// so a committed claim is never left without a run or a release.
	bg := context.WithoutCancel(ctx)
	for {
		q.mu.Lock()
		if !q.started || q.stopping || ctx.Err() != nil || len(q.active) >= q.concurrency {
			q.mu.Unlock()
			return work.RunResult{}, nil
		}
		snap := q.snap
		excluded := slices.Collect(maps.Keys(q.blocked))
		excluded = slices.AppendSeq(excluded, maps.Keys(q.active))
		q.mu.Unlock()
		claim, err := claimClipMedia(bg, q.pool, snap.generation, excluded)
		if err != nil {
			return work.RunResult{}, err
		}
		q.mu.Lock()
		if !q.started || q.stopping || ctx.Err() != nil {
			q.mu.Unlock()
			if claim != nil {
				if err := releaseClipMedia(bg, q.pool, claim, shutdownReason); err != nil {
					return work.RunResult{}, err
				}
			}
			return work.RunResult{}, nil
		}
		if claim == nil {
			q.mu.Unlock()
			next, err := nextClipMediaRunAt(ctx, q.pool, excluded)
			return work.RunResult{NextRunAt: next}, err
		}
		if q.blocked[claim.ID] > 0 {
			blocked := slices.Collect(maps.Keys(q.blocked))
			q.mu.Unlock()
			if err := releaseClipMedia(bg, q.pool, claim, cancellationReason); err != nil {
				return work.RunResult{}, err
			}
			next, err := nextClipMediaRunAt(ctx, q.pool, blocked)
			return work.RunResult{NextRunAt: next}, err
		}
		q.startRunLocked(claim, snap)
		q.mu.Unlock()
	}
}

// startRunLocked starts a run; q.mu is held.
func (q *Queue) startRunLocked(claim *Claim, snap *snapshot) {
	// The queue bounds its runs itself (Concurrency), so its image steps
	// skip the request-facing image limiter: a burst of avatar uploads must
	// neither fail a clip's run with ErrBusy nor hold up its transcode.
	ctx, cancel := context.WithCancelCause(media.WithoutImageLimit(context.Background()))
	run := &activeRun{cancel: cancel, done: make(chan struct{})}
	q.active[claim.ID] = run
	q.runs.Go(func() {
		defer func() {
			cancel(nil)
			q.mu.Lock()
			delete(q.active, claim.ID)
			q.mu.Unlock()
			close(run.done)
			q.Wake()
		}()
		defer func() {
			if r := recover(); r != nil {
				q.log.Error("media run panicked", "clip", claim.ID, "run", claim.RunID, "panic", r)
			}
		}()
		q.processRun(ctx, cancel, claim, snap)
	})
}

func (q *Queue) processRun(ctx context.Context, cancel context.CancelCauseFunc, claim *Claim, snap *snapshot) {
	log := q.log.With("clip", claim.ID, "run", claim.RunID)
	stopHeartbeat := q.startHeartbeat(ctx, cancel, claim, log)
	defer stopHeartbeat()
	// Bookkeeping after an abort must still reach the database.
	bg := context.WithoutCancel(ctx)

	act := actionFor(claim, snap)
	var err error
	if act == actionProbeHDR && claim.Attempt <= MaxAttempts {
		err = q.identifyLegacyHDR(ctx, claim)
		if err == nil {
			act = actionFor(claim, snap)
		}
	}
	switch {
	case act == actionProbeHDR && err != nil:
		// The probe failed. Use the same retry path as an encode.
	case act == actionSkip || act == actionQuarantine:
		_, err = completeClipMediaWithoutPipeline(ctx, q.pool, claim, act == actionQuarantine)
	case claim.Attempt > MaxAttempts:
		// The previous attempt never reported back: the process died or the
		// run stalled until its lease expired. Running it again could take
		// the server down with it once more.
		log.Warn(attemptsExhaustedReason)
		err = q.failRun(bg, claim, snap, act, attemptsExhaustedReason)
	case act == actionLadder:
		err = q.runLadderUpdate(ctx, claim, snap.settings)
	case act == actionThumbnail:
		err = q.runThumbnailBackfill(ctx, claim)
	default:
		err = q.runMediaProcessing(ctx, claim, snap.settings)
	}

	var reason string
	if err != nil {
		reason = cmp.Or(strings.TrimSpace(err.Error()), "Media processing failed")
	} else if ctx.Err() == nil {
		return
	}
	// A late failure cannot undo an already committed request.
	completed, checkErr := clipMediaClaimCompleted(bg, q.pool, claim)
	if checkErr != nil {
		log.Error("media run failed", "err", checkErr)
		return
	}
	if completed {
		if reason != "" {
			log.Warn("media run completed durably before tail work failed", "err", reason)
		}
		return
	}
	if ctx.Err() != nil || isAbort(err) {
		q.handleAbort(bg, claim, context.Cause(ctx), log)
		return
	}
	if ferr := q.failRun(bg, claim, snap, act, reason); ferr != nil {
		log.Error("media run failed", "err", ferr)
	}
}

// identifyLegacyHDR checks pre-migration sources once when HDR is enabled.
// Recording the result lets unchanged SDR clips skip the entire encode.
func (q *Queue) identifyLegacyHDR(ctx context.Context, claim *Claim) error {
	path, err := q.storage.Clips.LocalPath(*claim.Row.SourceKey)
	if err != nil {
		return err
	}
	probe, err := q.tools.ProbeMedia(ctx, path)
	if err != nil {
		return err
	}
	var u update
	u.set("source_hdr", probe.HDR)
	if err := abortUnless(u.execOwned(ctx, q.pool, claim, "record source HDR")); err != nil {
		return err
	}
	claim.Facts.SourceHDR = probe.HDR
	claim.Row.SourceHDR = &probe.HDR
	return nil
}

// failRun records the failure with the fingerprint of the encode that
// failed, so the same encode is quarantined until the settings change.
func (q *Queue) failRun(ctx context.Context, claim *Claim, snap *snapshot, act action, reason string) error {
	facts, err := selectClipMediaFacts(ctx, q.pool, claim.ID)
	if err != nil {
		return err
	}
	var fingerprint *string
	if facts != nil {
		fingerprint = new(claim.fingerprint(snap.settings, *facts))
	}
	outcome, err := q.failClipMedia(ctx, claim, reason, fingerprint, act == actionThumbnail)
	if err != nil {
		return err
	}
	if outcome == failRetry || outcome == failSuperseded {
		q.Wake()
	}
	return nil
}

// startHeartbeat renews the lease every heartbeat interval and cancels the
// run when another run took the clip over.
func (q *Queue) startHeartbeat(ctx context.Context, cancel context.CancelCauseFunc, claim *Claim, log *slog.Logger) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			valid, err := heartbeatClipMedia(ctx, q.pool, claim)
			if err == nil && !valid {
				// Committing a request also clears the lease.
				valid, err = clipMediaClaimCompleted(ctx, q.pool, claim)
			}
			if err != nil {
				if ctx.Err() == nil {
					log.Error("media heartbeat failed", "err", err)
				}
			} else if !valid {
				cancel(errLeaseLost)
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// handleAbort releases the claim of a run that was stopped rather than
// failed. A run that lost its lease has nothing to release.
func (q *Queue) handleAbort(ctx context.Context, claim *Claim, cause error, log *slog.Logger) {
	var err error
	switch {
	case errors.Is(cause, errShutdown):
		err = releaseClipMedia(ctx, q.pool, claim, shutdownReason)
	case errors.Is(cause, errCancel):
		err = releaseClipMedia(ctx, q.pool, claim, cancellationReason)
	}
	if err != nil {
		log.Error("failed to release media claim", "err", err)
	}
}
