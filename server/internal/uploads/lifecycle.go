package uploads

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// Finalize moves a pending clip whose bytes are complete to processing and
// queues its media work. It takes only the activity gate: a client that
// repeats the call must not cancel the encode the first one started.
func (s *Service) Finalize(ctx context.Context, clipID string, viewer *auth.User) (*clips.Clip, error) {
	err := s.deps.Activity.Exclusive(clipID, func() error {
		row, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, clips.MutationRule{Statuses: []string{clips.StatusPending}})
		if err != nil {
			return err
		}
		return s.finalize(ctx, row)
	})
	if err != nil {
		return nil, err
	}
	return clips.LoadUpdated(ctx, s.deps.Pool, clipID)
}

func (s *Service) finalize(ctx context.Context, row *clips.Mutable) error {
	fail := func(apiErr *httpx.Error) error {
		if err := s.MarkUploadFailed(ctx, row.AuthorID, row.ID, apiErr.Message); err != nil {
			return err
		}
		return apiErr
	}

	ticket, err := SelectVideoTicket(ctx, s.deps.Pool, row.ID, "")
	if err != nil {
		return err
	}
	if ticket == nil || row.SourceContentType == nil || row.SourceSizeBytes == nil {
		return fail(httpx.BadRequest("Upload ticket missing"))
	}
	contentType, sizeBytes := *row.SourceContentType, *row.SourceSizeBytes

	staged, exists, err := statObject(s.deps.Storage.Clips, ticket.StorageKey)
	if err != nil {
		return err
	}
	if !exists {
		return fail(httpx.BadRequest("Upload bytes are missing"))
	}

	// Recover exact bytes even after expiry if storage finished before
	// the ticket was marked used. A used ticket never gets a second grace.
	var ticketOK bool
	if ticket.UsedAt == nil && ticket.matches(staged) {
		ticketOK, err = s.adoptUpload(ctx, ticket.ID, s.deps.Config.Limits().UploadTTLSec, expectCleanupAt(row.UploadCleanupAt))
		if err == nil && !ticketOK {
			return clipBusy("Clip upload ownership changed")
		}
	} else if ticket.canFinalize(row.UploadCleanupAt, time.Now()) {
		ticketOK, err = usableVideoTicket(ctx, s.deps.Pool, row.ID, ticket.StorageKey, contentType, sizeBytes, row.UploadCleanupAt, time.Now())
	}
	if err != nil {
		return err
	}
	if !ticketOK {
		return fail(httpx.Gone("Upload ticket expired"))
	}

	var quotaErr *httpx.Error
	err = db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		quota, err := storage.LockedQuotaState(ctx, tx, row.AuthorID, s.deps.Config.Limits().DefaultStorageQuotaBytes)
		if err != nil {
			return err
		}
		// The clip's own reservation is swapped for the bytes actually
		// staged, which catches a quota an admin lowered meanwhile.
		quotaErr = quotaCheck(quota.QuotaBytes, quota.UsedBytes, staged.Size, sizeBytes)
		return nil
	})
	if err != nil {
		return err
	}
	if quotaErr != nil {
		return fail(quotaErr)
	}

	if staged.Size != sizeBytes {
		return fail(httpx.BadRequest("Upload size did not match declared size"))
	}
	if staged.ContentType != contentType {
		return fail(httpx.BadRequest("Upload content type did not match declared type"))
	}

	transitioned := false
	err = db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		finalizedAt := time.Now()
		changed, err := tx.Exec(ctx,
			`update clip set status = 'processing', upload_cleanup_at = null, source_size_bytes = $3, updated_at = now()
			 where id = $1 and author_id = $2 and status = 'pending' and upload_cleanup_at > $4`,
			row.ID, row.AuthorID, staged.Size, finalizedAt)
		if err != nil {
			return fmt.Errorf("finalize clip: %w", err)
		}
		if changed.RowsAffected() == 0 {
			return nil
		}
		if _, err := markUploadTicketUsed(ctx, tx, ticket.ID, finalizedAt); err != nil {
			return err
		}
		if _, err := clips.RequestMedia(ctx, tx, row.ID, clips.MediaOptions{}); err != nil {
			return err
		}
		transitioned = true
		return nil
	})
	if err != nil {
		return err
	}
	if !transitioned {
		return clipBusy("Clip is already being finalized")
	}
	s.deps.Media.Wake()
	s.deps.Hub.PublishUpsert(ctx, row.AuthorID, row.ID)
	return nil
}

// Discard cancels the viewer's upload: it deletes the clip and its staged
// bytes, but only while the clip is still pending. A clip in any other state
// is a state conflict and stays as it is.
//
// It holds the upload gate alone. Every way out of pending runs under that
// gate, so a finalize either committed before this read or finds the clip
// gone, and a pending clip has no media run to stop. Taking the media gate
// here would interrupt the encode of a clip this call then refuses to touch.
func (s *Service) Discard(ctx context.Context, clipID string, viewer *auth.User) error {
	return s.deps.Activity.Exclusive(clipID, func() error {
		pending := clips.MutationRule{Statuses: []string{clips.StatusPending}}
		if _, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, pending); err != nil {
			return err
		}
		deleted, err := s.deleteClipRowWhere(ctx, clipID, `status = 'pending'`)
		if err != nil || deleted {
			return err
		}
		return httpx.Conflict("Clip is no longer pending").WithCode("clip_state_conflict")
	})
}

// Fail marks the viewer's pending or processing clip failed, as the client
// reports an upload failure.
func (s *Service) Fail(ctx context.Context, clipID string, viewer *auth.User) error {
	rule := clips.MutationRule{Statuses: []string{clips.StatusPending, clips.StatusProcessing}}
	if _, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, rule); err != nil {
		return err
	}
	return s.withClipLocks(ctx, clipID, func() error {
		row, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, rule)
		if err != nil {
			return err
		}
		return s.MarkUploadFailed(ctx, row.AuthorID, row.ID, "Upload failed")
	})
}

// failureReasonMax bounds the stored failure reason.
const failureReasonMax = 500

// MarkUploadFailed fails a pending or processing clip with reason, clears
// its encode state, and deletes its upload ticket and staged bytes in the
// same transaction, which releases the quota reservation. A clip in another
// state is left alone.
func (s *Service) MarkUploadFailed(ctx context.Context, authorID, clipID, reason string) error {
	if runes := []rune(reason); len(runes) > failureReasonMax {
		reason = string(runes[:failureReasonMax])
	}
	var updated bool
	var queued int
	err := db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		changed, err := tx.Exec(ctx,
			`update clip set
				status = 'failed', upload_cleanup_at = null,
				encode_request_id = null, encode_request_force = false, encode_requested_at = null,
				encode_run_after = null, encode_priority = 90, encode_claimed_request_id = null,
				encode_run_id = null, encode_locked_at = null, encode_attempt = 0,
				encode_stage = null, encode_tier = null, encode_tier_index = null, encode_tier_count = null,
				encode_progress = 0, encode_failed_fingerprint = null, encode_failed_generation = null,
				failure_reason = $2, updated_at = now()
			 where id = $1 and status in ('pending', 'processing')`, clipID, reason)
		if err != nil {
			return fmt.Errorf("mark upload failed: %w", err)
		}
		if changed.RowsAffected() == 0 {
			return nil
		}
		updated = true
		queued, err = DeleteUploadTicketsWithStorageIntents(ctx, tx, clipID, "clip upload failed: "+reason)
		return err
	})
	if err != nil {
		return err
	}
	if queued > 0 {
		s.deps.Storage.Deletions.Wake()
	}
	if updated {
		s.deps.Hub.PublishUpsert(ctx, authorID, clipID)
	}
	return nil
}
