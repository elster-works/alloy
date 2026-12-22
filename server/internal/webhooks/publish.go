package webhooks

import (
	"context"
	"fmt"

	"github.com/elster-works/funkbild/server/internal/db"
)

// Publisher records clip announcements in the caller's transaction. Wake
// the worker with the number claimed only after that transaction commits.
type Publisher interface {
	ClaimClipPublishedDeliveries(ctx context.Context, q db.Querier, clipID, dedupKey string) (int, error)
	WakeClaimedClipPublishedDeliveries(claimed int)
}

// ClipPublishedDedupKey is the ledger key of a clip's automatic
// announcement.
func ClipPublishedDedupKey(clipID string) string {
	return "clip.published:" + clipID
}

// claimSQL inserts one delivery per webhook when the clip is announceable,
// in a single statement. Paused webhooks claim too: the worker holds their
// rows until an admin enables them again, so a clip published meanwhile is
// not lost to them. The author's opt-out is checked here rather than at
// delivery time so an opted-out author leaves no ledger rows behind, and
// opting back in still announces their next publish. Browser playback can
// start from the source while encoding continues, so announcements wait for
// the committed social-preview (og) rendition.
const claimSQL = `
insert into webhook_delivery (webhook_id, clip_id, event, dedup_key)
select w.id, c.id, 'clip.published', $2
from clip c
	join "user" u on u.id = c.author_id
	cross join webhook w
where c.id = $1 and c.status = 'ready' and c.privacy = 'public'
	and u.disabled_at is null and u.clip_announcements_enabled
	and exists (select 1 from clip_rendition r where r.clip_id = c.id and r.is_og)
on conflict (webhook_id, dedup_key) do nothing`

// ClaimClipPublishedDeliveries claims a clip.published delivery for every
// webhook, paused ones included, that has not already received this clip
// under dedupKey ("" means ClipPublishedDedupKey, the automatic
// announcement; an admin re-announce passes a fresh key of its own). It returns
// how many deliveries it queued. Run it in the publishing transaction and
// call WakeClaimedClipPublishedDeliveries after that commits.
//
// Call it only at a publish moment: the clip's first completed encode, or an
// author making a ready clip public. The ledger cannot tell a publish from a
// re-encode on its own, because it only knows what each webhook has received
// and a webhook added last week has received nothing. Claiming from every
// media run would announce the whole back catalogue to a new webhook the
// next time transcoding settings change.
//
// The ledger row is written before anything leaves the server, so an author
// cannot re-announce by flipping a clip between public and private: the
// second publish conflicts with the first claim and queues nothing. The cost
// of that guarantee is that a webhook that is down through every retry loses
// the clip for good. The delivery row is both the dedup ledger and the
// durable outbox, so there is no second queue insert that could be lost
// after this commit.
func (s *Service) ClaimClipPublishedDeliveries(ctx context.Context, q db.Querier, clipID, dedupKey string) (int, error) {
	key := dedupKey
	if key == "" {
		key = ClipPublishedDedupKey(clipID)
	}
	tag, err := q.Exec(ctx, claimSQL, clipID, key)
	if err != nil {
		return 0, fmt.Errorf("claim clip.published deliveries for %s: %w", clipID, err)
	}
	return int(tag.RowsAffected()), nil
}

// WakeClaimedClipPublishedDeliveries wakes the delivery worker when claimed
// is positive. Call it only after the transaction that claimed the rows has
// committed; the worker would not see them before.
func (s *Service) WakeClaimedClipPublishedDeliveries(claimed int) {
	if claimed > 0 {
		s.worker.Wake()
	}
}
