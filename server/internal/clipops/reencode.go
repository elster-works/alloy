package clipops

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// clipOwnsUpload holds while the clip row c still owns a staged upload.
const clipOwnsUpload = `exists (select 1 from upload_ticket t where t.target_id = c.id)`

// Only failed clips with a committed source or a retained upload can be
// retried. Guard against another run taking over between the initial read
// and this transaction. Queue the new work in the same transaction.
func retryFailed(ctx context.Context, tx pgx.Tx, clipID string) error {
	tag, err := tx.Exec(ctx, `
		update clip c set status = 'processing'
		where c.id = $1 and c.status = 'failed' and c.encode_run_id is null
			and (c.source_key is not null or `+clipOwnsUpload+`)`, clipID)
	// A failed clip gives up its dedup key, and an upload of the same
	// recording may have claimed it since. The newer clip keeps it.
	if db.IsUniqueViolation(err, "clip_author_upload_dedup_idx") {
		return httpx.Conflict("A newer upload replaced this clip; delete the failed one").WithCode("clip_superseded")
	}
	if err != nil {
		return fmt.Errorf("reset failed clip: %w", err)
	}
	if tag.RowsAffected() > 0 {
		_, err := clips.RequestMedia(ctx, tx, clipID, clips.MediaOptions{Force: true})
		return err
	}
	var status string
	var hasMedia bool
	err = tx.QueryRow(ctx, `
		select c.status, (c.source_key is not null or `+clipOwnsUpload+`)
		from clip c where c.id = $1`, clipID).Scan(&status, &hasMedia)
	if db.IsNoRows(err) {
		return httpx.NotFound()
	}
	if err != nil {
		return fmt.Errorf("read failed clip: %w", err)
	}
	if status == clips.StatusFailed && !hasMedia {
		return httpx.Conflict("The clip's upload is gone; upload it again").WithCode("clip_source_missing")
	}
	return clips.ProcessingConflict()
}

// ReEncode queues a forced media run on a ready or failed clip, as its
// author or an admin, and returns the clip.
func (s *Service) ReEncode(ctx context.Context, viewer *auth.User, clipID string) (*clips.Clip, error) {
	row, err := clips.LoadMutable(ctx, s.Pool, clipID, viewer, clips.MutationRule{
		AllowAdmin: true,
		Statuses:   []string{clips.StatusReady, clips.StatusFailed},
	})
	if err != nil {
		return nil, err
	}

	if row.Status == clips.StatusFailed {
		err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
			return retryFailed(ctx, tx, clipID)
		})
		if err != nil {
			return nil, err
		}
	} else {
		// A ready clip carrying failure_reason is recovering from a failed
		// rendition ladder; a clean ready clip is full transcode work, which
		// stays admin only.
		if !row.HasFailure && !viewer.HasPerm(auth.PermClipsModerate) {
			return nil, httpx.Forbidden()
		}
		// Re-encode in place: the clip keeps serving its committed
		// renditions. Queued or running work refuses the request.
		ok, err := clips.RequestMedia(ctx, s.Pool, clipID, clips.MediaOptions{Force: true, RequireIdle: true})
		if err != nil {
			return nil, err
		}
		if !ok {
			var exists bool
			if err := s.Pool.QueryRow(ctx, `select exists (select 1 from clip where id = $1)`, clipID).Scan(&exists); err != nil {
				return nil, fmt.Errorf("check clip: %w", err)
			}
			if !exists {
				return nil, httpx.NotFound()
			}
			return nil, clips.ProcessingConflict()
		}
	}

	s.Media.Wake()
	return s.updatedClip(ctx, row.AuthorID, clipID)
}
