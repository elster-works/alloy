package mediaqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// readyPatch is everything the ready commit writes besides the renditions.
type readyPatch struct {
	sourcePatch
	thumbPatch
	EncodeFingerprint string
}

type readyResult struct {
	committed       bool
	webhookClaims   int
	queuedDeletions int
}

// errScreenshotQuota is a user-visible failure reason.
var errScreenshotQuota = errors.New("Processed screenshot exceeds storage quota")

// commitClipMediaReady swaps the run's outputs in, renditions included, in
// one transaction, so readers never see a partial ladder. It stamps
// published_at under the same rule as commitPlayable, which covers retried
// runs whose source (and so the playable transition) predates them. Only a
// clip's first completed encode claims webhook announcements. It reports
// false when the run lost the row.
func (q *Queue) commitClipMediaReady(ctx context.Context, claim *Claim, patch *readyPatch, renditions []renditionRecord) (bool, error) {
	var result readyResult
	err := q.uploads.Exclusive(claim.ID, func() error {
		var err error
		result, err = db.TxValue(ctx, q.pool, func(tx pgx.Tx) (readyResult, error) {
			return q.commitReadyTx(ctx, tx, claim, patch, renditions)
		})
		return err
	})
	if err != nil {
		if errors.Is(err, errScreenshotQuota) {
			return false, errScreenshotQuota
		}
		return false, fmt.Errorf("commit clip media ready: %w", err)
	}
	if result.queuedDeletions > 0 {
		q.storage.Deletions.Wake()
	}
	if q.webhooks != nil {
		q.webhooks.WakeClaimedClipPublishedDeliveries(result.webhookClaims)
	}
	return result.committed, nil
}

func (q *Queue) commitReadyTx(ctx context.Context, tx pgx.Tx, claim *Claim, patch *readyPatch, renditions []renditionRecord) (readyResult, error) {
	clipID, runID := claim.ID, claim.RunID
	// A processed screenshot replaces the upload's bytes, so it is checked
	// against the owner's quota again, under the owner's row lock.
	var quota *storage.QuotaState
	if strings.HasPrefix(patch.SourceContentType, "image/") {
		var ownerID string
		err := tx.QueryRow(ctx, `select author_id from clip where id = $1`, clipID).Scan(&ownerID)
		if err != nil && !db.IsNoRows(err) {
			return readyResult{}, err
		}
		if err == nil {
			var defaultQuota *int64
			if q.config != nil {
				defaultQuota = q.config.Limits().DefaultStorageQuotaBytes
			}
			state, err := storage.LockedQuotaState(ctx, tx, ownerID, defaultQuota)
			if err != nil {
				return readyResult{}, err
			}
			quota = &state
		}
	}

	var keys []string
	var reserved int64
	var previousFingerprint *string
	err := tx.QueryRow(ctx, `select `+assetKeysSQL+`, coalesce(source_size_bytes,0), encode_fingerprint
		from clip where id = $1 and encode_run_id = $2 for update`, clipID, runID).Scan(&keys, &reserved, &previousFingerprint)
	if db.IsNoRows(err) {
		return readyResult{}, nil
	}
	if err != nil {
		return readyResult{}, err
	}
	if quota != nil && quota.QuotaBytes != nil &&
		storage.ReplacementWouldExceedQuota(*quota.QuotaBytes, quota.UsedBytes, patch.SourceSizeBytes, reserved) {
		return readyResult{}, errScreenshotQuota
	}

	var u update
	patch.sourcePatch.apply(&u)
	patch.thumbPatch.apply(&u)
	u.set("thumb_failed_at", patch.ThumbFailedAt)
	u.raw(`status = 'ready', ` + publishedAtSQL)
	u.set("encode_fingerprint", patch.EncodeFingerprint)
	u.raw(`encode_failed_fingerprint = null, failure_reason = null`)
	u.finish(claim, false)
	ok, err := u.execOwned(ctx, tx, claim, "mark clip ready")
	if err != nil || !ok {
		return readyResult{}, err
	}

	previous, err := replaceRenditions(ctx, tx, clipID, renditions)
	if err != nil {
		return readyResult{}, err
	}
	keys = append(keys, previous...)
	retained := append(derefAll(&patch.SourceKey, patch.WaveformKey, patch.CutKey, patch.ThumbKey), renditionKeys(renditions)...)
	intents := storage.MediaAssetDeletionIntents(keys, retained, "media output replaced", runSource(runID))
	if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
		return readyResult{}, err
	}
	staged, err := uploads.DeleteUploadTicketsWithStorageIntents(ctx, tx, clipID, "media source committed")
	if err != nil {
		return readyResult{}, err
	}

	result := readyResult{committed: true, queuedDeletions: len(intents) + staged}
	// Source-only drafts have no social preview. Their first full encode
	// is still a publish moment, including when shared during ingest.
	firstEncode := previousFingerprint == nil || *previousFingerprint == sourceOnlyFingerprint
	if firstEncode && !claim.DeferRenditions && q.webhooks != nil {
		result.webhookClaims, err = q.webhooks.ClaimClipPublishedDeliveries(ctx, tx, clipID, "")
		if err != nil {
			return readyResult{}, err
		}
	}
	return result, nil
}

func renditionKeys(renditions []renditionRecord) []string {
	keys := make([]string, len(renditions))
	for i, r := range renditions {
		keys[i] = r.StorageKey
	}
	return keys
}

// replaceRenditions makes renditions the clip's whole ladder and returns the
// storage keys of the previous one, which may still be in use in the new.
func replaceRenditions(ctx context.Context, tx pgx.Tx, clipID string, renditions []renditionRecord) ([]string, error) {
	previous, err := db.Collect(ctx, tx, pgx.RowTo[string], `delete from clip_rendition where clip_id = $1 returning storage_key`, clipID)
	if err != nil {
		return nil, err
	}
	return previous, insertRenditions(ctx, tx, clipID, renditions)
}

func insertRenditions(ctx context.Context, tx pgx.Tx, clipID string, renditions []renditionRecord) error {
	if len(renditions) == 0 {
		return nil
	}
	n := len(renditions)
	names, keys, codecs := make([]string, n), make([]string, n), make([]string, n)
	og := make([]bool, n)
	heights, widths, fps := make([]int32, n), make([]int32, n), make([]int32, n)
	sizes := make([]int64, n)
	for i, r := range renditions {
		names[i], keys[i], codecs[i], og[i] = r.Name, r.StorageKey, r.Codecs, r.IsOG
		heights[i], widths[i], fps[i], sizes[i] = int32(r.Height), int32(r.Width), int32(r.FPS), r.SizeBytes
	}
	_, err := tx.Exec(ctx, `
		insert into clip_rendition (clip_id, name, is_og, height, width, fps, storage_key, codecs, size_bytes)
		select $1, r.name, r.is_og, r.height, r.width, r.fps, r.storage_key, r.codecs, r.size_bytes
		from unnest($2::text[], $3::bool[], $4::int[], $5::int[], $6::int[], $7::text[], $8::text[], $9::bigint[])
			with ordinality as r(name, is_og, height, width, fps, storage_key, codecs, size_bytes, ord)
		order by r.ord`,
		clipID, names, og, heights, widths, fps, keys, codecs, sizes)
	return err
}
