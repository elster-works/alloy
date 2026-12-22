package mediaqueue

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/elster-works/funkbild/server/internal/storage"
)

// Only the run's goroutine changes these lists. Reservations survive a
// crash, while a failed run queues its unused uploads for immediate cleanup.
type runWorkspace struct {
	workDir           string
	storage           *storage.Storage
	runID             string
	uploads, retained []string
}

// Reserve before writing bytes so even a partial object is tracked. Once a
// key is recorded for cleanup its reservation must survive cancellation.
func (w *runWorkspace) reserve(ctx context.Context, keys ...string) error {
	w.uploads = append(w.uploads, keys...)
	refs := make([]storage.ObjectRef, len(keys))
	for i, key := range keys {
		refs[i] = storage.ObjectRef{Namespace: storage.ClipKeyNamespace(key), Key: key}
	}
	return w.storage.ReserveWrites(context.WithoutCancel(ctx), refs, w.runID)
}

func (w *runWorkspace) upload(ctx context.Context, path, key string) (int64, error) {
	if err := w.reserve(ctx, key); err != nil {
		return 0, err
	}
	return w.storage.Clips.UploadFromFile(path, key)
}

func (w *runWorkspace) retain(keys ...*string) {
	for _, key := range keys {
		if key != nil {
			w.retained = append(w.retained, *key)
		}
	}
}

// withRunWorkspace runs fn in a fresh work dir. When fn fails, the objects
// the run uploaded are queued for deletion, except those the row points at
// now; the work dir is removed whatever the outcome.
func (q *Queue) withRunWorkspace(ctx context.Context, claim *Claim, label string, fn func(w *runWorkspace) error) error {
	workDir, err := q.storage.MakeMediaWorkDir(claim.ID)
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(workDir); err != nil {
			q.log.Warn("failed to remove media work dir", "label", label, "dir", workDir, "err", err)
		}
	}()
	w := &runWorkspace{workDir: workDir, storage: q.storage, runID: claim.RunID}
	w.retain(claim.Row.SourceKey, claim.Row.WaveformKey, claim.Row.CutKey, claim.Row.ThumbKey)
	runErr := fn(w)
	if runErr == nil {
		return nil
	}
	cleanupCtx := context.WithoutCancel(ctx)
	// Keep anything a competing run published. Even if this read fails, the
	// uploaded keys are scoped to this run and the deletion worker checks ownership.
	current, err := q.currentAssetKeys(cleanupCtx, claim.ID)
	if err != nil {
		q.log.Warn("failed to retain row asset keys", "clip", claim.ID, "err", err)
	}
	if _, err := q.storage.EnqueueUnownedMediaAssets(cleanupCtx, w.uploads, append(w.retained, current...),
		"failed media processing asset", runSource(claim.RunID)); err != nil {
		// The reservations still cover these objects; they are deleted once
		// their delay passes and no run holds the clip.
		q.log.Error("failed to queue failed media run assets", "clip", claim.ID, "run", claim.RunID, "err", err)
	}
	return runErr
}

// ErrMediaProcessingCancelled is how a run stops once it lost its lease or
// was aborted.
var ErrMediaProcessingCancelled = errors.New("Clip media processing cancelled")

// isAbort reports whether err means the run was stopped rather than failed.
func isAbort(err error) bool {
	return errors.Is(err, ErrMediaProcessingCancelled) || errors.Is(err, context.Canceled)
}

// ensureStillPresent stops a run that was aborted or lost its lease.
func (q *Queue) ensureStillPresent(ctx context.Context, c *Claim) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var exists bool
	err := q.pool.QueryRow(ctx, `select exists (select 1 from clip where id = $1 and encode_run_id = $2)`, c.ID, c.RunID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check media run lease: %w", err)
	}
	return abortUnless(exists, nil)
}

// abortUnless turns a lost lease into ErrMediaProcessingCancelled.
func abortUnless(ok bool, err error) error {
	if err != nil {
		return err
	}
	if !ok {
		return ErrMediaProcessingCancelled
	}
	return nil
}
