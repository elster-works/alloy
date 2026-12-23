package uploads

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// A mediaEdit replaces the thumbnail and either the screenshot source or
// the video's chosen poster time.
type mediaEdit struct {
	jpegPath string
	blurHash string
	image    *media.Screenshot
	timeMs   int64
}

// publishEdit fences the new files until the swap commits, even if the
// client leaves. Reservations clean up any writes left by a failed swap.
func (s *Service) publishEdit(ctx context.Context, row *clips.Mutable, edit mediaEdit) (*clips.Clip, error) {
	attemptID := httpx.NewUUID()
	thumbKey := storage.RunScopedThumbKey(row.ID, attemptID)
	writes := []storage.ObjectRef{{Namespace: storage.NamespaceThumbnails, Key: thumbKey}}
	var sourceKey string
	if edit.image != nil {
		sourceKey = storage.RunScopedSourceKey(row.ID, attemptID)
		writes = append(writes, storage.ObjectRef{Namespace: storage.NamespaceClips, Key: sourceKey})
	}

	var accepted, queued bool
	var quotaErr *httpx.Error
	swapCtx := context.WithoutCancel(ctx)
	err := s.deps.Storage.WithReservedWrites(swapCtx, writes, attemptID, func() error {
		if edit.image != nil {
			if _, err := s.deps.Storage.Clips.UploadFromFile(edit.image.PNGPath, sourceKey); err != nil {
				return fmt.Errorf("store screenshot: %w", err)
			}
		}
		if err := s.deps.Storage.PutClipThumbnail(swapCtx, s.deps.Tools, s.deps.Logger, thumbKey, edit.jpegPath); err != nil {
			return fmt.Errorf("store thumbnail: %w", err)
		}
		return db.Tx(swapCtx, s.deps.Pool, func(tx pgx.Tx) error {
			// A new screenshot source counts against the owner's quota. The
			// owner's row is locked before the clip's, as the ready commit
			// does it.
			var quota storage.QuotaState
			if edit.image != nil {
				var err error
				quota, err = storage.LockedQuotaState(swapCtx, tx, row.AuthorID, s.deps.Config.Limits().DefaultStorageQuotaBytes)
				if err != nil {
					return err
				}
			}
			// Lock only a still-editable clip that shows the media the edit
			// was made from. Concurrent posters must retire the most recent
			// thumbnail, and a new encode lease wins the race. A trim that
			// came and went since changed the cut, so a frame picked before it
			// may be one the clip no longer has.
			var oldThumb string
			var replacedBytes int64
			err := tx.QueryRow(swapCtx, `select coalesce(thumb_key, ''), coalesce(source_size_bytes, 0) from clip
				where id = $1 and author_id = $2 and source_key = $3
				and cut_key is not distinct from $4
				and trim_start_ms is not distinct from $5 and trim_end_ms is not distinct from $6
				and status = 'ready' and encode_run_id is null for update`,
				row.ID, row.AuthorID, *row.SourceKey, row.CutKey, row.TrimStartMs, row.TrimEndMs).
				Scan(&oldThumb, &replacedBytes)
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("select clip: %w", err)
			}
			if err == nil && edit.image != nil && quota.QuotaBytes != nil &&
				storage.ReplacementWouldExceedQuota(*quota.QuotaBytes, quota.UsedBytes, edit.image.PNGBytes, replacedBytes) {
				quotaErr = quotaExceeded(quota.UsedBytes, *quota.QuotaBytes)
			}
			if err == nil && quotaErr == nil {
				accepted, err = edit.apply(swapCtx, tx, row.ID, thumbKey, sourceKey)
				if err != nil {
					return err
				}
			}
			if accepted {
				if err := storage.AdoptWrites(swapCtx, tx, writes); err != nil {
					return err
				}
			}
			var intents []storage.DeletionInput
			if edit.image == nil {
				intents = storage.PosterDeletionIntents(oldThumb, thumbKey, accepted, attemptID)
			} else {
				source := storage.DeletionSource{Type: "screenshot-edit", ID: attemptID}
				if accepted {
					intents = storage.MediaAssetDeletionIntents([]string{*row.SourceKey, oldThumb}, nil, "screenshot edit replaced media", source)
				} else {
					intents = storage.MediaAssetDeletionIntents([]string{sourceKey, thumbKey}, nil, "screenshot edit superseded", source)
				}
			}
			queued = len(intents) > 0
			return storage.EnqueueDeletions(swapCtx, tx, intents)
		})
	})
	if err != nil {
		return nil, err
	}
	// Wake only after the write fence has been released.
	if queued {
		s.deps.Storage.Deletions.Wake()
	}
	if quotaErr != nil {
		return nil, quotaErr
	}
	if !accepted {
		if edit.image != nil {
			return nil, clipSourceChanged()
		}
		return nil, clips.ProcessingConflict()
	}
	s.deps.Hub.PublishUpsert(ctx, row.AuthorID, row.ID)
	return clips.LoadUpdated(swapCtx, s.deps.Pool, row.ID)
}

func (edit mediaEdit) apply(ctx context.Context, tx pgx.Tx, id, thumbKey, sourceKey string) (bool, error) {
	if image := edit.image; image != nil {
		if _, err := tx.Exec(ctx,
			`update clip set source_key = $2, source_content_type = 'image/png', source_size_bytes = $3,
				width = $4, height = $5, thumb_key = $6, thumb_blur_hash = $7, thumb_failed_at = null,
				updated_at = now()
			 where id = $1`, id, sourceKey, image.PNGBytes, image.Width, image.Height, thumbKey, edit.blurHash); err != nil {
			return false, fmt.Errorf("update screenshot: %w", err)
		}
		return true, nil
	}
	// thumb_time_ms marks a user pick so reprocessing keeps it.
	tag, err := tx.Exec(ctx,
		`update clip set thumb_key = $2, thumb_blur_hash = $3, thumb_failed_at = null, thumb_time_ms = $4,
			updated_at = now() where id = $1`, id, thumbKey, edit.blurHash, edit.timeMs)
	if err != nil {
		return false, fmt.Errorf("update clip: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
