package clipops

import (
	"context"
	"fmt"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// DismissFromQueue hides authorID's clip from their upload queue. Only the
// author may; anyone else gets 404. The first dismissal time is kept, so a
// repeat changes nothing. A dismissed clip stays in the queue while it has
// work in flight, so the event is an upsert then, and a remove when idle.
func (s *Service) DismissFromQueue(ctx context.Context, authorID, clipID string) error {
	tag, err := s.Pool.Exec(ctx, `
		update clip set queue_dismissed_at = coalesce(queue_dismissed_at, now())
		where id = $1 and author_id = $2`, clipID, authorID)
	if err != nil {
		return fmt.Errorf("dismiss clip %s: %w", clipID, err)
	}
	if tag.RowsAffected() == 0 {
		return httpx.NotFound()
	}
	s.publishUpsert(ctx, authorID, clipID)
	return nil
}

// Reannounce queues a fresh clip.published delivery for every webhook. A
// manual announcement gets its own dedup key; the automatic one keeps the
// original key, so privacy changes cannot repost. Nothing queued, including
// for a clip that does not exist, is a 409.
func (s *Service) Reannounce(ctx context.Context, clipID string) error {
	claimed, err := s.Webhooks.ClaimClipPublishedDeliveries(ctx, s.Pool, clipID,
		"clip.reannounce:"+clipID+":"+httpx.NewUUID())
	if err != nil {
		return fmt.Errorf("claim clip.published deliveries: %w", err)
	}
	if claimed == 0 {
		return httpx.Conflict("Reannounce requires a public clip with an OG rendition, " +
			"author announcements enabled, and a configured webhook")
	}
	s.Webhooks.WakeClaimedClipPublishedDeliveries(claimed)
	return nil
}
