package storage

import (
	"context"
	"fmt"

	"github.com/zekurio/alloy/server/internal/db"
)

// A clip's source counts against its author's quota unless the clip failed.
// The exception is a clip whose processing failed before it committed a
// source: it keeps its upload for a re-encode (its upload ticket still
// exists), and that upload counts until it is released.
const clipHoldsStorage = `(c.status <> 'failed'
	or exists (select 1 from upload_ticket t where t.target_id = c.id))`

// SourceStorageUsedBytes is the bytes of clip sources counted against a
// user's quota.
func SourceStorageUsedBytes(ctx context.Context, q db.Querier, userID string) (int64, error) {
	var used int64
	err := q.QueryRow(ctx,
		`select coalesce(sum(c.source_size_bytes), 0)::bigint
		 from clip c
		 where c.author_id = $1 and `+clipHoldsStorage,
		userID,
	).Scan(&used)
	if err != nil {
		return 0, fmt.Errorf("select storage usage: %w", err)
	}
	return used, nil
}

// SourceStorageUsedBytesByUserIDs is SourceStorageUsedBytes for several
// users in one query. Users without counted clips are absent from the map.
func SourceStorageUsedBytesByUserIDs(ctx context.Context, q db.Querier, userIDs []string) (map[string]int64, error) {
	usage := make(map[string]int64, len(userIDs))
	if len(userIDs) == 0 {
		return usage, nil
	}
	var id string
	var used int64
	err := db.ForEach(ctx, q, []any{&id, &used}, func() {
		usage[id] += used
	},
		`select c.author_id, coalesce(sum(c.source_size_bytes), 0)::bigint
		 from clip c
		 where c.author_id = any($1::uuid[]) and `+clipHoldsStorage+`
		 group by c.author_id`,
		userIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("select storage usage: %w", err)
	}
	return usage, nil
}

// UploadWouldExceedQuota reports whether incomingBytes would take a user
// over quotaBytes. reservedBytes are bytes already counted in usedBytes that
// the incoming bytes replace, such as the current source of a clip being
// reprocessed.
func UploadWouldExceedQuota(quotaBytes, usedBytes, incomingBytes, reservedBytes int64) bool {
	return usedBytes-reservedBytes+incomingBytes > quotaBytes
}

// QuotaState is a user's quota and usage read under the user's row lock.
type QuotaState struct {
	// QuotaBytes is nil for no quota (or a missing user).
	QuotaBytes *int64
	UsedBytes  int64
}

// LockedQuotaState locks the user row (for update) and reads its quota and
// usage. Run it inside the transaction that adds storage, so concurrent
// uploads by one user are checked one after another.
func LockedQuotaState(ctx context.Context, q db.Querier, userID string) (QuotaState, error) {
	var state QuotaState
	err := q.QueryRow(ctx,
		`select storage_quota_bytes from "user" where id = $1 for update`, userID,
	).Scan(&state.QuotaBytes)
	if err != nil && !db.IsNoRows(err) {
		return QuotaState{}, fmt.Errorf("lock user quota: %w", err)
	}
	state.UsedBytes, err = SourceStorageUsedBytes(ctx, q, userID)
	if err != nil {
		return QuotaState{}, err
	}
	return state, nil
}
