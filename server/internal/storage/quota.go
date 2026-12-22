package storage

import (
	"context"
	"fmt"

	"github.com/elster-works/funkbild/server/internal/db"
)

const (
	// QuotaModeInherit defers to the next level in quota resolution (user -> groups -> instance default).
	QuotaModeInherit = "inherit"
	// QuotaModeLimit enforces an explicit positive byte cap.
	QuotaModeLimit = "limit"
	// QuotaModeUnlimited explicitly grants unlimited storage.
	QuotaModeUnlimited = "unlimited"

	// MaxQuotaBytes is Number.MAX_SAFE_INTEGER, matching the OpenAPI schema and DB check constraint.
	MaxQuotaBytes int64 = 1<<53 - 1
)

// QuotaRule is the StorageQuotaRule schema for a permission group or per-user override.
type QuotaRule struct {
	Mode  string `json:"mode"`
	Bytes *int64 `json:"bytes"`
}

// InheritQuotaRule returns the default inherit rule.
func InheritQuotaRule() QuotaRule { return QuotaRule{Mode: QuotaModeInherit} }

// UnlimitedQuotaRule returns an explicit unlimited rule.
func UnlimitedQuotaRule() QuotaRule { return QuotaRule{Mode: QuotaModeUnlimited} }

// LimitQuotaRule returns a fixed-cap rule for bytes.
func LimitQuotaRule(bytes int64) QuotaRule {
	return QuotaRule{Mode: QuotaModeLimit, Bytes: new(bytes)}
}

// Normalized returns r with an empty mode normalized to QuotaModeInherit and
// Bytes cleared for non-limit modes.
func (r QuotaRule) Normalized() QuotaRule {
	switch r.Mode {
	case QuotaModeLimit:
		if r.Bytes == nil {
			return QuotaRule{Mode: QuotaModeLimit}
		}
		return LimitQuotaRule(*r.Bytes)
	case QuotaModeUnlimited:
		return UnlimitedQuotaRule()
	default:
		return InheritQuotaRule()
	}
}

// Valid reports whether r obeys the mode/bytes invariant.
func (r QuotaRule) Valid() bool {
	switch r.Mode {
	case QuotaModeInherit, QuotaModeUnlimited:
		return r.Bytes == nil
	case QuotaModeLimit:
		return r.Bytes != nil && *r.Bytes >= 1 && *r.Bytes <= MaxQuotaBytes
	default:
		return false
	}
}

// Equal reports whether r and other represent the same quota rule.
func (r QuotaRule) Equal(other QuotaRule) bool {
	a, b := r.Normalized(), other.Normalized()
	if a.Mode != b.Mode {
		return false
	}
	if a.Bytes == nil || b.Bytes == nil {
		return a.Bytes == b.Bytes
	}
	return *a.Bytes == *b.Bytes
}

// CombineGroupQuotaRules resolves the most generous quota across a user's
// permission groups. Unlimited beats any finite limit; otherwise the largest
// finite limit wins; if every group inherits, the result is inherit.
func CombineGroupQuotaRules(rules []QuotaRule) QuotaRule {
	var best *int64
	for _, r := range rules {
		switch r.Mode {
		case QuotaModeUnlimited:
			return UnlimitedQuotaRule()
		case QuotaModeLimit:
			if r.Bytes != nil && (best == nil || *r.Bytes > *best) {
				v := *r.Bytes
				best = &v
			}
		}
	}
	if best != nil {
		return QuotaRule{Mode: QuotaModeLimit, Bytes: best}
	}
	return InheritQuotaRule()
}

// ResolveQuota computes a user's effective storage quota in bytes (nil means
// unlimited). Precedence: user override > most generous group > instance default.
func ResolveQuota(userRule QuotaRule, groupRule QuotaRule, defaultQuota *int64) *int64 {
	switch userRule.Mode {
	case QuotaModeUnlimited:
		return nil
	case QuotaModeLimit:
		if userRule.Bytes == nil {
			return nil
		}
		return new(*userRule.Bytes)
	}
	switch groupRule.Mode {
	case QuotaModeUnlimited:
		return nil
	case QuotaModeLimit:
		if groupRule.Bytes == nil {
			return nil
		}
		return new(*groupRule.Bytes)
	}
	if defaultQuota == nil {
		return nil
	}
	return new(*defaultQuota)
}

// EffectiveQuotaForGroups queries the combined quota rule across userID's groups.
func EffectiveQuotaForGroups(ctx context.Context, q db.Querier, userID string) (QuotaRule, error) {
	var hasUnlimited bool
	var maxBytes *int64
	err := q.QueryRow(ctx,
		`select coalesce(bool_or(g.storage_quota_mode = 'unlimited'), false),
		        max(g.storage_quota_bytes)
		 from user_group ug
		 join permission_group g on g.id = ug.group_id
		 where ug.user_id = $1`,
		userID,
	).Scan(&hasUnlimited, &maxBytes)
	if err != nil {
		return QuotaRule{}, fmt.Errorf("select group quota: %w", err)
	}
	if hasUnlimited {
		return UnlimitedQuotaRule(), nil
	}
	if maxBytes != nil {
		return QuotaRule{Mode: QuotaModeLimit, Bytes: maxBytes}, nil
	}
	return InheritQuotaRule(), nil
}

// EffectiveQuota resolves a user's effective quota in bytes (nil = unlimited),
// querying permission groups only when userRule inherits.
func EffectiveQuota(ctx context.Context, q db.Querier, userID string, userRule QuotaRule, defaultQuota *int64) (*int64, error) {
	if userRule.Mode == QuotaModeUnlimited || userRule.Mode == QuotaModeLimit {
		return ResolveQuota(userRule, InheritQuotaRule(), defaultQuota), nil
	}
	groupRule, err := EffectiveQuotaForGroups(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	return ResolveQuota(userRule, groupRule, defaultQuota), nil
}

// A clip's source counts against its author's quota as long as the clip owns
// it. A failed clip still does when it committed a source, or keeps its staged
// upload for a re-encode (its upload ticket exists). A clip whose upload
// failed has neither, so its declared size stops counting.
const clipHoldsStorage = `(c.status <> 'failed' or c.source_key is not null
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

// ReplacementWouldExceedQuota is UploadWouldExceedQuota for bytes that take
// the place of a stored source. A user who is over the quota already, say
// after an admin lowered it, can still replace a source with one that is no
// larger.
func ReplacementWouldExceedQuota(quotaBytes, usedBytes, incomingBytes, replacedBytes int64) bool {
	return incomingBytes > replacedBytes && UploadWouldExceedQuota(quotaBytes, usedBytes, incomingBytes, replacedBytes)
}

// QuotaState is a user's quota and usage read under the user's row lock.
type QuotaState struct {
	// QuotaBytes is nil for no quota (or a missing user).
	QuotaBytes *int64
	UsedBytes  int64
}

// LockedQuotaState locks the user row (for update) and reads its effective
// quota (user override > groups > defaultQuota) and usage. Run it inside the
// transaction that adds storage, so concurrent uploads by one user are checked
// one after another.
func LockedQuotaState(ctx context.Context, q db.Querier, userID string, defaultQuota *int64) (QuotaState, error) {
	var state QuotaState
	var mode string
	var bytes *int64
	err := q.QueryRow(ctx,
		`select storage_quota_mode, storage_quota_bytes from "user" where id = $1 for update`, userID,
	).Scan(&mode, &bytes)
	if err != nil && !db.IsNoRows(err) {
		return QuotaState{}, fmt.Errorf("lock user quota: %w", err)
	}
	if err == nil {
		state.QuotaBytes, err = EffectiveQuota(ctx, q, userID, QuotaRule{Mode: mode, Bytes: bytes}, defaultQuota)
		if err != nil {
			return QuotaState{}, err
		}
	}
	state.UsedBytes, err = SourceStorageUsedBytes(ctx, q, userID)
	if err != nil {
		return QuotaState{}, err
	}
	return state, nil
}
