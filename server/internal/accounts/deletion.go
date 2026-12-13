package accounts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/work"
)

// finalDeadlockRetries bounds the retries of the final transaction when
// Postgres picks it as a deadlock victim (it locks the user row and the
// user's view rows, which concurrent view writes also touch).
const finalDeadlockRetries = 4

// DeletionResult is the outcome of DeleteUserAccount.
type DeletionResult int

const (
	AccountDeleted DeletionResult = iota
	// AccountNotFound: there was no such account to delete.
	AccountNotFound
)

type finalResult int

const (
	finalDeleted finalResult = iota
	finalNotFound
	finalRetryClips
)

// DeleteUserAccount deletes an account and everything it owns, as its owner
// (deleteMe, identity.DisabledBySelf) or an administrator
// (identity.DisabledByAdministrator). Concurrent calls for one account share
// one run and its result.
//
// BeginDeletion checks the last admin rule and commits the disabled state
// and deletion request together. If the process stops, DeletionWorker picks
// up the remaining clips. The final transaction queues profile assets for
// removal, detaches views and deletes the user and its dependent rows.
func (s *Service) DeleteUserAccount(ctx context.Context, userID string, source identity.DisableSource) (DeletionResult, error) {
	return s.deletions.Run(ctx, userID, func(ctx context.Context) (DeletionResult, error) {
		found, err := s.identity.BeginDeletion(ctx, userID, source)
		if err != nil {
			return 0, err
		}
		if !found {
			return AccountNotFound, nil
		}
		return s.finishDeletion(ctx, userID)
	})
}

// DeletionWorker resumes requests left by a crash or transient error. Scan
// all pending IDs before draining any of them so a failed account cannot
// block another, and a one-connection pool can still delete clips.
func (s *Service) DeletionWorker() *work.SerialWorker {
	return work.NewSerialWorker(work.SerialWorkerOptions{
		ReconcileInterval: time.Minute,
		RunOne:            s.resumeDeletions,
		OnError:           func(err error) { s.log.Error("resume account deletions", "error", err) },
	})
}

func (s *Service) resumeDeletions(ctx context.Context) (work.RunResult, error) {
	rows, err := s.pool.Query(ctx, `select id from "user" where deletion_requested_at is not null order by deletion_requested_at,id`)
	if err != nil {
		return work.RunResult{}, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return work.RunResult{}, err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return work.RunResult{}, ctx.Err()
		}
		_, err := s.deletions.Run(ctx, id, func(context.Context) (DeletionResult, error) {
			// Stop between clips on shutdown. The marker remains until the final transaction.
			return s.finishDeletion(ctx, id)
		})
		if err != nil && ctx.Err() == nil {
			s.log.Error("resume account deletion", "user", id, "error", err)
		}
	}
	return work.RunResult{}, ctx.Err()
}

func (s *Service) finishDeletion(ctx context.Context, userID string) (DeletionResult, error) {
	for {
		clipID, err := s.selectAuthoredClip(ctx, userID)
		if err != nil {
			return 0, err
		}
		if clipID != "" {
			// Stopping media work and uploads may wait, so never hold the
			// user row while doing it. Deleting a clip removes its upload
			// tickets, and every ticket belongs to one of its owner's
			// clips, so none is left once the clips are gone.
			if _, err := s.clips.DeleteClipRowAndAssets(ctx, clipID); err != nil {
				return 0, fmt.Errorf("delete clip %s: %w", clipID, err)
			}
			continue
		}

		result, queued, err := s.finalizeWithDeadlockRetry(ctx, userID)
		if err != nil {
			return 0, err
		}
		switch result {
		case finalRetryClips:
			continue
		case finalNotFound:
			return AccountNotFound, nil
		}
		if queued > 0 {
			s.storage.Deletions.Wake()
		}
		return AccountDeleted, nil
	}
}

func (s *Service) selectAuthoredClip(ctx context.Context, userID string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx,
		`select id from clip where author_id = $1 order by id limit 1`, userID,
	).Scan(&id)
	if db.IsNoRows(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("select authored clip: %w", err)
	}
	return id, nil
}

func (s *Service) finalizeWithDeadlockRetry(ctx context.Context, userID string) (finalResult, int, error) {
	for attempt := 0; ; attempt++ {
		var queued int
		result, err := db.TxValue(ctx, s.pool, func(tx pgx.Tx) (finalResult, error) {
			var err error
			var result finalResult
			result, queued, err = finalizeAccountDeletion(ctx, tx, userID)
			return result, err
		})
		if err != nil && db.ErrorCode(err) == "40P01" && attempt < finalDeadlockRetries {
			continue
		}
		return result, queued, err
	}
}

func finalizeAccountDeletion(ctx context.Context, tx pgx.Tx, userID string) (finalResult, int, error) {
	var image, banner *string
	err := tx.QueryRow(ctx,
		`select image, banner from "user" where id = $1 for update`, userID,
	).Scan(&image, &banner)
	if db.IsNoRows(err) {
		return finalNotFound, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("lock user: %w", err)
	}

	// The row lock fences every new writer of a row that references the
	// user. A clip committed just before the lock is drained outside this
	// transaction on the next pass.
	var remaining bool
	if err := tx.QueryRow(ctx,
		`select exists (select 1 from clip where author_id = $1)`, userID,
	).Scan(&remaining); err != nil {
		return 0, 0, fmt.Errorf("check remaining clips: %w", err)
	}
	if remaining {
		return finalRetryClips, 0, nil
	}

	source := storage.DeletionSource{Type: "account-deletion", ID: userID}
	intents := append(
		userAssetDeletionIntents(userID, storage.ManagedAssetDeletion{
			Role: storage.AssetAvatar, PreviousURL: deref(image),
			Reason: "account avatar deleted", Source: source,
		}),
		userAssetDeletionIntents(userID, storage.ManagedAssetDeletion{
			Role: storage.AssetBanner, PreviousURL: deref(banner),
			Reason: "account banner deleted", Source: source,
		})...,
	)
	if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
		return 0, 0, err
	}

	// View records keep counting for the clips they belong to, detached
	// from the user under a fresh key each. Rows are locked in key order
	// first, so concurrent view writes meet the locks in a consistent order.
	if _, err := tx.Exec(ctx, `
		with targets as (
			select clip_id, viewer_key from clip_view
			where user_id = $1
			order by clip_id, viewer_key
			for update
		)
		update clip_view v
		set user_id = null, viewer_key = 'deleted:' || gen_random_uuid()::text
		from targets t
		where v.clip_id = t.clip_id and v.viewer_key = t.viewer_key and v.user_id = $1`,
		userID); err != nil {
		return 0, 0, fmt.Errorf("anonymise views: %w", err)
	}

	tag, err := tx.Exec(ctx, `delete from "user" where id = $1`, userID)
	if err != nil {
		return 0, 0, fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return 0, 0, errors.New("locked user could not be deleted")
	}
	return finalDeleted, len(intents), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
