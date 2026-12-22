package mediaqueue

// Clip-row writes for the media pipeline. Every write is guarded by the
// run's lease (encode_run_id) and reports false once the run has moved on,
// so a stale run that lost its clip to a takeover can never publish.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// sourcePatch is the committed source and the facts probed from it.
type sourcePatch struct {
	SourceKey         string
	SourceContentType string
	SourceVideoCodec  *string
	SourceAudioCodec  *string
	SourceCodecs      *string
	SourceFPS         *int
	SourceHDR         bool
	SourceSizeBytes   int64
	SourceDurationMs  *int64
	WaveformKey       *string
	CutKey            *string
	// CutCodecs is the RFC 6381 codec list of the committed cut; nil when
	// CutKey is.
	CutCodecs  *string
	DurationMs *int64
	Width      int
	Height     int
}

// thumbPatch is the committed poster.
type thumbPatch struct {
	ThumbKey      *string
	ThumbBlurHash *string
	// ThumbTimeMs is the source time of an owner-picked frame; nil for
	// automatic posters.
	ThumbTimeMs *int64
	// ThumbFailedAt marks content without a usable frame. nil leaves the
	// mark as it is, except that a committed poster clears it.
	ThumbFailedAt *time.Time
}

// renditionRecord is one encoded quality tier of a run.
type renditionRecord struct {
	Name       string
	IsOG       bool
	Height     int
	Width      int
	FPS        int
	StorageKey string
	Codecs     string
	SizeBytes  int64
}

// stageTier labels the encode stage with the tier in progress.
type stageTier struct {
	Name  string
	Index int
	Count int
}

func (p *sourcePatch) apply(u *update) {
	u.set("source_key", p.SourceKey)
	u.set("source_content_type", p.SourceContentType)
	u.set("source_video_codec", p.SourceVideoCodec)
	u.set("source_audio_codec", p.SourceAudioCodec)
	u.set("source_codecs", p.SourceCodecs)
	u.set("source_fps", p.SourceFPS)
	u.set("source_hdr", p.SourceHDR)
	u.set("source_size_bytes", p.SourceSizeBytes)
	u.set("source_duration_ms", p.SourceDurationMs)
	u.set("waveform_key", p.WaveformKey)
	u.set("cut_key", p.CutKey)
	u.set("cut_codecs", p.CutCodecs)
	u.set("duration_ms", p.DurationMs)
	u.set("width", p.Width)
	u.set("height", p.Height)
}

func (p *thumbPatch) apply(u *update) {
	u.set("thumb_key", p.ThumbKey)
	u.set("thumb_blur_hash", p.ThumbBlurHash)
	u.set("thumb_time_ms", p.ThumbTimeMs)
}

// beginProcessing resets progress at the start of the run body.
func (q *Queue) beginProcessing(ctx context.Context, c *Claim) (bool, error) {
	var u update
	u.raw(keepReadyStatusSQL + `, encode_progress = 0, failure_reason = null, updated_at = now()`)
	return u.execOwned(ctx, q.pool, c, "begin media processing")
}

// commitStage persists the active encode stage labels and announces them.
func (q *Queue) commitStage(ctx context.Context, c *Claim, stage string, tier *stageTier) (bool, error) {
	var u update
	u.set("encode_stage", stage)
	if tier != nil {
		u.set("encode_tier", tier.Name)
		u.set("encode_tier_index", tier.Index)
		u.set("encode_tier_count", tier.Count)
	} else {
		u.raw(`encode_tier = null, encode_tier_index = null, encode_tier_count = null`)
	}
	u.raw(`updated_at = now()`)
	ok, err := u.execOwned(ctx, q.pool, c, "commit media stage")
	if err != nil || !ok {
		return ok, err
	}
	q.hub.PublishUpsertByID(ctx, c.ID)
	if q.onStage != nil {
		q.onStage(ctx, c.ID, stage, tier)
	}
	return true, nil
}

// commitProgress persists a progress percentage; true when the row advanced.
func (q *Queue) commitProgress(ctx context.Context, c *Claim, pct int) (bool, error) {
	tag, err := q.pool.Exec(ctx, `
		update clip set encode_progress = $3, updated_at = now()
		where id = $1 and encode_run_id = $2 and encode_progress < $3`, c.ID, c.RunID, pct)
	if err != nil {
		return false, fmt.Errorf("commit media progress: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

type assetReplacement struct {
	update
	previousKeysSQL string
	retained        []string
	reason          string
	releaseUpload   bool
}

// Lock the row and return its displaced keys in the same statement. The
// update and deletion intents must commit together, even on a lost lease.
func (q *Queue) commitAssetReplacement(ctx context.Context, c *Claim, r *assetReplacement) (bool, error) {
	var owned bool
	queued := 0
	err := db.Tx(ctx, q.pool, func(tx pgx.Tx) error {
		sql := `with previous as (
			select id, ` + r.previousKeysSQL + ` as keys from clip where ` + r.owner(c) + ` for update
		)
		update clip set ` + strings.Join(r.assigns, ", ") + `, updated_at = now()
		from previous where clip.id = previous.id returning previous.keys`
		var previous []string
		err := tx.QueryRow(ctx, sql, r.args...).Scan(&previous)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		intents := storage.MediaAssetDeletionIntents(previous, r.retained, r.reason, runSource(c.RunID))
		if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
			return err
		}
		queued = len(intents)
		if r.releaseUpload {
			n, err := uploads.DeleteUploadTicketsWithStorageIntents(ctx, tx, c.ID, "media source committed")
			if err != nil {
				return err
			}
			queued += n
		}
		owned = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("commit media assets: %w", err)
	}
	if queued > 0 {
		q.storage.Deletions.Wake()
	}
	return owned, nil
}

func (q *Queue) commitSource(ctx context.Context, c *Claim, patch *sourcePatch) (bool, error) {
	r := assetReplacement{
		previousKeysSQL: `array_remove(array[source_key,waveform_key,cut_key], null)`,
		retained:        derefAll(&patch.SourceKey, patch.WaveformKey, patch.CutKey),
		reason:          "media source replaced",
		releaseUpload:   true,
	}
	patch.apply(&r.update)
	r.raw(`thumb_failed_at = null`)
	var owned bool
	err := q.uploads.Exclusive(c.ID, func() error {
		var err error
		owned, err = q.commitAssetReplacement(ctx, c, &r)
		return err
	})
	return owned, err
}

func (q *Queue) commitThumb(ctx context.Context, c *Claim, patch *thumbPatch) (bool, error) {
	r := assetReplacement{
		previousKeysSQL: `array_remove(array[thumb_key], null)`,
		retained:        derefAll(patch.ThumbKey),
		reason:          "media thumbnail replaced",
	}
	patch.apply(&r.update)
	if patch.ThumbKey != nil || patch.ThumbFailedAt != nil {
		r.set("thumb_failed_at", patch.ThumbFailedAt)
	}
	return q.commitAssetReplacement(ctx, c, &r)
}

// finish settles a completed or skipped run. A quarantined encode keeps
// the progress and generation of its last attempt.
func (u *update) finish(c *Claim, quarantined bool) {
	u.raw(releasedLeaseSQL)
	u.raw(completeRequestSQL(u.arg(c.RequestID)))
	if quarantined {
		u.set("encode_failed_generation", c.TargetGeneration)
		return
	}
	u.set("encode_generation", c.TargetGeneration)
	u.raw(`encode_failed_generation = null, encode_progress = 100`)
}

// finishThumbnailBackfill settles a poster run. Permanent extraction failures
// leave a mark so that reconciliation won't keep requesting the same poster.
func (q *Queue) finishThumbnailBackfill(ctx context.Context, c *Claim, failed bool) (bool, error) {
	var u update
	u.finish(c, false)
	u.raw(`failure_reason = null`)
	if failed {
		u.raw(`thumb_failed_at = now()`)
		return u.execOwned(ctx, q.pool, c, "commit thumbnail failure")
	}
	return u.execOwned(ctx, q.pool, c, "finish thumbnail backfill")
}

// commitPlayable makes the row publicly playable once its source and poster
// are committed, while the ladder continues under the same lease. This is
// the eager-release moment, so a public clip gets its write-once
// published_at here. It leaves encode_progress alone: only the ready commit
// owns the full encode result, and it announces the clip once the link
// preview rendition is reachable.
func (q *Queue) commitPlayable(ctx context.Context, c *Claim) (bool, error) {
	var u update
	u.raw(`status = 'ready', ` + publishedAtSQL + `, updated_at = now()`)
	return u.execOwned(ctx, q.pool, c, "commit playable clip")
}

const assetKeysSQL = `array_remove(array[source_key, waveform_key, cut_key, thumb_key], null)`

// currentAssetKeys reads the keys a failed run must leave alone.
func (q *Queue) currentAssetKeys(ctx context.Context, clipID string) ([]string, error) {
	var keys []string
	err := q.pool.QueryRow(ctx, `select `+assetKeysSQL+` ||
			array(select storage_key from clip_rendition where clip_id = $1)
		from clip where id = $1`, clipID).Scan(&keys)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read current clip assets: %w", err)
	}
	return keys, nil
}

func runSource(runID string) storage.DeletionSource {
	return storage.DeletionSource{Type: storage.SourceMediaRun, ID: runID}
}

func derefAll(keys ...*string) []string {
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if key != nil {
			out = append(out, *key)
		}
	}
	return out
}
