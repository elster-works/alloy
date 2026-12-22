package mediaqueue

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/media"
)

// heartbeatClipMedia renews the lease; false when the run lost it.
func heartbeatClipMedia(ctx context.Context, q db.Querier, claim *Claim) (bool, error) {
	tag, err := q.Exec(ctx, `update clip set encode_locked_at = now() where id = $1 and encode_run_id = $2`, claim.ID, claim.RunID)
	if err != nil {
		return false, fmt.Errorf("heartbeat clip media: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// clipMediaClaimCompleted reports whether the claim's request finished
// durably: the row is ready at the target generation or later, no lease or
// claimed request remains, and the claim's request id is gone.
func clipMediaClaimCompleted(ctx context.Context, q db.Querier, claim *Claim) (bool, error) {
	var completed bool
	err := q.QueryRow(ctx, `select exists (
		select 1 from clip where id = $1 and status = 'ready' and encode_generation >= $2
		and encode_run_id is null and encode_claimed_request_id is null
		and encode_request_id::text is distinct from $3
	)`, claim.ID, claim.TargetGeneration, claim.RequestID).Scan(&completed)
	if err != nil {
		return false, fmt.Errorf("check clip media completion: %w", err)
	}
	return completed, nil
}

// selectClipMediaFacts reads the fingerprint facts as they are now.
func selectClipMediaFacts(ctx context.Context, q db.Querier, clipID string) (*media.FingerprintFacts, error) {
	var (
		height, fps        *int
		hdr                bool
		trimStart, trimEnd *int64
	)
	err := q.QueryRow(ctx, `select height, source_fps, source_hdr is true, trim_start_ms, trim_end_ms from clip where id = $1`, clipID).
		Scan(&height, &fps, &hdr, &trimStart, &trimEnd)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("select clip media facts: %w", err)
	}
	if height == nil || fps == nil {
		return nil, nil
	}
	return &media.FingerprintFacts{Height: *height, SourceFPS: *fps, SourceHDR: hdr, TrimStartMs: trimStart, TrimEndMs: trimEnd}, nil
}

// completeClipMediaWithoutPipeline settles a claim whose committed media
// already matches the settings (or, quarantined, whose encode already failed
// in this retry generation) without running anything. It reports whether
// the run still held the clip.
func completeClipMediaWithoutPipeline(ctx context.Context, q db.Querier, claim *Claim, quarantined bool) (bool, error) {
	var u update
	u.finish(claim, quarantined)
	return u.execOwned(ctx, q, claim, "complete clip media")
}

// Release reasons are user visible (failure_reason).
const (
	shutdownReason     = "Media processing interrupted by shutdown"
	cancellationReason = "Media processing cancelled for clip mutation"
)

// releaseClipMedia returns an interrupted request to the queue without
// spending an attempt. A newer request keeps its scheduled time.
func releaseClipMedia(ctx context.Context, q db.Querier, claim *Claim, reason string) error {
	var u update
	u.raw(releasedLeaseSQL)
	u.raw(`encode_attempt = greatest(encode_attempt - 1, 0),
		encode_run_after = case when encode_request_id = ` + u.arg(claim.RequestID) + `::uuid then now() else encode_run_after end`)
	u.set("failure_reason", reason)
	_, err := u.execOwned(ctx, q, claim, "release clip media")
	return err
}

// failOutcome is what failing a run did.
type failOutcome int

const (
	failRetry failOutcome = iota
	failFailed
	failSuperseded
	failLost
)

// failureReasonLimit bounds a stored failure reason.
const failureReasonLimit = 500

// truncateReason cuts a reason to failureReasonLimit characters.
func truncateReason(reason string) string {
	if utf8.RuneCountInString(reason) <= failureReasonLimit {
		return reason
	}
	runes := []rune(reason)
	return string(runes[:failureReasonLimit])
}

// failClipMedia records a failed run: a superseded request is released, an
// attempt below the cap is retried after its backoff, and the last attempt
// fails the clip (a ready clip stays ready and only its encode is marked
// failed). A thumbnail-only run marks the thumbnail failed instead.
func (qu *Queue) failClipMedia(ctx context.Context, claim *Claim, reason string, failedFingerprint *string, thumbnailOnly bool) (failOutcome, error) {
	var outcome failOutcome
	err := qu.uploads.Exclusive(claim.ID, func() error {
		return db.Tx(ctx, qu.pool, func(tx pgx.Tx) error {
			var requestID *string
			var attempt int
			err := tx.QueryRow(ctx, `
				select encode_request_id::text, encode_attempt from clip
				where id = $1 and encode_run_id = $2 for update`, claim.ID, claim.RunID).
				Scan(&requestID, &attempt)
			if db.IsNoRows(err) {
				outcome = failLost
				return nil
			}
			if err != nil {
				return err
			}

			var u update
			u.raw(releasedLeaseSQL)
			failure := new(truncateReason(reason))
			var what string
			switch {
			case requestID == nil || *requestID != claim.RequestID:
				outcome, what = failSuperseded, "release superseded clip media"
				u.raw(`encode_claimed_request_id = null`)
			case attempt < MaxAttempts:
				outcome, what = failRetry, "retry clip media"
				u.raw(`encode_run_after = now() + ` + retryDelaySQL)
			default:
				// Keep the staged upload charged to the owner. Until a source
				// commits it can be the only copy available for a re-encode.
				outcome, what = failFailed, "fail clip media"
				u.raw(completeRequestSQL(u.arg(claim.RequestID)))
				u.raw(`status = case when status = 'ready' then 'ready' else 'failed' end`)
				if thumbnailOnly {
					failure = nil
					u.raw(`thumb_failed_at = now()`)
				} else {
					u.raw(`encode_failed_fingerprint = coalesce(` + u.arg(failedFingerprint) + `::text, encode_failed_fingerprint)`)
					u.set("encode_failed_generation", claim.TargetGeneration)
				}
			}
			u.set("failure_reason", failure)
			owned, err := u.execOwned(ctx, tx, claim, what)
			if !owned {
				outcome = failLost
			}
			return err
		})
	})
	if err != nil {
		return failLost, fmt.Errorf("fail clip media: %w", err)
	}
	if outcome == failFailed {
		qu.hub.PublishUpsertByID(ctx, claim.ID)
	}
	return outcome, nil
}

// interruptedRun is a run the previous process left behind.
type interruptedRun struct {
	clipID     string
	runID      string
	attempt    int
	retryDelay time.Duration
}

// recoverClipMediaWork requeues runs the previous process left behind.
// A replacement request starts over and an exhausted run fails on claim,
// so only an interrupted request with attempts to spare waits for backoff.
func recoverClipMediaWork(ctx context.Context, q db.Querier) ([]interruptedRun, error) {
	return db.Collect(ctx, q, db.Scan(func(r *interruptedRun) []any {
		return []any{&r.clipID, &r.runID, &r.attempt, &r.retryDelay}
	}), `
		with interrupted as (
			select id, encode_run_id, encode_attempt,
				case when encode_attempt < $1 and encode_claimed_request_id is not null
					and (encode_request_id is null or encode_request_id = encode_claimed_request_id)
					then `+retryDelaySQL+` else interval '0' end as delay
			from clip where encode_run_id is not null for update
		)
		update clip c set
			`+releasedLeaseSQL+`,
			encode_request_id = coalesce(c.encode_request_id, c.encode_claimed_request_id, gen_random_uuid()),
			encode_requested_at = coalesce(c.encode_requested_at, now()),
			encode_run_after = now() + r.delay
		from interrupted r where c.id = r.id
		returning r.id, r.encode_run_id, r.encode_attempt, r.delay`, MaxAttempts)
}
