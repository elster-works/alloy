package uploads

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// Ticket is a clip's upload ticket: where its source bytes go and what they
// must be. Initiate creates exactly one per clip, in the transaction that
// creates the clip row.
type Ticket struct {
	ID            string
	OwnerID       string
	TargetID      string
	StorageKey    string
	ContentType   string
	ExpectedBytes int64
	ExpiresAt     time.Time
	UsedAt        *time.Time
}

func (t *Ticket) matches(object storage.Info) bool {
	return t.ExpectedBytes == object.Size && t.ContentType == object.ContentType
}

func (t *Ticket) acceptsBytes(now time.Time) bool {
	return t.UsedAt == nil && t.ExpiresAt.After(now)
}

// Completion replaces the original expiry with the clip's grace deadline.
func (t *Ticket) canFinalize(deadline *time.Time, now time.Time) bool {
	if t.UsedAt == nil {
		return t.ExpiresAt.After(now)
	}
	return deadline != nil && deadline.After(now)
}

const ticketColumns = `id, owner_id, target_id, storage_key, content_type, expected_bytes, expires_at, used_at`

func (t *Ticket) scanTargets() []any {
	return []any{&t.ID, &t.OwnerID, &t.TargetID, &t.StorageKey, &t.ContentType, &t.ExpectedBytes, &t.ExpiresAt, &t.UsedAt}
}

// SelectVideoTicket returns the clip's upload ticket, limited to ownerID's
// when ownerID is not empty, or nil. Initiate inserts the only one, so the
// ordering just keeps the pick deterministic.
func SelectVideoTicket(ctx context.Context, q db.Querier, clipID, ownerID string) (*Ticket, error) {
	var t Ticket
	err := q.QueryRow(ctx,
		`select `+ticketColumns+` from upload_ticket
		 where target_id = $1 and ($2::uuid is null or owner_id = $2::uuid)
		 order by created_at desc, id desc
		 limit 1`,
		clipID, db.NullIfEmpty(ownerID),
	).Scan(t.scanTargets()...)
	if db.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("select upload ticket: %w", err)
	}
	return &t, nil
}

// createUploadTicket inserts the clip's ticket inside the initiate
// transaction.
func createUploadTicket(ctx context.Context, tx pgx.Tx, t Ticket, preview []byte) error {
	_, err := tx.Exec(ctx,
		`insert into upload_ticket (owner_id, target_id, storage_key, content_type, expected_bytes, expires_at, preview_jpeg)
		 values ($1, $2, $3, $4, $5, $6, $7)`,
		t.OwnerID, t.TargetID, t.StorageKey, t.ContentType, t.ExpectedBytes, t.ExpiresAt, preview,
	)
	if err != nil {
		return fmt.Errorf("insert upload ticket: %w", err)
	}
	return nil
}

// usableVideoTicket re-reads the ticket that exactly matches the clip's
// declared source and reports whether it may still finalize.
func usableVideoTicket(ctx context.Context, q db.Querier, clipID, storageKey, contentType string, expectedBytes int64, uploadCleanupAt *time.Time, now time.Time) (bool, error) {
	var ticket Ticket
	err := q.QueryRow(ctx,
		`select expires_at, used_at from upload_ticket
		 where target_id = $1 and storage_key = $2 and content_type = $3 and expected_bytes = $4
		 limit 1`,
		clipID, storageKey, contentType, expectedBytes,
	).Scan(&ticket.ExpiresAt, &ticket.UsedAt)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("select upload ticket: %w", err)
	}
	return ticket.canFinalize(uploadCleanupAt, now), nil
}

// markUploadTicketUsed marks one accepted ticket used inside its caller's
// transaction and returns the clip it targets, or "" when the ticket is gone
// or was already used.
func markUploadTicketUsed(ctx context.Context, tx pgx.Tx, ticketID string, usedAt time.Time) (string, error) {
	var targetID string
	err := tx.QueryRow(ctx,
		`update upload_ticket set used_at = $2, preview_jpeg = null where id = $1 and used_at is null returning target_id`,
		ticketID, usedAt,
	).Scan(&targetID)
	if db.IsNoRows(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("mark upload ticket used: %w", err)
	}
	return targetID, nil
}

// cleanupExpectation optionally pins the clip's upload deadline for
// adoptUpload: unchecked, null, or one instant.
type cleanupExpectation struct {
	check bool
	at    *time.Time
}

func expectCleanupAt(at *time.Time) cleanupExpectation {
	return cleanupExpectation{check: true, at: at}
}

var errUploadCompletionOwnershipChanged = errors.New("upload completion ownership changed")

// adoptUpload persists byte completion and the
// pending clip's grace deadline atomically. The upload gate the caller holds
// keeps cleanup and finalize out until both changes are committed. It
// reports false when the ticket was already used or gone, or when the clip
// is no longer pending (with the expected deadline).
func (s *Service) adoptUpload(ctx context.Context, ticketID string, uploadTTLSec int, expected cleanupExpectation) (bool, error) {
	// Millisecond stamps, so a deadline read back compares equal to the one
	// computed here.
	usedAt := time.Now().Truncate(time.Millisecond)
	cleanupAt := usedAt.Add(time.Duration(uploadTTLSec) * time.Second)
	err := db.Tx(ctx, s.deps.Pool, func(tx pgx.Tx) error {
		targetID, err := markUploadTicketUsed(ctx, tx, ticketID, usedAt)
		if err != nil {
			return err
		}
		if targetID == "" {
			return errUploadCompletionOwnershipChanged
		}
		changed, err := tx.Exec(ctx,
			`update clip set upload_cleanup_at = greatest(upload_cleanup_at, $2)
			 where id = $1 and status = 'pending'
			   and (not $3::bool or upload_cleanup_at is not distinct from $4::timestamptz)`,
			targetID, cleanupAt, expected.check, expected.at)
		if err != nil {
			return fmt.Errorf("extend upload deadline: %w", err)
		}
		if changed.RowsAffected() == 0 {
			return errUploadCompletionOwnershipChanged
		}
		return nil
	})
	if errors.Is(err, errUploadCompletionOwnershipChanged) {
		return false, nil
	}
	return err == nil, err
}

// DeleteUploadTicketsWithStorageIntents detaches every staged object a clip
// owns, inside tx, and records the deletion of each. The caller wakes the
// deletion worker after the commit. It returns how many it queued.
func DeleteUploadTicketsWithStorageIntents(ctx context.Context, tx pgx.Tx, clipID, reason string) (int, error) {
	return deleteTicketsWithIntents(ctx, tx, `delete from upload_ticket where target_id = $1 returning id, storage_key`, clipID, reason)
}

// deleteUploadTicketWithStorageIntent cancels one still-owned ticket by its
// durable identity.
func deleteUploadTicketWithStorageIntent(ctx context.Context, tx pgx.Tx, ticketID, reason string) (int, error) {
	return deleteTicketsWithIntents(ctx, tx, `delete from upload_ticket where id = $1 returning id, storage_key`, ticketID, reason)
}

func deleteTicketsWithIntents(ctx context.Context, tx pgx.Tx, query, arg, reason string) (int, error) {
	rows, err := tx.Query(ctx, query, arg)
	if err != nil {
		return 0, fmt.Errorf("delete upload tickets: %w", err)
	}
	intents, err := stagedUploadIntents(rows, reason, nil)
	if err != nil {
		return 0, err
	}
	if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
		return 0, err
	}
	return len(intents), nil
}

// stagedUploadIntents appends to intents the deletion of each staged object
// in rows of deleted (id, storage_key) tickets, and closes rows.
func stagedUploadIntents(rows pgx.Rows, reason string, intents []storage.DeletionInput) ([]storage.DeletionInput, error) {
	var id, key string
	_, err := pgx.ForEachRow(rows, []any{&id, &key}, func() error {
		intents = append(intents, storage.StagedUploadDeletionIntent(key, reason,
			storage.DeletionSource{Type: "upload-ticket", ID: id}))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("delete upload tickets: %w", err)
	}
	return intents, nil
}
