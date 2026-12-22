package uploads

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// DeleteClipRowAndAssets is the one clip deletion: the clip delete route,
// account deletion and the pending-upload cleanup all end here. It deletes
// the clip row (renditions, mentions, tags and views cascade) and its
// staged upload, and records the deletion of every object the clip owns in
// the storage ledger, in one transaction. After the commit it wakes the
// deletion worker and tells the author's queue streams.
//
// This drains media and upload work first. Call it outside any transaction
// holding a row lock. A missing clip returns false.
func (s *Service) DeleteClipRowAndAssets(ctx context.Context, clipID string) (bool, error) {
	var deleted bool
	err := s.withClipLocks(ctx, clipID, func() error {
		var err error
		deleted, err = s.deleteClipRow(ctx, clipID, nil)
		return err
	})
	return deleted, err
}

// deleteClipRow runs with both gates held, or the activity gate for a clip
// read as pending inside it. Scheduled cleanup passes the
// deadline it selected so the locking read can reject stale work.
func (s *Service) deleteClipRow(ctx context.Context, clipID string, deadline *time.Time) (bool, error) {
	return s.deleteClipRowWhere(ctx, clipID, `$2::timestamptz is null or (`+pendingCleanupSQL+`)`, deadline)
}

// deleteClipRowWhere deletes the clip only while condition still holds under
// the row lock. The condition's parameters start at $2. Any other row,
// a missing one included, returns false and changes nothing.
func (s *Service) deleteClipRowWhere(ctx context.Context, clipID, condition string, args ...any) (bool, error) {
	snapshot := storage.ClipDeletionSnapshot{ClipID: clipID, StoredObjects: s.listStoredClipObjects(ctx, clipID)}
	var authorID string
	var queued int
	found := false
	err := db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		// Read under the row lock, after any active run has stopped: the run
		// may have committed fresh objects before it saw the cancellation,
		// and the lock keeps later changes from attaching another key after
		// this snapshot.
		err := tx.QueryRow(ctx, `
			select author_id, coalesce(source_key,''), coalesce(waveform_key,''), coalesce(cut_key,''), coalesce(thumb_key,'')
			from clip where id = $1 and (`+condition+`)
			for update`, append([]any{clipID}, args...)...,
		).Scan(&authorID, &snapshot.SourceKey, &snapshot.WaveformKey, &snapshot.CutKey, &snapshot.ThumbKey)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock clip %s: %w", clipID, err)
		}
		snapshot.RenditionKeys, err = db.Collect(ctx, tx, pgx.RowTo[string],
			`select storage_key from clip_rendition where clip_id = $1`, clipID)
		if err != nil {
			return fmt.Errorf("select renditions: %w", err)
		}
		intents := storage.ClipDeletionIntents(snapshot)
		// Every staged object goes with the clip; the deletion worker
		// removes the bytes once this commits. One statement deletes the
		// tickets and the clip, one records every deletion.
		rows, err := tx.Query(ctx, `
			with tickets as (
				delete from upload_ticket where target_id = $1 returning id, storage_key
			), gone as (
				delete from clip where id = $1
			)
			select id, storage_key from tickets`, clipID)
		if err != nil {
			return fmt.Errorf("delete clip %s: %w", clipID, err)
		}
		intents, err = stagedUploadIntents(rows, "clip "+clipID+" deleted", intents)
		if err != nil {
			return err
		}
		if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
			return err
		}
		queued = len(intents)
		found = true
		return nil
	})
	if err != nil || !found {
		return false, err
	}
	if queued > 0 {
		s.deps.Storage.Deletions.Wake()
	}
	s.deps.Hub.PublishRemove(authorID, clipID)
	return true, nil
}

// listStoredClipObjects lists every object in the clip's folders of the
// clips and thumbnails stores. Rows point at most of them, but a run or
// poster request that died before attaching its object left it there with
// nothing pointing at it. Media runs and uploads are stopped while a clip is
// deleted, but the poster and screenshot routes are not: they stay safe only
// because they write through storage.WithReservedWrites, so their swap sees
// the clip gone and queues the object's deletion. Any other code that writes
// into a clip folder must reserve its writes the same way.
//
// A listing failure is logged and skips the rest of that store: the objects
// rows point at are deleted either way.
func (s *Service) listStoredClipObjects(ctx context.Context, clipID string) []storage.ObjectRef {
	prefix := storage.ClipAssetDir(clipID)
	var objects []storage.ObjectRef
	for _, namespace := range [...]storage.Namespace{storage.NamespaceClips, storage.NamespaceThumbnails} {
		for key, err := range s.deps.Storage.Store(namespace).List(prefix) {
			if err != nil {
				s.deps.Logger.WarnContext(ctx, "could not list stored clip objects", "clip", clipID, "namespace", string(namespace), "err", err)
				break
			}
			// A file Funkbild did not name, such as one copied in by hand, is
			// left alone.
			if storage.ValidateKey(key) == nil {
				objects = append(objects, storage.ObjectRef{Namespace: namespace, Key: key})
			}
		}
	}
	return objects
}
