package uploads

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// ticketLookup: "unused" admits only a ticket that can still take bytes;
// "terminal" also admits a used one, so a repeated completion can answer
// for bytes that are already in place.
type ticketLookup int

const (
	lookupUnused ticketLookup = iota
	lookupTerminal
)

// withClipUploadTicket runs fn on the clip's upload ticket under the clip's
// upload gate. Only the user who initiated the upload owns its ticket, so
// another user's clip answers exactly like a clip that does not exist.
func (s *Service) withClipUploadTicket(ctx context.Context, clipID, viewerID string, shared bool, lookup ticketLookup, fn func(*Ticket) error) error {
	return s.deps.Activity.withLock(clipID, shared, func() error {
		ticket, err := SelectVideoTicket(ctx, s.deps.Pool, clipID, viewerID)
		if err != nil {
			return err
		}
		if ticket == nil {
			return httpx.NotFound()
		}
		if lookup == lookupUnused && !ticket.acceptsBytes(time.Now()) {
			return ticketClosed()
		}
		return fn(ticket)
	})
}

// bodyReader remembers whether reading the request body failed, which tells
// a client that went away from a failing disk.
type bodyReader struct {
	r   io.Reader
	err error
}

func (b *bodyReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

// UploadStatus describes an open resumable upload's staged parts (ClipUploadStatus).
type UploadStatus struct {
	ClipID         string     `json:"clipId"`
	ChunkSizeBytes int64      `json:"chunkSizeBytes"`
	SizeBytes      int64      `json:"sizeBytes"`
	ExpiresAt      httpx.Time `json:"expiresAt"`
	UploadedParts  []int64    `json:"uploadedParts"`
}

// GetUploadStatus inspects an open upload ticket and its staged parts on disk.
func (s *Service) GetUploadStatus(ctx context.Context, clipID, viewerID string) (*UploadStatus, error) {
	var out *UploadStatus
	err := s.withClipUploadTicket(ctx, clipID, viewerID, true, lookupUnused, func(ticket *Ticket) error {
		parts, err := s.deps.Storage.Clips.ListUploadedParts(ticket.StorageKey, storage.UploadPartSize, ticket.ExpectedBytes)
		if err != nil {
			return fmt.Errorf("list uploaded parts: %w", err)
		}
		out = &UploadStatus{
			ClipID:         clipID,
			ChunkSizeBytes: storage.UploadPartSize,
			SizeBytes:      ticket.ExpectedBytes,
			ExpiresAt:      httpx.Time(ticket.ExpiresAt),
			UploadedParts:  parts,
		}
		return nil
	})
	return out, err
}

// extendTicketIfNeeded slides expires_at forward while parts actively arrive
// so slow connections uploading large clips do not hit 410 mid-transfer.
func (s *Service) extendTicketIfNeeded(ctx context.Context, ticket *Ticket) {
	ttlSec := int64(s.deps.Config.Limits().UploadTTLSec)
	if ttlSec <= 0 {
		return
	}
	now := time.Now()
	half := time.Duration(ttlSec/2) * time.Second
	if ticket.ExpiresAt.Sub(now) >= half {
		return
	}
	newExpiry := time.Unix(now.Unix()+ttlSec, 0)
	_, err := s.deps.Pool.Exec(ctx, `
		with t as (
			update upload_ticket set expires_at = $2
			where id = $1 and used_at is null and expires_at < $2
			returning target_id
		)
		update clip set upload_cleanup_at = $2
		where id in (select target_id from t) and status = 'pending'`,
		ticket.ID, newExpiry)
	if err != nil {
		s.deps.Logger.Warn("failed to extend upload ticket expiry", "clip", ticket.TargetID, "err", err)
	}
}

// WritePart stores one numbered part of the clip's source upload, streamed
// from body. contentLength is the request's declared length (-1 unknown).
func (s *Service) WritePart(ctx context.Context, clipID, viewerID string, partNumber, contentLength int64, body io.Reader) error {
	return s.withClipUploadTicket(ctx, clipID, viewerID, true, lookupUnused, func(ticket *Ticket) error {
		expected, err := storage.PartExpectedBytes(partNumber, storage.UploadPartSize, ticket.ExpectedBytes)
		if err != nil {
			return httpx.BadRequest("Upload part is outside declared size")
		}
		if contentLength == 0 || body == nil {
			return httpx.BadRequest("Empty upload body")
		}
		// A declared length past the part is refused before any byte is
		// read; one that lies is caught by the bounded copy.
		if contentLength > expected {
			return httpx.PayloadTooLarge("Upload part exceeded declared size")
		}
		tracked := &bodyReader{r: body}
		_, err = s.deps.Storage.Clips.WriteUploadPart(ticket.StorageKey, partNumber, storage.UploadPartSize, ticket.ExpectedBytes, tracked)
		if err == nil {
			s.extendTicketIfNeeded(ctx, ticket)
			return nil
		}
		switch {
		case errors.Is(err, storage.ErrPartTooLarge):
			return httpx.PayloadTooLarge("Upload part exceeded declared size")
		case httpx.IsTimeout(tracked.err):
			// The client sent too slowly for the upload deadline
			// (httpx.Timeouts); the router answers 408.
			s.deps.Logger.Info("upload stopped: the client stalled below the minimum upload rate", "clip", clipID, "part", partNumber)
			return interrupted()
		case ctx.Err() != nil || tracked.err != nil:
			// The client went away mid-stream; nothing reads this answer
			// and nothing is wrong with the server.
			s.deps.Logger.Info("upload stopped: the client disconnected mid-stream", "clip", clipID, "part", partNumber)
			return interrupted()
		case errors.Is(err, storage.ErrPartSizeMismatch):
			s.deps.Logger.Warn("upload part was short", "clip", clipID, "part", partNumber)
			return httpx.BadRequest("Upload part did not match declared size")
		case storage.IsDiskFull(err):
			s.deps.Logger.Error("upload rejected, storage is full", "clip", clipID, "err", err)
			return storageFull()
		}
		return httpx.Internal(fmt.Errorf("upload part write failed: %w", err))
	})
}

// CompleteUpload joins the staged parts into the source object and marks
// the ticket used. It is idempotent once the exact object exists.
func (s *Service) CompleteUpload(ctx context.Context, clipID, viewerID string) error {
	return s.withClipUploadTicket(ctx, clipID, viewerID, false, lookupTerminal, func(ticket *Ticket) error {
		store := s.deps.Storage.Clips
		existing, exists, err := statObject(store, ticket.StorageKey)
		if err != nil {
			return err
		}
		if exists {
			if !ticket.matches(existing) {
				return httpx.BadRequest("Upload destination contains unexpected bytes")
			}
			if ticket.UsedAt == nil {
				return s.persistCompletedUpload(ctx, ticket.ID)
			}
			return nil
		}
		if !ticket.acceptsBytes(time.Now()) {
			return ticketClosed()
		}

		if err := store.CompleteUpload(ticket.StorageKey, ticket.ExpectedBytes, storage.UploadPartSize); err != nil {
			// Completion may have durably renamed the object before a tail
			// step failed. Accept only the exact staged object, so a retry
			// can finish the ownership handoff.
			recovered, ok, statErr := statObject(store, ticket.StorageKey)
			if statErr != nil || !ok || !ticket.matches(recovered) {
				if storage.IsDiskFull(err) {
					s.deps.Logger.Error("upload rejected, storage is full", "clip", clipID, "err", err)
					return storageFull()
				}
				s.deps.Logger.Error("upload completion failed", "clip", clipID, "err", err)
				return httpx.BadRequest("Upload could not be completed").WithCause(err)
			}
		}
		return s.persistCompletedUpload(ctx, ticket.ID)
	})
}

func statObject(store *storage.Store, key string) (storage.Info, bool, error) {
	info, err := store.Stat(key)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Info{}, false, nil
	}
	if err != nil {
		return storage.Info{}, false, fmt.Errorf("stat staged upload: %w", err)
	}
	return info, true, nil
}

func (s *Service) persistCompletedUpload(ctx context.Context, ticketID string) error {
	adopted, err := s.adoptUpload(ctx, ticketID, s.deps.Config.Limits().UploadTTLSec, cleanupExpectation{})
	if err != nil || adopted {
		return err
	}
	// The compare-and-set lost: the ticket changed after this request read
	// it. That is still success when the ticket was durably completed
	// meanwhile.
	var used bool
	if err := s.deps.Pool.QueryRow(ctx,
		`select exists (select from upload_ticket where id = $1 and used_at is not null)`, ticketID,
	).Scan(&used); err != nil {
		return fmt.Errorf("re-read upload ticket: %w", err)
	}
	if !used {
		return errors.New("completed upload ownership changed")
	}
	return nil
}

// CancelUpload deletes the open ticket and queues its staged parts for
// deletion. The clip row is left pending.
func (s *Service) CancelUpload(ctx context.Context, clipID, viewerID string) error {
	return s.withClipUploadTicket(ctx, clipID, viewerID, false, lookupUnused, func(ticket *Ticket) error {
		var queued int
		err := db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
			var err error
			queued, err = deleteUploadTicketWithStorageIntent(ctx, tx, ticket.ID, "upload cancelled")
			return err
		})
		if err != nil {
			return err
		}
		if queued > 0 {
			s.deps.Storage.Deletions.Wake()
		}
		return nil
	})
}
